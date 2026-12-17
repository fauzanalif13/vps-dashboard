package panel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ============================================================================
// Jurnal AI Assistant ke folder Google Drive "0. AI ASSISTANT" › "8. LOGS".
//
// Setiap interaksi (pesan WhatsApp/web, perintah terminal, keputusan, dan
// hasil aksi) ditambahkan ke berkas log harian LOG-YYYY-MM-DD.md. Pencatatan
// bersifat best-effort: kegagalan Drive tidak boleh menggagalkan balasan.
// ============================================================================

const (
	journalRootFolderName = "0. AI ASSISTANT"
	journalLogsFolderName = "8. LOGS"
	journalMaxRunes       = 280000
)

type assistantJournalEntry struct {
	Time  time.Time
	Kind  string // wa | web | terminal | bot
	Actor string
	User  string
	Reply string
	Tools []AssistantToolEvent
	Model string
	Err   string
	Body  string // markdown siap pakai (dipakai hook terminal Claude Code)
}

func journalTZParts(t time.Time, tz string) (date, clock, zone string) {
	loc, err := time.LoadLocation(tz)
	if err != nil || loc == nil {
		loc = time.Local
	}
	lt := t.In(loc)
	return lt.Format("2006-01-02"), lt.Format("15:04"), lt.Format("MST")
}

func journalKindLabel(kind string) string {
	switch kind {
	case "wa":
		return "WhatsApp"
	case "web":
		return "Web"
	case "terminal":
		return "Terminal"
	case "bot":
		return "Bot WhatsApp"
	}
	if strings.TrimSpace(kind) == "" {
		return "Interaksi"
	}
	return kind
}

func formatJournalEntry(e assistantJournalEntry, tz string) string {
	_, clock, zone := journalTZParts(e.Time, tz)
	label := journalKindLabel(e.Kind)
	actor := strings.TrimSpace(e.Actor)
	var b strings.Builder
	fmt.Fprintf(&b, "\n## %s %s · %s", clock, zone, label)
	if actor != "" {
		b.WriteString(" · " + actor)
	}
	b.WriteString("\n")
	if body := strings.TrimSpace(e.Body); body != "" {
		b.WriteString(body)
		if !strings.HasSuffix(body, "\n") {
			b.WriteString("\n")
		}
		return b.String()
	}
	if u := strings.TrimSpace(e.User); u != "" {
		fmt.Fprintf(&b, "- **Pengguna:** %s\n", clipRunes(u, 2000))
	}
	if r := strings.TrimSpace(e.Reply); r != "" {
		fmt.Fprintf(&b, "- **Asisten:** %s\n", clipRunes(r, 4000))
	}
	if len(e.Tools) > 0 {
		parts := make([]string, 0, len(e.Tools))
		for _, t := range e.Tools {
			s := strings.TrimSpace(t.Name)
			if strings.TrimSpace(t.Summary) != "" && !strings.HasPrefix(t.Summary, t.Name+" ·") {
				s += " · " + strings.TrimSpace(t.Summary)
			} else if strings.TrimSpace(t.Summary) != "" {
				s = t.Summary
			}
			if t.OK {
				s += " (ok)"
			} else {
				s += " (gagal"
				if strings.TrimSpace(t.Error) != "" {
					s += ": " + clipRunes(t.Error, 120)
				}
				s += ")"
			}
			parts = append(parts, s)
		}
		fmt.Fprintf(&b, "- **Alat:** %s\n", strings.Join(parts, "; "))
	}
	if e.Model != "" {
		fmt.Fprintf(&b, "- **Model:** %s\n", e.Model)
	}
	if errText := strings.TrimSpace(e.Err); errText != "" {
		fmt.Fprintf(&b, "- **Galat:** %s\n", clipRunes(errText, 500))
	}
	return b.String()
}

func journalCombine(base, date, tz, entry string) string {
	if strings.TrimSpace(base) == "" {
		base = fmt.Sprintf("# 8. LOGS — Log Harian Asisten (%s)\n\n"+
			"_Catatan otomatis percakapan WhatsApp/web, perintah terminal, keputusan, dan hasil aksi. Zona waktu: %s._\n", date, tz)
	}
	if !strings.HasSuffix(base, "\n") {
		base += "\n"
	}
	content := base + entry
	if r := []rune(content); len(r) > journalMaxRunes {
		head := fmt.Sprintf("# 8. LOGS — Log Harian Asisten (%s)\n\n"+
			"_Catatan otomatis percakapan WhatsApp/web, perintah terminal, keputusan, dan hasil aksi. Zona waktu: %s._\n\n"+
			"_(Bagian lama dipangkas otomatis.)_\n", date, tz)
		keep := journalMaxRunes - len([]rune(head))
		if keep < 1000 {
			keep = 1000
		}
		content = head + string(r[len(r)-keep:])
	}
	return content
}

func (s *Server) journalFolderLocked(ctx context.Context, account, name, parent string) (string, error) {
	key := account + "|" + name + "|" + parent
	if s.journalFolders == nil {
		s.journalFolders = map[string]string{}
	}
	if id := s.journalFolders[key]; id != "" {
		return id, nil
	}
	q := fmt.Sprintf("name = '%s' and mimeType = 'application/vnd.google-apps.folder' and trashed = false", escapeDriveQuery(name))
	if parent != "" {
		q += fmt.Sprintf(" and '%s' in parents", escapeDriveQuery(parent))
	}
	params := url.Values{}
	params.Set("q", q)
	params.Set("pageSize", "10")
	params.Set("fields", "files(id,name)")
	var out struct {
		Files []driveFile `json:"files"`
	}
	if err := googleJSON(ctx, s, account, http.MethodGet, googleDriveAPI+"/files?"+params.Encode(), nil, &out); err != nil {
		return "", err
	}
	if len(out.Files) == 0 {
		return "", fmt.Errorf("folder Drive %q tidak ditemukan", name)
	}
	s.journalFolders[key] = out.Files[0].ID
	return out.Files[0].ID, nil
}

// assistantJournalAppend menambahkan satu entri ke log harian di Drive.
// Penulisan diserialisasi agar dua entri bersamaan tidak saling menimpa.
func (s *Server) assistantJournalAppend(ctx context.Context, e assistantJournalEntry) error {
	if s == nil || s.assistant == nil {
		return errors.New("AI Assistant belum siap")
	}
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	s.journalMu.Lock()
	defer s.journalMu.Unlock()

	acct, err := s.assistantPickAccount("")
	if err != nil {
		return err
	}
	rootID, err := s.journalFolderLocked(ctx, acct.ID, journalRootFolderName, "")
	if err != nil {
		return err
	}
	logsID, err := s.journalFolderLocked(ctx, acct.ID, journalLogsFolderName, rootID)
	if err != nil {
		return err
	}
	tz := assistantDefaultTZ(s)
	date, _, _ := journalTZParts(e.Time, tz)
	name := "LOG-" + date + ".md"

	params := url.Values{}
	params.Set("q", fmt.Sprintf("name = '%s' and '%s' in parents and trashed = false",
		escapeDriveQuery(name), escapeDriveQuery(logsID)))
	params.Set("pageSize", "5")
	params.Set("fields", "files(id,name,mimeType)")
	var out struct {
		Files []driveFile `json:"files"`
	}
	if err := googleJSON(ctx, s, acct.ID, http.MethodGet, googleDriveAPI+"/files?"+params.Encode(), nil, &out); err != nil {
		return err
	}
	entry := formatJournalEntry(e, tz)
	if len(out.Files) > 0 {
		id := out.Files[0].ID
		raw, rerr := s.googleAPIRequest(ctx, acct.ID, http.MethodGet,
			googleDriveAPI+"/files/"+url.PathEscape(id)+"?alt=media", nil, "")
		if rerr != nil {
			return rerr
		}
		content := journalCombine(string(raw), date, tz, entry)
		_, uerr := assistantDriveUpdate(ctx, s, map[string]any{
			"account": acct.ID, "fileId": id, "content": content, "mimeType": "text/markdown",
		})
		return uerr
	}
	content := journalCombine("", date, tz, entry)
	_, cerr := assistantDriveCreate(ctx, s, map[string]any{
		"account": acct.ID, "name": name, "folderId": logsID,
		"mimeType": "text/markdown", "content": content,
	})
	return cerr
}

// journalAssistantTurn mencatat satu giliran percakapan AI Assistant.
func (a *assistantService) journalAssistantTurn(source, actor, userText string, msg AssistantMessage) {
	if a == nil || a.s == nil {
		return
	}
	kind := strings.TrimSpace(source)
	if kind == "" {
		kind = "web"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	e := assistantJournalEntry{
		Time: time.Now(), Kind: kind, Actor: actor, User: userText,
		Reply: msg.Text, Tools: msg.Tools, Model: msg.Model, Err: msg.Error,
	}
	if err := a.s.assistantJournalAppend(ctx, e); err != nil && a.s.log != nil {
		a.s.log.Warn("assistant journal", "err", err)
	}
}

// journalBotMessage mencatat pesan WhatsApp yang dijawab bot biasa (bukan
// jalur AI Assistant). Jalur asisten sudah dicatat di runTurn.
func (n *notifyService) journalBotMessage(phone, intent, model, userText, reply, aiErr string) {
	if n == nil || n.s == nil {
		return
	}
	kind := "bot"
	if intent == "terminal_forward" {
		kind = "terminal"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	e := assistantJournalEntry{
		Time: time.Now(), Kind: kind, Actor: "whatsapp:" + phone,
		User: userText, Reply: reply, Model: model, Err: aiErr,
	}
	if err := n.s.assistantJournalAppend(ctx, e); err != nil && n.s.log != nil {
		n.s.log.Warn("assistant journal", "err", err)
	}
}
