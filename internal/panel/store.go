package panel

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	PassHash string `json:"passHash"`
	TOTP     string `json:"totp,omitempty"` // base32 secret; empty until enrolled
	TOTPStep int64  `json:"totpStep"`       // last accepted step, against replay
	Disabled bool   `json:"disabled"`
	Theme    string `json:"theme"`
	Created  int64  `json:"created"`
	LastSeen int64  `json:"lastSeen"`
}

type Session struct {
	ID      string `json:"id"`   // public id, for listing and revoking
	Hash    string `json:"hash"` // sha256 of the cookie token
	UserID  string `json:"userId"`
	Created int64  `json:"created"`
	Seen    int64  `json:"seen"`
	IP      string `json:"ip"`
	UA      string `json:"ua"`
}

// Settings are the panel's own options; the rest live in the agent.
type Settings struct {
	IdleMinutes  int `json:"idleMinutes"`
	MaxHours     int `json:"maxHours"`
	LockAttempts int `json:"lockAttempts"`
	LockMinutes  int `json:"lockMinutes"`
}

func (s *Settings) validate() error {
	if s.IdleMinutes < 5 || s.IdleMinutes > 1440 {
		return errors.New("batas diam sesi harus 5–1440 menit")
	}
	if s.MaxHours < 1 || s.MaxHours > 720 {
		return errors.New("umur maksimum sesi harus 1–720 jam")
	}
	if s.LockAttempts < 3 || s.LockAttempts > 20 {
		return errors.New("batas gagal login harus 3–20")
	}
	if s.LockMinutes < 1 || s.LockMinutes > 1440 {
		return errors.New("lama kunci harus 1–1440 menit")
	}
	return nil
}

type state struct {
	Users    []*User    `json:"users"`
	Sessions []*Session `json:"sessions"`
	Settings Settings   `json:"settings"`
}

// Store keeps panel data in one JSON file (0600), written atomically.
type Store struct {
	mu    sync.Mutex
	path  string
	st    state
	dirty bool
}

func openStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{path: filepath.Join(dir, "panel.json")}
	s.st.Settings = Settings{IdleMinutes: 60, MaxHours: 12, LockAttempts: 5, LockMinutes: 15}
	b, err := os.ReadFile(s.path)
	if err == nil {
		if err := json.Unmarshal(b, &s.st); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return s, s.saveLocked()
}

func (s *Store) saveLocked() error {
	b, err := json.MarshalIndent(s.st, "", " ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	s.dirty = false
	return os.Rename(tmp, s.path)
}

// flush writes pending "last seen" updates; called every minute.
func (s *Store) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirty {
		_ = s.saveLocked()
	}
}

func randomID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func (s *Store) userByName(name string) *User {
	for _, u := range s.st.Users {
		if strings.EqualFold(u.Username, name) {
			return u
		}
	}
	return nil
}

func (s *Store) userByID(id string) *User {
	for _, u := range s.st.Users {
		if u.ID == id {
			return u
		}
	}
	return nil
}

func (s *Store) userCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.st.Users)
}

func (s *Store) settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.Settings
}

// newSession returns the cookie token; only its hash is stored.
func (s *Store) newSession(userID, ip, ua string) (string, error) {
	tok := randomID(32)
	now := time.Now().Unix()
	if len(ua) > 200 {
		ua = ua[:200]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.Sessions = append(s.st.Sessions, &Session{ID: randomID(8), Hash: hashToken(tok), UserID: userID, Created: now, Seen: now, IP: ip, UA: ua})
	if u := s.userByID(userID); u != nil {
		u.LastSeen = now
	}
	return tok, s.saveLocked()
}

// session checks a cookie token, enforcing the idle and maximum ages.
func (s *Store) session(tok string) (*Session, *User) {
	if tok == "" {
		return nil, nil
	}
	h := hashToken(tok)
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	set := s.st.Settings
	for i, ss := range s.st.Sessions {
		if ss.Hash != h {
			continue
		}
		u := s.userByID(ss.UserID)
		if u == nil || u.Disabled || now-ss.Seen > int64(set.IdleMinutes)*60 || now-ss.Created > int64(set.MaxHours)*3600 {
			s.st.Sessions = append(s.st.Sessions[:i], s.st.Sessions[i+1:]...)
			_ = s.saveLocked()
			return nil, nil
		}
		if now-ss.Seen > 30 {
			ss.Seen = now
			u.LastSeen = now
			s.dirty = true
		}
		cs, cu := *ss, *u
		return &cs, &cu
	}
	return nil, nil
}

func (s *Store) deleteSessions(match func(*Session) bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := s.st.Sessions[:0]
	n := 0
	for _, ss := range s.st.Sessions {
		if match(ss) {
			n++
			continue
		}
		keep = append(keep, ss)
	}
	s.st.Sessions = keep
	_ = s.saveLocked()
	return n
}

// mutate changes users or settings under the lock and saves.
func (s *Store) mutate(fn func(st *state) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(&s.st); err != nil {
		return err
	}
	return s.saveLocked()
}

func (s *Store) read(fn func(st *state)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.st)
}
