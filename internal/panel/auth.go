package panel

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // RFC 6238 authenticator apps use HMAC-SHA1.
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
	"rsc.io/qr"
)

// Argon2id with the OWASP minimum (19 MiB, 2 passes). Two hashes at a time
// at most, so a burst of logins cannot exhaust the container's memory.
const (
	argonTime   = 2
	argonMemKiB = 19 * 1024
	argonKeyLen = 32
)

var hashSem = make(chan struct{}, 2)

func hashPassword(pw string) string {
	hashSem <- struct{}{}
	defer func() { <-hashSem }()
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemKiB, 1, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=1$%s$%s", argon2.Version, argonMemKiB, argonTime, b64.EncodeToString(salt), b64.EncodeToString(key))
}

func checkPassword(encoded, pw string) bool {
	hashSem <- struct{}{}
	defer func() { <-hashSem }()
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || m > 256*1024 || t > 10 {
		return false
	}
	b64 := base64.RawStdEncoding
	salt, err1 := b64.DecodeString(parts[4])
	want, err2 := b64.DecodeString(parts[5])
	if err1 != nil || err2 != nil {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// dummyHash is checked for unknown users so timing does not reveal names.
var dummyHash = sync.OnceValue(func() string { return hashPassword(randomID(16)) })

func validPassword(pw string) error {
	if len([]rune(pw)) < 10 {
		return errors.New("password minimal 10 karakter")
	}
	if len(pw) > 256 {
		return errors.New("password terlalu panjang")
	}
	return nil
}

// TOTP (RFC 6238): 6 digits, 30 s, HMAC-SHA1, one step of clock drift.
var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func newTOTPSecret() string {
	s := make([]byte, 20)
	_, _ = rand.Read(s)
	return b32.EncodeToString(s)
}

func hotp(secret []byte, counter uint64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := (uint32(sum[off])&0x7f)<<24 | uint32(sum[off+1])<<16 | uint32(sum[off+2])<<8 | uint32(sum[off+3])
	return fmt.Sprintf("%06d", bin%1000000)
}

// checkTOTP returns the matched step, which must be newer than last.
func checkTOTP(secretB32, code string, last int64, now time.Time) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != 6 {
		return 0, false
	}
	if _, err := strconv.Atoi(code); err != nil {
		return 0, false
	}
	secret, err := b32.DecodeString(strings.ToUpper(secretB32))
	if err != nil {
		return 0, false
	}
	step := now.Unix() / 30
	for _, d := range []int64{0, -1, 1} {
		s := step + d
		if s <= last {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(hotp(secret, uint64(s))), []byte(code)) == 1 {
			return s, true
		}
	}
	return 0, false
}

func otpURI(issuer, account, secret string) string {
	v := url.Values{}
	v.Set("secret", secret)
	v.Set("issuer", issuer)
	v.Set("algorithm", "SHA1")
	v.Set("digits", "6")
	v.Set("period", "30")
	return "otpauth://totp/" + url.PathEscape(issuer) + ":" + url.PathEscape(account) + "?" + v.Encode()
}

func qrDataURL(text string) string {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return ""
	}
	c.Scale = 6
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(c.PNG())
}

// lockout counts failed sign-ins per user name and per address.
type lockout struct {
	mu sync.Mutex
	m  map[string]*lockEntry
}

type lockEntry struct {
	fails int
	first time.Time
	until time.Time
}

func newLockout() *lockout { return &lockout{m: map[string]*lockEntry{}} }

func (l *lockout) locked(keys ...string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	var max time.Duration
	for _, k := range keys {
		if e := l.m[k]; e != nil && e.until.After(now) {
			if d := e.until.Sub(now); d > max {
				max = d
			}
		}
	}
	return max
}

func (l *lockout) fail(attempts int, lock time.Duration, keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for _, k := range keys {
		e := l.m[k]
		if e == nil || now.Sub(e.first) > lock {
			e = &lockEntry{first: now}
			l.m[k] = e
		}
		e.fails++
		if e.fails >= attempts {
			e.until = now.Add(lock)
			e.fails = 0
			e.first = now
		}
	}
	if len(l.m) > 10000 {
		for k, e := range l.m {
			if e.until.Before(now) && now.Sub(e.first) > lock {
				delete(l.m, k)
			}
		}
	}
}

func (l *lockout) clear(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, key)
}

// ticket is a short-lived step between password and two-factor enrolment.
type ticket struct {
	userID string
	secret string
	exp    time.Time
}

type tickets struct {
	mu sync.Mutex
	m  map[string]ticket
}

func (t *tickets) put(userID, secret string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	for k, v := range t.m {
		if v.exp.Before(now) {
			delete(t.m, k)
		}
	}
	id := randomID(24)
	t.m[id] = ticket{userID: userID, secret: secret, exp: now.Add(10 * time.Minute)}
	return id
}

func (t *tickets) get(id string) (ticket, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v, ok := t.m[id]
	if !ok || v.exp.Before(time.Now()) {
		return ticket{}, false
	}
	return v, true
}

func (t *tickets) drop(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.m, id)
}
