package agent

import (
	"compress/gzip"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Every backup file produced by the dashboard ends (inside the gzip stream)
// with a fixed-size HMAC-SHA256 trailer. psql treats it as an SQL comment and
// tar readers stop at the end-of-archive marker, so the file stays usable,
// while Restore can refuse anything that was not produced with this VPS's
// private signing key.
const (
	backupSigPrefix = "\n-- vpsdash-backup v1 "
	backupSigHexLen = 64
	signingKeyFile  = "backup-signing.key"
	uploadPrefix    = ".vpsdash-up-"
)

func backupSigTrailerLen() int { return len(backupSigPrefix) + backupSigHexLen + 1 }

// loadSigningKey reads (or creates once) the per-VPS backup signing key.
func loadSigningKey(dir string) ([]byte, error) {
	p := filepath.Join(dir, signingKeyFile)
	if b, err := os.ReadFile(p); err == nil && len(b) >= 16 {
		return b, nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(p, key, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

type sigWriter struct {
	w   io.Writer
	mac hash.Hash
}

func newSigWriter(w io.Writer, key []byte) (*sigWriter, error) {
	if len(key) < 16 {
		return nil, &Error{500, "kunci tanda tangan backup tidak tersedia"}
	}
	return &sigWriter{w: w, mac: hmac.New(sha256.New, key)}, nil
}

func (s *sigWriter) Write(p []byte) (int, error) {
	n, err := s.w.Write(p)
	if n > 0 {
		_, _ = s.mac.Write(p[:n])
	}
	return n, err
}

// finish writes the signature trailer to the underlying writer only (the
// trailer itself is not part of the MAC).
func (s *sigWriter) finish() error {
	tag := hex.EncodeToString(s.mac.Sum(nil))
	_, err := io.WriteString(s.w, backupSigPrefix+tag+"\n")
	return err
}

// verifyBackupStream checks the signature trailer of a gzip'd backup stream.
// The reader must be positioned at the start of the file.
func verifyBackupStream(r io.Reader, key []byte) error {
	if len(key) < 16 {
		return &Error{500, "kunci tanda tangan backup tidak tersedia"}
	}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return bad("bukan file gzip yang valid")
	}
	defer gz.Close()
	K := backupSigTrailerLen()
	mac := hmac.New(sha256.New, key)
	pending := make([]byte, 0, K)
	buf := make([]byte, 64<<10)
	for {
		n, rerr := gz.Read(buf)
		if n > 0 {
			pending = append(pending, buf[:n]...)
			if len(pending) > K {
				extra := len(pending) - K
				_, _ = mac.Write(pending[:extra])
				copy(pending, pending[extra:])
				pending = pending[:K]
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return bad("file backup rusak: %v", rerr)
		}
	}
	if len(pending) != K {
		return bad("file backup tidak memiliki tanda tangan dari dashboard ini")
	}
	if !strings.HasPrefix(string(pending), backupSigPrefix) || pending[K-1] != '\n' {
		return bad("file backup tidak memiliki tanda tangan dari dashboard ini")
	}
	hexTag := pending[len(backupSigPrefix) : len(backupSigPrefix)+backupSigHexLen]
	tag, err := hex.DecodeString(string(hexTag))
	if err != nil || !hmac.Equal(tag, mac.Sum(nil)) {
		return bad("tanda tangan backup tidak valid")
	}
	return nil
}

// Upload file names are hidden files in the backup directory:
// .vpsdash-up-<random>__<original name>.
func validUploadName(n string) error {
	if !strings.HasPrefix(n, uploadPrefix) || n == "." || n == ".." || len(n) > 255 || strings.ContainsAny(n, "/\\\x00") {
		return bad("nama file upload tidak valid")
	}
	if _, _, ok := strings.Cut(strings.TrimPrefix(n, uploadPrefix), "__"); !ok {
		return bad("nama file upload tidak valid")
	}
	return nil
}

func uploadDisplayName(n string) string {
	rest := strings.TrimPrefix(n, uploadPrefix)
	if _, name, ok := strings.Cut(rest, "__"); ok && name != "" {
		return name
	}
	return rest
}

func sanitizeUploadName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(name)
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || r == '/' || r == '\\' || r == 0 {
			return -1
		}
		return r
	}, name)
	name = strings.TrimLeft(name, ".")
	if name == "" || name == "." || name == ".." {
		name = "backup.bin"
	}
	rs := []rune(name)
	if len(rs) > 120 {
		name = string(rs[len(rs)-120:])
	}
	if name == "" {
		name = "backup.bin"
	}
	return name
}

func guessBackupKind(name string) string {
	l := strings.ToLower(name)
	switch {
	case strings.HasSuffix(l, ".sql.gz"):
		return "postgres"
	case strings.HasSuffix(l, ".tar.gz"), strings.HasSuffix(l, ".tgz"), strings.HasSuffix(l, ".tar"):
		return "files"
	}
	return ""
}
