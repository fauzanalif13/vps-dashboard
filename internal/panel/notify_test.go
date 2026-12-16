package panel

import (
	"strings"
	"testing"
	"time"
)

func TestRenderTemplateNote(t *testing.T) {
	vars := map[string]string{"server": "VPS", "judul": "Backup", "detail": "", "waktu": "16 Des 2026 10:00 WIB"}
	known := []string{"server", "judul", "detail", "waktu"}
	tpl := "*{server} · {judul}*\n{detail}\n\n\n_{waktu}_"
	got := renderTemplate(tpl, vars, known)
	if got != "*VPS · Backup*\n\n_16 Des 2026 10:00 WIB_" {
		t.Fatalf("render = %q", got)
	}
	if got := renderTemplate("Halo {unknown}", vars, known); got != "Halo {unknown}" {
		t.Fatalf("unknown var should stay: %q", got)
	}
}

func TestNormalizeChatTarget(t *testing.T) {
	cases := map[string][2]string{
		"0812-3456-7890":          {"6281234567890@c.us", "pribadi"},
		"6281234567890@c.us":      {"6281234567890@c.us", "pribadi"},
		"120363012345678901@g.us": {"120363012345678901@g.us", "grup"},
	}
	for in, want := range cases {
		tgt, kind, err := normalizeChatTarget(in)
		if err != nil || tgt != want[0] || kind != want[1] {
			t.Errorf("normalizeChatTarget(%q) = %q, %q, %v", in, tgt, kind, err)
		}
	}
	for _, bad := range []string{"", "123", "abc"} {
		if _, _, err := normalizeChatTarget(bad); err == nil {
			t.Errorf("normalizeChatTarget(%q) accepted", bad)
		}
	}
}

func TestQuietHours(t *testing.T) {
	st := NotifySettings{QuietEnabled: true, QuietStart: "21:00", QuietEnd: "06:00", Timezone: "Asia/Jakarta"}
	loc, _ := time.LoadLocation("Asia/Jakarta")
	if !inQuietHours(time.Date(2026, 12, 16, 22, 30, 0, 0, loc), st) {
		t.Error("22:30 WIB should be quiet")
	}
	if !inQuietHours(time.Date(2026, 12, 16, 5, 59, 0, 0, loc), st) {
		t.Error("05:59 WIB should be quiet")
	}
	if inQuietHours(time.Date(2026, 12, 16, 6, 0, 0, 0, loc), st) {
		t.Error("06:00 WIB should not be quiet")
	}
	st.QuietEnabled = false
	if inQuietHours(time.Date(2026, 12, 16, 22, 30, 0, 0, loc), st) {
		t.Error("disabled quiet hours should never match")
	}
}

func TestNotifyStoreDefaultsAndCRUD(t *testing.T) {
	dir := t.TempDir()
	st, err := openNotifyStore(dir, []string{"0812 3456 7890"})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.categories()) != len(builtinCategories) {
		t.Fatalf("categories = %d", len(st.categories()))
	}
	if bot := st.botConfig(); len(bot.Allow) != 1 || bot.Allow[0] != "6281234567890" {
		t.Fatalf("allow = %v", bot.Allow)
	}
	cat, err := st.upsertCategory(NotifyCategory{Name: "Kegiatan Khusus", Enabled: true}, true)
	if err != nil || cat.Key == "" || cat.Builtin {
		t.Fatalf("custom category: %+v %v", cat, err)
	}
	rec, err := st.upsertRecipient(NotifyRecipient{Name: "Saya", Target: "081234567890", Enabled: true, Categories: []string{cat.Key}})
	if err != nil || rec.ID == "" || rec.Type != "pribadi" {
		t.Fatalf("recipient: %+v %v", rec, err)
	}
	if got := st.recipientsFor("container"); len(got) != 0 {
		t.Fatalf("recipient should only get custom category: %+v", got)
	}
	if got := st.recipientsFor(cat.Key); len(got) != 1 {
		t.Fatalf("recipient for custom = %d", len(got))
	}
	if err := st.deleteCategory("container"); err == nil {
		t.Fatal("builtin category deleted")
	}
	if err := st.deleteCategory(cat.Key); err != nil {
		t.Fatal(err)
	}
	if _, err := openNotifyStore(dir, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st.path, "notify.json") {
		t.Fatal("unexpected path")
	}
}

func TestBotAIStoreAndChats(t *testing.T) {
	dir := t.TempDir()
	st, err := openNotifyStore(dir, []string{"6281234567890"})
	if err != nil {
		t.Fatal(err)
	}
	bot := st.botConfig()
	if bot.AI.Mode != "natural" || bot.AI.Model != "" || bot.AI.MaxWords == 0 {
		t.Fatalf("default AI = %+v", bot.AI)
	}
	bot.AI = BotAIConfig{Mode: "natural", Model: "deepseek/deepseek-flash", Temperature: 0.5, MaxWords: 90, HistoryTurns: 8, TypingDelayMs: 300, Name: "Asisten", Persona: "Santai", Knowledge: "Server milik Fauzan."}
	if _, err := st.saveBot(bot); err != nil {
		t.Fatal(err)
	}
	if got := st.botConfig().AI; got.Model != "deepseek/deepseek-flash" || got.MaxWords != 90 {
		t.Fatalf("saved AI = %+v", got)
	}
	bad := bot
	bad.AI.Temperature = 9
	if _, err := st.saveBot(bad); err == nil {
		t.Fatal("temperature out of range accepted")
	}
	bad = bot
	bad.AI.Model = "bad model"
	if _, err := st.saveBot(bad); err == nil {
		t.Fatal("invalid model accepted")
	}
	for i := 0; i < 60; i++ {
		st.appendBotTurn("6281234567890",
			BotChatMessage{TS: int64(1000 + i), Role: "user", Name: "Saya", Text: "halo"},
			BotChatMessage{TS: int64(1000 + i), Role: "assistant", Name: "Asisten", Text: "hai"})
	}
	if msgs := st.botChat("6281234567890"); len(msgs) != botChatKeep {
		t.Fatalf("chat kept = %d, want %d", len(msgs), botChatKeep)
	}
	st.appendBotTurn("__test__", BotChatMessage{Role: "user", Text: "uji"})
	if got := st.botChat("__test__"); len(got) != 1 || got[0].Role != "user" {
		t.Fatalf("test chat = %+v", got)
	}
	st.clearBotChat("6281234567890")
	if got := st.botChat("6281234567890"); len(got) != 0 {
		t.Fatalf("chat not cleared: %d", len(got))
	}
	st.clearBotChat("*")
	if len(st.botChat("__test__")) != 0 {
		t.Fatal("clear all left messages")
	}
}

func TestAssistantAutoRouting(t *testing.T) {
	s, _ := newAssistantTestServer(t)
	n := s.notify

	cases := []struct {
		text string
		want bool
	}{
		{"Tes 123, apakah skrg kamu bisa akses google drive saya?", true},
		{"daftar file di drive saya", true},
		{"kalender saya minggu ini", true},
		{"acara apa saja minggu ini", true},
		{"rute ke kampus", true},
		{"kirim whatsapp ke budi", true},
		{"tambah penerima notifikasi", true},
		{"berapa ram sekarang", false},
		{"cek disk dan docker", false},
		{"file backup di server", false},
		{"jadwal backup kapan", false},
		{"menu", false},
		{"halo", false},
	}
	for _, c := range cases {
		if got := n.shouldRouteToAssistant("6281234567890", c.text); got != c.want {
			t.Errorf("shouldRouteToAssistant(%q) = %v, want %v", c.text, got, c.want)
		}
	}

	// Follow-up in an assistant conversation stays with the assistant, while
	// VPS questions and bot commands still go to the regular bot.
	n.store.appendBotTurn("6281234567890",
		BotChatMessage{TS: 1, Role: "user", Text: "daftar file di drive saya", Source: "assistant"},
		BotChatMessage{TS: 2, Role: "assistant", Text: "Ada 3 file.", Source: "assistant"})
	for _, c := range []struct {
		text string
		want bool
	}{
		{"yang pertama isinya apa", true},
		{"berapa ram sekarang", false},
		{"menu", false},
		{"3", false},
	} {
		if got := n.shouldRouteToAssistant("6281234567890", c.text); got != c.want {
			t.Errorf("follow-up shouldRouteToAssistant(%q) = %v, want %v", c.text, got, c.want)
		}
	}

	// After a regular bot reply, plain chit-chat goes back to the regular bot.
	n.store.appendBotTurn("6281234567890",
		BotChatMessage{TS: 3, Role: "assistant", Text: "RAM aman.", Source: "ai"})
	if n.shouldRouteToAssistant("6281234567890", "halo lagi") {
		t.Error("plain message after regular bot reply should not route to assistant")
	}
}
