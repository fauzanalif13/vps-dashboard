package agent

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const genesis = "0000000000000000000000000000000000000000000000000000000000000000"

// AuditEntry is one line of the audit log. Every entry carries the hash of the
// one before it, so a removed, changed or inserted line breaks the chain.
type AuditEntry struct {
	Seq    int64  `json:"seq"`
	TS     int64  `json:"ts"`
	Actor  string `json:"actor"`
	Action string `json:"action"`
	Target string `json:"target"`
	IP     string `json:"ip"`
	Result string `json:"result"`
	Detail string `json:"detail,omitempty"`
	Prev   string `json:"prev"`
	Hash   string `json:"hash"`
}

func auditHash(e AuditEntry) string {
	h := sha256.New()
	w := func(s string) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	w("vpsdash/audit/v1")
	w(e.Prev)
	var t [8]byte
	binary.BigEndian.PutUint64(t[:], uint64(e.TS))
	h.Write(t[:])
	binary.BigEndian.PutUint64(t[:], uint64(e.Seq))
	h.Write(t[:])
	for _, s := range []string{e.Actor, e.Action, e.Target, e.IP, e.Result, e.Detail} {
		w(s)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Audit is an append-only, hash-chained JSON lines file.
type Audit struct {
	mu     sync.Mutex
	path   string
	f      *os.File
	seq    int64
	prev   string
	broken string // set when an earlier file failed verification and was set aside
}

func openAudit(dir string) (*Audit, error) {
	a := &Audit{path: filepath.Join(dir, "audit.jsonl"), prev: genesis}
	seq, prev, err := verifyFile(a.path)
	if err != nil && !os.IsNotExist(err) {
		// Keep the evidence, start a new chain and say so in it.
		aside := fmt.Sprintf("%s.broken-%d", a.path, time.Now().Unix())
		if rerr := os.Rename(a.path, aside); rerr != nil {
			return nil, fmt.Errorf("audit log is broken (%v) and could not be set aside: %w", err, rerr)
		}
		a.broken = fmt.Sprintf("%v; old log kept as %s", err, filepath.Base(aside))
		seq, prev = 0, genesis
	}
	a.seq, a.prev = seq, prev
	f, err := os.OpenFile(a.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	a.f = f
	if a.broken != "" {
		a.Append("agent", "audit.chain.reset", "audit.jsonl", "", "warning", a.broken)
	}
	return a, nil
}

// verifyFile checks the whole chain and returns the last seq and hash.
func verifyFile(path string) (int64, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, genesis, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	prev, seq := genesis, int64(0)
	for sc.Scan() {
		line := sc.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		var e AuditEntry
		if err := json.Unmarshal(line, &e); err != nil {
			return seq, prev, fmt.Errorf("line %d unreadable", seq+1)
		}
		if e.Prev != prev || e.Seq != seq+1 || auditHash(e) != e.Hash {
			return seq, prev, fmt.Errorf("chain broken at entry %d", seq+1)
		}
		prev, seq = e.Hash, e.Seq
	}
	return seq, prev, sc.Err()
}

func (a *Audit) Append(actor, action, target, ip, result, detail string) {
	if len(detail) > 2000 {
		detail = detail[:2000]
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	e := AuditEntry{Seq: a.seq + 1, TS: time.Now().Unix(), Actor: actor, Action: action, Target: target, IP: ip, Result: result, Detail: detail, Prev: a.prev}
	e.Hash = auditHash(e)
	b, _ := json.Marshal(e)
	b = append(b, '\n')
	if _, err := a.f.Write(b); err != nil {
		return
	}
	_ = a.f.Sync()
	a.seq, a.prev = e.Seq, e.Hash
}

// List returns entries newest first, filtered by a substring, with paging.
func (a *Audit) List(q string, offset, limit int) ([]AuditEntry, int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f, err := os.Open(a.path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	var all []AuditEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	q = strings.ToLower(q)
	for sc.Scan() {
		var e AuditEntry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Actor+" "+e.Action+" "+e.Target+" "+e.IP+" "+e.Result+" "+e.Detail), q) {
			continue
		}
		all = append(all, e)
	}
	total := len(all)
	out := make([]AuditEntry, 0, limit)
	for i := total - 1 - offset; i >= 0 && len(out) < limit; i-- {
		out = append(out, all[i])
	}
	return out, total, nil
}

func (a *Audit) Verify() (int64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	seq, _, err := verifyFile(a.path)
	return seq, err
}
