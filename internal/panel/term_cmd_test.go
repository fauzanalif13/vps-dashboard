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
		{raw: `!b`, action: "new", kind: "shell"},
		{raw: `!c`, action: "new", kind: "claude"},
		{raw: `!c -2`, action: "select", index: 2},
		{raw: `!b-3`, action: "select", index: 3},
		{raw: `!all`, action: "status"},
		{raw: `!ALL`, action: "status"},
		// Kompatibilitas sintaks lama.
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
