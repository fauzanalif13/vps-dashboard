package agent

import (
	"path/filepath"
	"testing"
)

func TestNoteLogAfterAndReload(t *testing.T) {
	dir := t.TempDir()
	n, err := openNoteLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := n.After(-1); len(got) != 0 {
		t.Fatalf("baseline should be empty: %+v", got)
	}
	e1 := n.Emit("container", "stopped", "Container x Berhenti", "Exited", map[string]string{"nama": "x"})
	e2 := n.Emit("backup", "start", "Backup mulai", "", nil)
	if e1.Seq != 1 || e2.Seq != 2 || n.Latest() != 2 {
		t.Fatalf("seq wrong: %+v %+v", e1, e2)
	}
	if got := n.After(1); len(got) != 1 || got[0].Seq != 2 {
		t.Fatalf("after(1) = %+v", got)
	}
	n2, err := openNoteLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n2.Latest() != 2 || len(n2.After(0)) != 2 {
		t.Fatalf("reloaded seq=%d events=%d", n2.Latest(), len(n2.After(0)))
	}
	_ = filepath.Join(dir, "notify-events.jsonl")
}
