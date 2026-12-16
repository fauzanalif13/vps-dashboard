package hostwatch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEncodeProjectPath(t *testing.T) {
	if got := encodeProjectPath("/home/user/vps-system/vps-dashboard"); got != "-home-vps-vps-system-vps-dashboard" {
		t.Fatalf("got %q", got)
	}
	if got := encodeProjectPath("/home/user/exampleapp.example_web"); got != "-home-vps-exampleapp-example-web" {
		t.Fatalf("got %q", got)
	}
}

func TestLastAssistantText(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "t.jsonl")
	lines := `{"type":"user","message":{"role":"user","content":"hi"}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"x"},{"type":"text","text":"Halo, ini ringkasan."}]}}
{"type":"assistant","isSidechain":true,"message":{"role":"assistant","content":[{"type":"text","text":"sub"}]}}
`
	if err := os.WriteFile(p, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := lastAssistantText(p); got != "Halo, ini ringkasan." {
		t.Fatalf("lastAssistantText = %q", got)
	}
}
