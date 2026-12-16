package panel

import (
	"crypto/subtle"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"vpsdash/internal/wire"
)

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{2,31}$`)

func publicUser(u *User) map[string]any {
	return map[string]any{"id": u.ID, "username": u.Username, "role": u.Role, "theme": u.Theme, "twoFactor": u.TOTP != "",
		"disabled": u.Disabled, "created": u.Created, "lastSeen": u.LastSeen}
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, tok string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: tok, Path: "/", HttpOnly: true, Secure: s.opt.CookieSecure || viaHTTPS(r),
		SameSite: http.SameSiteStrictMode, MaxAge: maxAge})
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u *User) error {
	tok, err := s.store.newSession(u.ID, clientIP(r), r.UserAgent())
	if err != nil {
		return err
	}
	s.setCookie(w, r, tok, s.store.settings().MaxHours*3600)
	return nil
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) error {
	res := map[string]any{"setup": s.store.userCount() == 0, "features": s.feats.list()}
	if c, _ := r.Cookie(cookieName); c != nil {
		if _, u := s.store.session(c.Value); u != nil {
			res["user"] = publicUser(u)
		}
	}
	writeJSON(w, 200, res)
	return nil
}

// enrollResponse starts two-factor enrolment for a user.
func (s *Server) enrollResponse(w http.ResponseWriter, u *User) {
	secret := newTOTPSecret()
	t := s.tickets.put(u.ID, secret)
	uri := otpURI("VPS Dashboard", u.Username, secret)
	writeJSON(w, 200, map[string]any{"enroll": map[string]string{"ticket": t, "secret": secret, "uri": uri, "qr": qrDataURL(uri)}})
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) error {
	var q struct{ Token, Username, Password string }
	if err := decode(r, &q); err != nil {
		return err
	}
	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if s.setupToken == "" || s.store.userCount() > 0 {
		return errf(409, "setup sudah selesai")
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(q.Token)), []byte(s.setupToken)) != 1 {
		s.lock.fail(5, 15*time.Minute, "ip:"+clientIP(r))
		s.note(r, "-", "panel.setup", q.Username, "failed", "token salah")
		return errf(403, "token setup salah. Lihat: docker logs vpsdash_panel")
	}
	if !usernameRe.MatchString(q.Username) {
		return errf(400, "nama pengguna 3–32 karakter: huruf, angka, . _ -")
	}
	if err := validPassword(q.Password); err != nil {
		return errf(400, err.Error())
	}
	u := &User{ID: randomID(8), Username: q.Username, Role: "admin", PassHash: hashPassword(q.Password), Theme: "dark", Created: time.Now().Unix()}
	if err := s.store.mutate(func(st *state) error { st.Users = append(st.Users, u); return nil }); err != nil {
		return err
	}
	s.setupToken = ""
	s.note(r, u.Username, "panel.setup", u.Username, "ok", "admin pertama dibuat")
	s.enrollResponse(w, u)
	return nil
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) error {
	var q struct{ Username, Password, Code string }
	if err := decode(r, &q); err != nil {
		return err
	}
	set := s.store.settings()
	lockFor := time.Duration(set.LockMinutes) * time.Minute
	keyU, keyIP := "u:"+strings.ToLower(q.Username), "ip:"+clientIP(r)
	if d := s.lock.locked(keyU, keyIP); d > 0 {
		return errf(429, "terlalu banyak percobaan gagal. Coba lagi dalam "+d.Round(time.Minute).String())
	}
	var u *User
	s.store.read(func(st *state) {
		if x := s.store.userByName(q.Username); x != nil {
			c := *x
			u = &c
		}
	})
	hash := dummyHash()
	if u != nil {
		hash = u.PassHash
	}
	okPass := checkPassword(hash, q.Password)
	if u == nil || !okPass || u.Disabled {
		s.failLogin(set, lockFor, keyU, keyIP)
		s.note(r, "-", "panel.login", q.Username, "failed", "password salah / pengguna tidak ada")
		return errf(401, "nama pengguna atau password salah")
	}
	if u.TOTP == "" {
		s.enrollResponse(w, u)
		return nil
	}
	if strings.TrimSpace(q.Code) == "" {
		writeJSON(w, 200, map[string]any{"needCode": true})
		return nil
	}
	step, ok := checkTOTP(u.TOTP, q.Code, u.TOTPStep, time.Now())
	if !ok {
		s.failLogin(set, lockFor, keyU, keyIP)
		s.note(r, u.Username, "panel.login", u.Username, "failed", "kode 2FA salah")
		return errf(401, "kode autentikator salah atau sudah dipakai")
	}
	_ = s.store.mutate(func(st *state) error {
		if x := s.store.userByID(u.ID); x != nil {
			x.TOTPStep = step
		}
		return nil
	})
	s.lock.clear(keyU)
	if err := s.startSession(w, r, u); err != nil {
		return err
	}
	s.note(r, u.Username, "panel.login", u.Username, "ok", "")
	writeJSON(w, 200, map[string]any{"user": publicUser(u)})
	return nil
}

// failLogin counts a failed sign-in. Behind Docker's port proxy every client
// may share one address, so the address limit is looser than the per-user one:
// it still stops spraying many names, without one typo-prone user locking out
// everybody.
func (s *Server) failLogin(set Settings, lockFor time.Duration, keyU, keyIP string) {
	s.lock.fail(set.LockAttempts, lockFor, keyU)
	s.lock.fail(set.LockAttempts*4, lockFor, keyIP)
}

func (s *Server) handleEnroll(w http.ResponseWriter, r *http.Request) error {
	var q struct{ Ticket, Code string }
	if err := decode(r, &q); err != nil {
		return err
	}
	t, ok := s.tickets.get(q.Ticket)
	if !ok {
		return errf(410, "waktu pendaftaran habis, masuk lagi")
	}
	step, ok := checkTOTP(t.secret, q.Code, 0, time.Now())
	if !ok {
		return errf(400, "kode salah. Pastikan jam di HP sudah benar")
	}
	var u User
	err := s.store.mutate(func(st *state) error {
		x := s.store.userByID(t.userID)
		if x == nil || x.Disabled {
			return errf(403, "pengguna tidak aktif")
		}
		x.TOTP, x.TOTPStep = t.secret, step
		u = *x
		return nil
	})
	if err != nil {
		return err
	}
	s.tickets.drop(q.Ticket)
	// A new authenticator ends every other session of this user.
	s.store.deleteSessions(func(ss *Session) bool { return ss.UserID == u.ID })
	if err := s.startSession(w, r, &u); err != nil {
		return err
	}
	s.note(r, u.Username, "panel.2fa.enroll", u.Username, "ok", "")
	writeJSON(w, 200, map[string]any{"user": publicUser(&u)})
	return nil
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) error {
	if c, _ := r.Cookie(cookieName); c != nil {
		h := hashToken(c.Value)
		s.store.deleteSessions(func(ss *Session) bool { return ss.Hash == h })
	}
	s.setCookie(w, r, "", -1)
	writeJSON(w, 200, map[string]any{})
	return nil
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, 200, map[string]any{"user": publicUser(userOf(r))})
	return nil
}

func (s *Server) handleAccountPassword(w http.ResponseWriter, r *http.Request) error {
	var q struct{ Current, Next string }
	if err := decode(r, &q); err != nil {
		return err
	}
	u := userOf(r)
	if !checkPassword(u.PassHash, q.Current) {
		return errf(403, "password saat ini salah")
	}
	if err := validPassword(q.Next); err != nil {
		return errf(400, err.Error())
	}
	h := hashPassword(q.Next)
	if err := s.store.mutate(func(st *state) error {
		if x := s.store.userByID(u.ID); x != nil {
			x.PassHash = h
		}
		return nil
	}); err != nil {
		return err
	}
	cur := sessionOf(r).ID
	s.store.deleteSessions(func(ss *Session) bool { return ss.UserID == u.ID && ss.ID != cur })
	s.note(r, u.Username, "panel.password.change", u.Username, "ok", "sesi lain diakhiri")
	writeJSON(w, 200, map[string]any{})
	return nil
}

func (s *Server) handleAccountTheme(w http.ResponseWriter, r *http.Request) error {
	var q struct{ Theme string }
	if err := decode(r, &q); err != nil {
		return err
	}
	if q.Theme != "dark" && q.Theme != "light" {
		return errf(400, "tema tidak dikenal")
	}
	u := userOf(r)
	return s.store.mutate(func(st *state) error {
		if x := s.store.userByID(u.ID); x != nil {
			x.Theme = q.Theme
		}
		writeJSON(w, 200, map[string]any{})
		return nil
	})
}

// handleAccount2FA starts re-enrolment after checking the password; the old
// authenticator keeps working until the new one is confirmed.
func (s *Server) handleAccount2FA(w http.ResponseWriter, r *http.Request) error {
	var q struct{ Password string }
	if err := decode(r, &q); err != nil {
		return err
	}
	u := userOf(r)
	if !checkPassword(u.PassHash, q.Password) {
		return errf(403, "password salah")
	}
	s.enrollResponse(w, u)
	return nil
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) error {
	u := userOf(r)
	cur := sessionOf(r).ID
	var out []map[string]any
	s.store.read(func(st *state) {
		for _, ss := range st.Sessions {
			if ss.UserID == u.ID {
				out = append(out, map[string]any{"id": ss.ID, "created": ss.Created, "seen": ss.Seen, "ip": ss.IP, "ua": ss.UA, "current": ss.ID == cur})
			}
		}
	})
	writeJSON(w, 200, map[string]any{"sessions": out})
	return nil
}

func (s *Server) handleRevoke(w http.ResponseWriter, r *http.Request) error {
	var q struct {
		ID     string
		Others bool
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	u := userOf(r)
	cur := sessionOf(r).ID
	n := s.store.deleteSessions(func(ss *Session) bool {
		return ss.UserID == u.ID && ((q.Others && ss.ID != cur) || (!q.Others && ss.ID == q.ID))
	})
	writeJSON(w, 200, map[string]any{"revoked": n})
	return nil
}

func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) error {
	var out []map[string]any
	s.store.read(func(st *state) {
		for _, u := range st.Users {
			out = append(out, publicUser(u))
		}
	})
	sort.Slice(out, func(i, j int) bool { return out[i]["username"].(string) < out[j]["username"].(string) })
	writeJSON(w, 200, map[string]any{"users": out})
	return nil
}

func (s *Server) handleUserCreate(w http.ResponseWriter, r *http.Request) error {
	var q struct{ Username, Role, Password string }
	if err := decode(r, &q); err != nil {
		return err
	}
	if !usernameRe.MatchString(q.Username) {
		return errf(400, "nama pengguna 3–32 karakter: huruf, angka, . _ -")
	}
	if wire.ParseRole(q.Role) == wire.RoleNone {
		return errf(400, "peran harus admin, operator atau viewer")
	}
	if err := validPassword(q.Password); err != nil {
		return errf(400, err.Error())
	}
	u := &User{ID: randomID(8), Username: q.Username, Role: q.Role, PassHash: hashPassword(q.Password), Theme: "dark", Created: time.Now().Unix()}
	err := s.store.mutate(func(st *state) error {
		if s.store.userByName(q.Username) != nil {
			return errf(409, "nama pengguna sudah dipakai")
		}
		if len(st.Users) >= 50 {
			return errf(400, "maksimal 50 pengguna")
		}
		st.Users = append(st.Users, u)
		return nil
	})
	if err != nil {
		return err
	}
	s.note(r, userOf(r).Username, "panel.user.create", u.Username, "ok", "peran "+u.Role)
	writeJSON(w, 200, map[string]any{"user": publicUser(u)})
	return nil
}

func adminCount(st *state, except string) int {
	n := 0
	for _, u := range st.Users {
		if u.ID != except && u.Role == "admin" && !u.Disabled {
			n++
		}
	}
	return n
}

func (s *Server) handleUserUpdate(w http.ResponseWriter, r *http.Request) error {
	var q struct {
		ID       string
		Role     *string
		Disabled *bool
		Password *string
		Reset2FA bool
	}
	if err := decode(r, &q); err != nil {
		return err
	}
	me := userOf(r)
	var hash string
	if q.Password != nil {
		if err := validPassword(*q.Password); err != nil {
			return errf(400, err.Error())
		}
		hash = hashPassword(*q.Password)
	}
	var name string
	var changes []string
	err := s.store.mutate(func(st *state) error {
		u := s.store.userByID(q.ID)
		if u == nil {
			return errf(404, "pengguna tidak ditemukan")
		}
		name = u.Username
		if q.Role != nil && *q.Role != u.Role {
			if wire.ParseRole(*q.Role) == wire.RoleNone {
				return errf(400, "peran tidak dikenal")
			}
			if u.Role == "admin" && adminCount(st, u.ID) == 0 {
				return errf(400, "harus ada minimal satu admin aktif")
			}
			u.Role = *q.Role
			changes = append(changes, "peran "+*q.Role)
		}
		if q.Disabled != nil && *q.Disabled != u.Disabled {
			if *q.Disabled && u.ID == me.ID {
				return errf(400, "tidak bisa menonaktifkan akun sendiri")
			}
			if *q.Disabled && u.Role == "admin" && adminCount(st, u.ID) == 0 {
				return errf(400, "harus ada minimal satu admin aktif")
			}
			u.Disabled = *q.Disabled
			changes = append(changes, map[bool]string{true: "nonaktif", false: "aktif"}[u.Disabled])
		}
		if hash != "" {
			u.PassHash = hash
			changes = append(changes, "password direset")
		}
		if q.Reset2FA {
			u.TOTP, u.TOTPStep = "", 0
			changes = append(changes, "2FA direset")
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(changes) > 0 && (hash != "" || q.Reset2FA || q.Disabled != nil || q.Role != nil) {
		// Any change of access ends the user's sessions, except the admin's own
		// current one.
		cur := sessionOf(r).ID
		s.store.deleteSessions(func(ss *Session) bool { return ss.UserID == q.ID && ss.ID != cur })
	}
	s.note(r, me.Username, "panel.user.update", name, "ok", strings.Join(changes, ", "))
	writeJSON(w, 200, map[string]any{})
	return nil
}

func (s *Server) handleUserDelete(w http.ResponseWriter, r *http.Request) error {
	var q struct{ ID string }
	if err := decode(r, &q); err != nil {
		return err
	}
	me := userOf(r)
	if q.ID == me.ID {
		return errf(400, "tidak bisa menghapus akun sendiri")
	}
	var name string
	err := s.store.mutate(func(st *state) error {
		for i, u := range st.Users {
			if u.ID == q.ID {
				if u.Role == "admin" && adminCount(st, u.ID) == 0 {
					return errf(400, "harus ada minimal satu admin aktif")
				}
				name = u.Username
				st.Users = append(st.Users[:i], st.Users[i+1:]...)
				return nil
			}
		}
		return errf(404, "pengguna tidak ditemukan")
	})
	if err != nil {
		return err
	}
	s.store.deleteSessions(func(ss *Session) bool { return ss.UserID == q.ID })
	s.note(r, me.Username, "panel.user.delete", name, "ok", "")
	writeJSON(w, 200, map[string]any{})
	return nil
}

func (s *Server) handlePanelSettings(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, 200, map[string]any{"settings": s.store.settings()})
	return nil
}

func (s *Server) handlePanelSettingsSave(w http.ResponseWriter, r *http.Request) error {
	var q Settings
	if err := decode(r, &q); err != nil {
		return err
	}
	if err := q.validate(); err != nil {
		return errf(400, err.Error())
	}
	if err := s.store.mutate(func(st *state) error { st.Settings = q; return nil }); err != nil {
		return err
	}
	s.note(r, userOf(r).Username, "panel.settings.save", "sesi & login", "ok", "")
	writeJSON(w, 200, map[string]any{"settings": q})
	return nil
}
