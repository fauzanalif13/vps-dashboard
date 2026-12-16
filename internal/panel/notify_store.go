package panel

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const notifyLogKeep = 1000
const notifyBotLogKeep = 100

type notifyStore struct {
	mu   sync.Mutex
	path string
	cfg  NotifyConfig
}

func openNotifyStore(dir string, envAllow []string) (*notifyStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	st := &notifyStore{path: filepath.Join(dir, "notify.json")}
	b, err := os.ReadFile(st.path)
	if err == nil {
		if err := json.Unmarshal(b, &st.cfg); err != nil {
			return nil, err
		}
		st.normalizeLocked()
	} else if os.IsNotExist(err) {
		st.cfg = defaultNotifyConfig(normalizeAllow(envAllow))
	} else {
		return nil, err
	}
	return st, st.saveLocked()
}

func normalizeAllow(list []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, raw := range list {
		d := normalizePhoneDigits(raw)
		if d == "" {
			// allow env may already be full digits; keep 8-15 digit ids as-is
			d = strings.TrimSpace(raw)
			for _, r := range d {
				if r < '0' || r > '9' {
					d = ""
					break
				}
			}
			if len(d) < 8 || len(d) > 15 {
				continue
			}
		}
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

func (s *notifyStore) normalizeLocked() {
	def := defaultNotifyConfig(nil)
	st := &s.cfg
	if st.Settings.QuietStart == "" || !validHHMM(st.Settings.QuietStart) {
		st.Settings.QuietStart = def.Settings.QuietStart
	}
	if st.Settings.QuietEnd == "" || !validHHMM(st.Settings.QuietEnd) {
		st.Settings.QuietEnd = def.Settings.QuietEnd
	}
	if st.Settings.Timezone == "" {
		st.Settings.Timezone = def.Settings.Timezone
	} else if _, err := time.LoadLocation(st.Settings.Timezone); err != nil {
		st.Settings.Timezone = def.Settings.Timezone
	}
	if st.Settings.DiskPercent < 50 || st.Settings.DiskPercent > 99 {
		st.Settings.DiskPercent = def.Settings.DiskPercent
	}
	if st.Settings.MemPercent < 50 || st.Settings.MemPercent > 99 {
		st.Settings.MemPercent = def.Settings.MemPercent
	}
	if st.Settings.AlertRepeatHours < 1 || st.Settings.AlertRepeatHours > 168 {
		st.Settings.AlertRepeatHours = def.Settings.AlertRepeatHours
	}
	// Ensure every built-in category exists, with order stable.
	byKey := map[string]NotifyCategory{}
	for _, c := range st.Categories {
		byKey[c.Key] = c
	}
	cats := make([]NotifyCategory, 0, len(st.Categories)+len(builtinCategories))
	for _, d := range builtinCategories {
		if c, ok := byKey[d.Key]; ok {
			c.Builtin = true
			c.Name = d.Name
			c.Description = d.Description
			if strings.TrimSpace(c.Template) == "" {
				c.Template = d.Template
			}
			cats = append(cats, c)
			delete(byKey, d.Key)
		} else {
			cats = append(cats, d)
		}
	}
	for _, c := range st.Categories {
		if _, left := byKey[c.Key]; left {
			c.Builtin = false
			if strings.TrimSpace(c.Template) == "" {
				c.Template = customCategoryTemplate
			}
			cats = append(cats, c)
			delete(byKey, c.Key)
		}
	}
	st.Categories = cats
	if st.Recipients == nil {
		st.Recipients = []NotifyRecipient{}
	}
	for i := range st.Recipients {
		if st.Recipients[i].Enabled == false && st.Recipients[i].ID == "" {
			st.Recipients[i].Enabled = true
		}
		if st.Recipients[i].Categories == nil {
			st.Recipients[i].Categories = []string{}
		}
	}
	if st.Bot.Templates.Greeting == "" {
		st.Bot.Templates.Greeting = def.Bot.Templates.Greeting
	}
	if st.Bot.Templates.Help == "" {
		st.Bot.Templates.Help = def.Bot.Templates.Help
	}
	if st.Bot.Templates.Unknown == "" {
		st.Bot.Templates.Unknown = def.Bot.Templates.Unknown
	}
	if st.Bot.Templates.Forward == "" {
		st.Bot.Templates.Forward = def.Bot.Templates.Forward
	}
	if st.Bot.Allow == nil {
		st.Bot.Allow = []string{}
	}
	normalizeBotAI(&st.Bot.AI)
	if st.BotChats == nil {
		st.BotChats = map[string][]BotChatMessage{}
	}
	if st.AlertAt == nil {
		st.AlertAt = map[string]int64{}
	}
	if st.Log == nil {
		st.Log = []NotifyLogEntry{}
	}
	if st.BotLog == nil {
		st.BotLog = []BotLogEntry{}
	}
	if st.CursorAgent == 0 {
		st.CursorAgent = -1
	}
	if st.CursorHost == 0 {
		st.CursorHost = -1
	}
}

func (s *notifyStore) saveLocked() error {
	b, err := json.MarshalIndent(s.cfg, "", " ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *notifyStore) update(fn func(*NotifyConfig) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(&s.cfg); err != nil {
		return err
	}
	if len(s.cfg.Log) > notifyLogKeep {
		s.cfg.Log = append([]NotifyLogEntry(nil), s.cfg.Log[len(s.cfg.Log)-notifyLogKeep:]...)
	}
	if len(s.cfg.BotLog) > notifyBotLogKeep {
		s.cfg.BotLog = append([]BotLogEntry(nil), s.cfg.BotLog[len(s.cfg.BotLog)-notifyBotLogKeep:]...)
	}
	return s.saveLocked()
}

func (s *notifyStore) settings() NotifySettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Settings
}

func (s *notifyStore) cursors() (int64, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.CursorAgent, s.cfg.CursorHost
}

func (s *notifyStore) setCursors(a, h int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	if a > s.cfg.CursorAgent && a >= 0 {
		s.cfg.CursorAgent = a
		changed = true
	}
	if h > s.cfg.CursorHost && h >= 0 {
		s.cfg.CursorHost = h
		changed = true
	}
	if changed {
		_ = s.saveLocked()
	}
}

func cloneStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return append([]string(nil), in...)
}

func cloneCategory(c NotifyCategory) NotifyCategory { return c }

func cloneRecipient(r NotifyRecipient) NotifyRecipient {
	r.Categories = cloneStrings(r.Categories)
	return r
}

func cloneLogEntry(e NotifyLogEntry) NotifyLogEntry {
	if e.Data != nil {
		d := make(map[string]string, len(e.Data))
		for k, v := range e.Data {
			d[k] = v
		}
		e.Data = d
	}
	if e.Deliveries != nil {
		e.Deliveries = append([]Delivery(nil), e.Deliveries...)
	}
	return e
}

func (s *notifyStore) categories() []NotifyCategory {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]NotifyCategory, len(s.cfg.Categories))
	for i, c := range s.cfg.Categories {
		out[i] = cloneCategory(c)
	}
	return out
}

func (s *notifyStore) category(key string) (NotifyCategory, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.cfg.Categories {
		if c.Key == key {
			return cloneCategory(c), true
		}
	}
	return NotifyCategory{}, false
}

func (s *notifyStore) recipients() []NotifyRecipient {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]NotifyRecipient, len(s.cfg.Recipients))
	for i, r := range s.cfg.Recipients {
		out[i] = cloneRecipient(r)
	}
	return out
}

// recipientsFor returns enabled recipients subscribed to a category. An empty
// Categories list means "all categories".
func (s *notifyStore) recipientsFor(catKey string) []NotifyRecipient {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []NotifyRecipient{}
	for _, r := range s.cfg.Recipients {
		if !r.Enabled || r.Target == "" {
			continue
		}
		if len(r.Categories) == 0 {
			out = append(out, cloneRecipient(r))
			continue
		}
		for _, k := range r.Categories {
			if k == catKey {
				out = append(out, cloneRecipient(r))
				break
			}
		}
	}
	return out
}

func (s *notifyStore) botConfig() BotConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.cfg.Bot
	b.Allow = cloneStrings(b.Allow)
	return b
}

func (s *notifyStore) appendLog(e NotifyLogEntry) NotifyLogEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.ID == "" {
		e.ID = randomID(6)
	}
	if e.TS == 0 {
		e.TS = time.Now().Unix()
	}
	s.cfg.Log = append(s.cfg.Log, e)
	if len(s.cfg.Log) > notifyLogKeep {
		s.cfg.Log = append([]NotifyLogEntry(nil), s.cfg.Log[len(s.cfg.Log)-notifyLogKeep:]...)
	}
	_ = s.saveLocked()
	return cloneLogEntry(e)
}

func (s *notifyStore) updateLog(id string, fn func(*NotifyLogEntry)) (NotifyLogEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Log {
		if s.cfg.Log[i].ID == id {
			fn(&s.cfg.Log[i])
			_ = s.saveLocked()
			return cloneLogEntry(s.cfg.Log[i]), true
		}
	}
	return NotifyLogEntry{}, false
}

func (s *notifyStore) getLog(id string) (NotifyLogEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.cfg.Log {
		if e.ID == id {
			return cloneLogEntry(e), true
		}
	}
	return NotifyLogEntry{}, false
}

func (s *notifyStore) logEntries(category, status string, offset, limit int) ([]NotifyLogEntry, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	total := 0
	out := []NotifyLogEntry{}
	for i := len(s.cfg.Log) - 1; i >= 0; i-- {
		e := s.cfg.Log[i]
		if category != "" && e.Category != category {
			continue
		}
		if status != "" && e.Status != status {
			continue
		}
		if total >= offset && len(out) < limit {
			out = append(out, cloneLogEntry(e))
		}
		total++
	}
	return out, total
}

func (s *notifyStore) pendingLogs() []NotifyLogEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []NotifyLogEntry{}
	for _, e := range s.cfg.Log {
		if e.Status == "menunggu" {
			out = append(out, cloneLogEntry(e))
		}
	}
	return out
}

var botModelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,119}$`)

// normalizeBotAI fills defaults (legacy configs had no AI block) and clamps
// values so a bad edit can never break replies.
func normalizeBotAI(a *BotAIConfig) {
	def := defaultBotAI
	if strings.TrimSpace(a.Mode) == "" {
		*a = def
		return
	}
	switch a.Mode {
	case "natural", "hybrid", "template":
	default:
		a.Mode = def.Mode
	}
	if a.Temperature <= 0 || a.Temperature > 1.5 {
		a.Temperature = def.Temperature
	}
	if a.MaxWords < 20 || a.MaxWords > 600 {
		a.MaxWords = def.MaxWords
	}
	if a.HistoryTurns < 0 || a.HistoryTurns > 40 {
		a.HistoryTurns = def.HistoryTurns
	}
	if a.TypingDelayMs < 0 || a.TypingDelayMs > 5000 {
		a.TypingDelayMs = def.TypingDelayMs
	}
	a.Name = strings.TrimSpace(a.Name)
	if a.Name == "" {
		a.Name = def.Name
	}
	if len([]rune(a.Name)) > 80 {
		a.Name = string([]rune(a.Name)[:80])
	}
	if strings.TrimSpace(a.Persona) == "" {
		a.Persona = def.Persona
	}
	if len([]rune(a.Persona)) > 8000 {
		a.Persona = string([]rune(a.Persona)[:8000])
	}
	if len([]rune(a.Knowledge)) > 12000 {
		a.Knowledge = string([]rune(a.Knowledge)[:12000])
	}
	a.Model = strings.TrimSpace(a.Model)
}

const botChatKeep = 40
const botChatMaxChats = 100

func cloneBotMessage(m BotChatMessage) BotChatMessage { return m }

func (s *notifyStore) botChat(chat string) []BotChatMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := s.cfg.BotChats[chat]
	out := make([]BotChatMessage, len(src))
	for i, m := range src {
		out[i] = cloneBotMessage(m)
	}
	return out
}

func (s *notifyStore) botChats() map[string][]BotChatMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]BotChatMessage, len(s.cfg.BotChats))
	for k, v := range s.cfg.BotChats {
		cp := make([]BotChatMessage, len(v))
		copy(cp, v)
		out[k] = cp
	}
	return out
}

func (s *notifyStore) appendBotTurn(chat string, msgs ...BotChatMessage) {
	if chat == "" || len(msgs) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cfg.BotChats == nil {
		s.cfg.BotChats = map[string][]BotChatMessage{}
	}
	for _, m := range msgs {
		if m.TS == 0 {
			m.TS = time.Now().Unix()
		}
		if m.Role != "assistant" {
			m.Role = "user"
		}
		m.Text = clipRunes(m.Text, 4000)
		s.cfg.BotChats[chat] = append(s.cfg.BotChats[chat], m)
	}
	if len(s.cfg.BotChats[chat]) > botChatKeep {
		s.cfg.BotChats[chat] = append([]BotChatMessage(nil), s.cfg.BotChats[chat][len(s.cfg.BotChats[chat])-botChatKeep:]...)
	}
	// Bound the number of stored conversations; evict the least recently active.
	if len(s.cfg.BotChats) > botChatMaxChats {
		oldestKey, oldestTS := "", int64(0)
		for k, v := range s.cfg.BotChats {
			if k == "__test__" {
				continue
			}
			var ts int64
			if len(v) > 0 {
				ts = v[len(v)-1].TS
			}
			if oldestKey == "" || ts < oldestTS {
				oldestKey, oldestTS = k, ts
			}
		}
		if oldestKey != "" {
			delete(s.cfg.BotChats, oldestKey)
		}
	}
	_ = s.saveLocked()
}

func (s *notifyStore) clearBotChat(chat string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if chat == "*" {
		s.cfg.BotChats = map[string][]BotChatMessage{}
	} else if chat != "" {
		delete(s.cfg.BotChats, chat)
	}
	_ = s.saveLocked()
}

func (s *notifyStore) appendBotLog(e BotLogEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.TS == 0 {
		e.TS = time.Now().Unix()
	}
	s.cfg.BotLog = append(s.cfg.BotLog, e)
	if len(s.cfg.BotLog) > notifyBotLogKeep {
		s.cfg.BotLog = append([]BotLogEntry(nil), s.cfg.BotLog[len(s.cfg.BotLog)-notifyBotLogKeep:]...)
	}
	_ = s.saveLocked()
}

func (s *notifyStore) botLogs() []BotLogEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]BotLogEntry(nil), s.cfg.BotLog...)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func (s *notifyStore) alertMap() map[string]int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]int64, len(s.cfg.AlertAt))
	for k, v := range s.cfg.AlertAt {
		out[k] = v
	}
	return out
}

func (s *notifyStore) setAlerts(m map[string]int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.AlertAt = m
	_ = s.saveLocked()
}

// ---------- validation / mutations ----------

func validNotifySettings(v NotifySettings) error {
	if !validHHMM(v.QuietStart) || !validHHMM(v.QuietEnd) {
		return errors.New("jam tenang harus berformat HH:MM")
	}
	if _, err := time.LoadLocation(v.Timezone); err != nil {
		return errors.New("zona waktu tidak dikenal")
	}
	if v.DiskPercent < 50 || v.DiskPercent > 99 {
		return errors.New("batas disk harus 50–99%")
	}
	if v.MemPercent < 50 || v.MemPercent > 99 {
		return errors.New("batas memori harus 50–99%")
	}
	if v.AlertRepeatHours < 1 || v.AlertRepeatHours > 168 {
		return errors.New("ulang peringatan harus 1–168 jam")
	}
	return nil
}

func (s *notifyStore) saveSettings(v NotifySettings) (NotifySettings, error) {
	if err := validNotifySettings(v); err != nil {
		return NotifySettings{}, err
	}
	err := s.update(func(c *NotifyConfig) error { c.Settings = v; return nil })
	return v, err
}

var catKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{0,31}$`)

func (s *notifyStore) upsertCategory(in NotifyCategory, isNew bool) (NotifyCategory, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 60 {
		return NotifyCategory{}, errors.New("nama kategori wajib diisi (maks. 60 karakter)")
	}
	in.Description = strings.TrimSpace(in.Description)
	if len([]rune(in.Description)) > 240 {
		in.Description = string([]rune(in.Description)[:240])
	}
	in.Template = strings.ReplaceAll(in.Template, "\r\n", "\n")
	if strings.TrimSpace(in.Template) == "" {
		in.Template = customCategoryTemplate
	}
	if len(in.Template) > 4000 {
		return NotifyCategory{}, errors.New("template terlalu panjang (maks. 4000 karakter)")
	}
	var out NotifyCategory
	err := s.update(func(c *NotifyConfig) error {
		if isNew {
			key := slugKey(in.Name)
			if key == "" {
				key = "kategori"
			}
			if !catKeyRe.MatchString(key) {
				key = key[:min(len(key), 28)]
			}
			for {
				dup := false
				for _, x := range c.Categories {
					if x.Key == key {
						dup = true
						break
					}
				}
				if !dup {
					break
				}
				key += "_2"
			}
			in.Key = key
			in.Builtin = false
			c.Categories = append(c.Categories, in)
			out = in
			return nil
		}
		for i := range c.Categories {
			if c.Categories[i].Key == in.Key {
				if c.Categories[i].Builtin {
					// built-in: name & description fixed, only enabled/template editable
					c.Categories[i].Enabled = in.Enabled
					c.Categories[i].Template = in.Template
				} else {
					c.Categories[i].Name = in.Name
					c.Categories[i].Description = in.Description
					c.Categories[i].Enabled = in.Enabled
					c.Categories[i].Template = in.Template
				}
				out = c.Categories[i]
				return nil
			}
		}
		return errors.New("kategori tidak ditemukan")
	})
	return out, err
}

func (s *notifyStore) deleteCategory(key string) error {
	return s.update(func(c *NotifyConfig) error {
		for i, x := range c.Categories {
			if x.Key == key {
				if x.Builtin {
					return errors.New("kategori bawaan tidak dapat dihapus (nonaktifkan saja)")
				}
				c.Categories = append(c.Categories[:i], c.Categories[i+1:]...)
				for r := range c.Recipients {
					kept := c.Recipients[r].Categories[:0]
					for _, k := range c.Recipients[r].Categories {
						if k != key {
							kept = append(kept, k)
						}
					}
					c.Recipients[r].Categories = kept
				}
				return nil
			}
		}
		return errors.New("kategori tidak ditemukan")
	})
}

func (s *notifyStore) resetCategoryTemplate(key string) (NotifyCategory, error) {
	var defTpl string
	found := false
	for _, d := range builtinCategories {
		if d.Key == key {
			defTpl, found = d.Template, true
			break
		}
	}
	if !found {
		return NotifyCategory{}, errors.New("hanya kategori bawaan yang punya template bawaan")
	}
	var out NotifyCategory
	err := s.update(func(c *NotifyConfig) error {
		for i := range c.Categories {
			if c.Categories[i].Key == key {
				c.Categories[i].Template = defTpl
				out = c.Categories[i]
				return nil
			}
		}
		return errors.New("kategori tidak ditemukan")
	})
	return out, err
}

func (s *notifyStore) upsertRecipient(in NotifyRecipient) (NotifyRecipient, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 60 {
		return NotifyRecipient{}, errors.New("nama penerima wajib diisi (maks. 60 karakter)")
	}
	target, kind, err := normalizeChatTarget(in.Target)
	if err != nil {
		return NotifyRecipient{}, err
	}
	if in.Type != "" && in.Type != kind {
		// trust the normalized target; a group id @g.us is always a group
		if kind == "grup" {
			in.Type = "grup"
		} else if in.Type != "pribadi" {
			return NotifyRecipient{}, errors.New("jenis penerima tidak cocok dengan tujuan")
		}
	}
	in.Target, in.Type = target, kind
	if in.Categories == nil {
		in.Categories = []string{}
	}
	// keep only existing categories
	s.mu.Lock()
	validCats := map[string]bool{}
	for _, c := range s.cfg.Categories {
		validCats[c.Key] = true
	}
	kept := make([]string, 0, len(in.Categories))
	seen := map[string]bool{}
	for _, k := range in.Categories {
		if validCats[k] && !seen[k] {
			seen[k] = true
			kept = append(kept, k)
		}
	}
	s.mu.Unlock()
	in.Categories = kept

	var out NotifyRecipient
	err = s.update(func(c *NotifyConfig) error {
		if in.ID == "" {
			in.ID = randomID(5)
			c.Recipients = append(c.Recipients, in)
			out = in
			return nil
		}
		for i := range c.Recipients {
			if c.Recipients[i].ID == in.ID {
				c.Recipients[i] = in
				out = in
				return nil
			}
		}
		return errors.New("penerima tidak ditemukan")
	})
	return out, err
}

func (s *notifyStore) deleteRecipient(id string) error {
	return s.update(func(c *NotifyConfig) error {
		for i, r := range c.Recipients {
			if r.ID == id {
				c.Recipients = append(c.Recipients[:i], c.Recipients[i+1:]...)
				return nil
			}
		}
		return errors.New("penerima tidak ditemukan")
	})
}

func (s *notifyStore) saveBot(b BotConfig) (BotConfig, error) {
	b.Allow = normalizeAllow(b.Allow)
	if strings.TrimSpace(b.AI.Mode) == "" {
		b.AI = defaultBotAI
	}
	switch b.AI.Mode {
	case "natural", "hybrid", "template":
	default:
		return BotConfig{}, errors.New("mode jawaban bot tidak dikenal")
	}
	b.AI.Model = strings.TrimSpace(b.AI.Model)
	if b.AI.Model != "" && !botModelRe.MatchString(b.AI.Model) {
		return BotConfig{}, errors.New("nama model AI tidak valid")
	}
	if b.AI.Temperature <= 0 || b.AI.Temperature > 1.5 {
		return BotConfig{}, errors.New("temperature harus antara 0.1 dan 1.5")
	}
	if b.AI.MaxWords < 20 || b.AI.MaxWords > 600 {
		return BotConfig{}, errors.New("batas kata harus 20–600")
	}
	if b.AI.HistoryTurns < 0 || b.AI.HistoryTurns > 40 {
		return BotConfig{}, errors.New("riwayat percakapan harus 0–40 pesan")
	}
	if b.AI.TypingDelayMs < 0 || b.AI.TypingDelayMs > 5000 {
		return BotConfig{}, errors.New("jeda mengetik harus 0–5000 ms")
	}
	b.AI.Name = strings.TrimSpace(b.AI.Name)
	if len([]rune(b.AI.Name)) > 80 {
		return BotConfig{}, errors.New("nama asisten maks. 80 karakter")
	}
	if len([]rune(b.AI.Persona)) > 8000 {
		return BotConfig{}, errors.New("kepribadian maks. 8000 karakter")
	}
	if len([]rune(b.AI.Knowledge)) > 12000 {
		return BotConfig{}, errors.New("pengetahuan tambahan maks. 12000 karakter")
	}
	normalizeBotAI(&b.AI)
	if strings.TrimSpace(b.Templates.Greeting) == "" {
		b.Templates.Greeting = defaultBotTemplates.Greeting
	}
	if strings.TrimSpace(b.Templates.Help) == "" {
		b.Templates.Help = defaultBotTemplates.Help
	}
	if strings.TrimSpace(b.Templates.Unknown) == "" {
		b.Templates.Unknown = defaultBotTemplates.Unknown
	}
	if strings.TrimSpace(b.Templates.Forward) == "" {
		b.Templates.Forward = defaultBotTemplates.Forward
	}
	if len([]rune(b.Templates.Greeting)) > 2000 || len([]rune(b.Templates.Help)) > 2000 || len([]rune(b.Templates.Unknown)) > 2000 || len([]rune(b.Templates.Forward)) > 2000 {
		return BotConfig{}, errors.New("template bot terlalu panjang (maks. 2000 karakter)")
	}
	err := s.update(func(c *NotifyConfig) error { c.Bot = b; return nil })
	return b, err
}
