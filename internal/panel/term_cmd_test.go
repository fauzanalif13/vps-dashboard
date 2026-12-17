package panel

import (
	"strings"
	"testing"
)

func TestParseTerminalCommand(t *testing.T) {
	cases := []struct {
		raw     string
		action  string
		kind    string
		msg     string
		index   int
		wantErr bool
	}{
		{raw: `!"ls -la"`, action: "send", msg: "ls -la"},
		{raw: `! "echo halo"`, action: "send", msg: "echo halo"},
		{raw: `!"grep "foo" file"`, action: "send", msg: `grep "foo" file`},
		{raw: `!b`, action: "new", kind: "shell"},
		{raw: `!c`, action: "new", kind: "claude"},
		{raw: `!b "ls -la"`, action: "new", kind: "shell", msg: "ls -la"},
		{raw: `!c "kerjakan proyek ini"`, action: "new", kind: "claude", msg: "kerjakan proyek ini"},
		{raw: `!s 2`, action: "select", index: 2},
		{raw: `!s 2 "lanjutkan sesi"`, action: "select", index: 2, msg: "lanjutkan sesi"},
		{raw: "!s 2 \"baris satu\n\nbaris dua\"", action: "select", index: 2, msg: "baris satu\n\nbaris dua"},
		{raw: "!c \"baris satu\nbaris dua\"", action: "new", kind: "claude", msg: "baris satu\nbaris dua"},
		{raw: `!S 3`, action: "select", index: 3},
		{raw: `!close 2`, action: "close", index: 2},
		{raw: `!CLOSE 1`, action: "close", index: 1},
		{raw: `!all`, action: "status"},
		{raw: `!ALL`, action: "status"},
		// Kompatibilitas sintaks lama.
		{raw: `!c -2`, action: "select", index: 2},
		{raw: `!b-3`, action: "select", index: 3},
		{raw: `!baru claude proyek`, action: "new", kind: "claude"},
		{raw: `!#2 lanjutkan`, action: "send", msg: "lanjutkan", index: 2},
		// Pertanyaan/format salah.
		{raw: `lanjutkan`, wantErr: true},
		{raw: `!`, wantErr: true},
		{raw: `!lanjutkan`, wantErr: true},
		{raw: `!"tanpa penutup`, wantErr: true},
		{raw: `!""`, wantErr: true},
		{raw: `!"a" b`, wantErr: true},
		{raw: `!c -0`, wantErr: true},
		{raw: `!s`, wantErr: true},
		{raw: `!s 0`, wantErr: true},
		{raw: `!s 2 tanpa kutip`, wantErr: true},
		{raw: `!c tanpa kutip`, wantErr: true},
		{raw: `!b ""`, wantErr: true},
		{raw: `!close`, wantErr: true},
		{raw: `!close 0`, wantErr: true},
		{raw: `!close dua`, wantErr: true},
		{raw: `!c 2`, wantErr: true},
	}
	for _, tc := range cases {
		cmd, err := parseTerminalCommand(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%q: ingin error, dapat %+v", tc.raw, cmd)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: error tak terduga: %v", tc.raw, err)
			continue
		}
		if cmd.Action != tc.action || cmd.Kind != tc.kind || cmd.Message != tc.msg || cmd.Index != tc.index {
			t.Errorf("%q: dapat %+v, ingin action=%s kind=%s msg=%q index=%d",
				tc.raw, cmd, tc.action, tc.kind, tc.msg, tc.index)
		}
	}
}

func TestParseTerminalCommandHelpOnBadFormat(t *testing.T) {
	_, err := parseTerminalCommand("!halo")
	if err == nil || !strings.Contains(err.Error(), "Format perintah terminal") {
		t.Fatalf("error harus berisi bantuan format, dapat: %v", err)
	}
}

func TestRenderTermSessionsReadable(t *testing.T) {
	n := &notifyService{}
	n.setTermSelectedID("sess-1")
	start := int64(1700000000)
	views := []termView{
		{
			sess: termSessionInfo{ID: "sess-1", Kind: "claude", Title: "Claude Code", Started: start * 1000, Alive: true},
			kind: "claude",
			hw: &pollTerminal{
				Kind: "claude", CWD: "/home/tamalanrea/proyek", Command: "claude", Active: "bash -c npm test",
				Status: "aktif", Started: start, Elapsed: 125, CPU: 12.5,
				LastActivity: 1700000120, LastSummary: "Bash: npm test\nsedang berjalan",
			},
		},
		{
			sess: termSessionInfo{ID: "sess-2", Kind: "claude", Title: "WA: Claude Code", Started: start * 1000, Alive: true},
			kind: "claude",
			hw: &pollTerminal{
				Kind: "claude", CWD: "/home/tamalanrea", Command: "claude",
				Status: "menunggu", Started: start, Elapsed: 300, CPU: 0.5,
				LastActivity: 1700000000, LastSummary: "Selesai memperbaiki bug.",
			},
		},
	}
	out := n.renderTermSessions("VPS", views)
	if !strings.Contains(out, "🎯 dipilih") {
		t.Errorf("sesi terpilih harus ditandai: %s", out)
	}
	if strings.Contains(out, "Claude Code — Claude Code") || strings.Contains(out, "Claude Code — WA: Claude Code") {
		t.Errorf("label jenis tidak boleh berulang: %s", out)
	}
	if !strings.Contains(out, "⏳") || !strings.Contains(out, "Progres terakhir: Bash: npm test sedang berjalan") {
		t.Errorf("progres sesi berjalan harus tampil satu baris: %s", out)
	}
	if !strings.Contains(out, "✅ *Selesai*") || !strings.Contains(out, "Hasil terakhir: Selesai memperbaiki bug.") {
		t.Errorf("hasil sesi selesai harus tampil: %s", out)
	}
	if !strings.Contains(out, "~/proyek") {
		t.Errorf("path home harus dipendekkan: %s", out)
	}
}
