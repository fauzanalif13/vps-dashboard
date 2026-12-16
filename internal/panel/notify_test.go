package panel

import (
	"strings"
	"testing"
	"time"
)

func TestRenderTemplateNote(t *testing.T) {
	vars := map[string]string{"server": "VPS", "judul": "Backup", "detail": "", "waktu": "16 Des 2026 10:00 WITA"}
	known := []string{"server", "judul", "detail", "waktu"}
	tpl := "*{server} · {judul}*\n{detail}\n\n\n_{waktu}_"
	got := renderTemplate(tpl, vars, known)
	if got != "*VPS · Backup*\n\n_16 Des 2026 10:00 WITA_" {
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
	st := NotifySettings{QuietEnabled: true, QuietStart: "21:00", QuietEnd: "06:00", Timezone: "Asia/Makassar"}
	loc, _ := time.LoadLocation("Asia/Makassar")
	if !inQuietHours(time.Date(2026, 12, 16, 22, 30, 0, 0, loc), st) {
		t.Error("22:30 WITA should be quiet")
	}
	if !inQuietHours(time.Date(2026, 12, 16, 5, 59, 0, 0, loc), st) {
		t.Error("05:59 WITA should be quiet")
	}
	if inQuietHours(time.Date(2026, 12, 16, 6, 0, 0, 0, loc), st) {
		t.Error("06:00 WITA should not be quiet")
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
