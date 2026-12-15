package pdf

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestWidthsComplete(t *testing.T) {
	if len(helv) != 95 || len(helvB) != 95 {
		t.Fatal("width tables must cover ASCII 32..126")
	}
	// Known anchors: Helvetica 'A' = 667, 'i' = 222; Bold 'A' = 722.
	if charWidth('A', false) != 667 || charWidth('i', false) != 222 || charWidth('A', true) != 722 || charWidth(' ', false) != 278 {
		t.Fatal("width table is misaligned")
	}
}

func TestWrapAndFit(t *testing.T) {
	lines := Wrap("alpha beta gamma delta epsilon zeta", 10, false, 60)
	if len(lines) < 3 {
		t.Fatalf("expected wrapping, got %q", lines)
	}
	for _, l := range lines {
		if TextWidth(l, 10, false) > 60.01 {
			t.Fatalf("line too wide: %q", l)
		}
	}
	if got := Fit("a very long label indeed", 10, false, 50); TextWidth(got, 10, false) > 50 || !strings.HasSuffix(got, "…") {
		t.Fatalf("fit: %q", got)
	}
	for _, l := range Wrap(strings.Repeat("x", 200), 10, false, 80) {
		if TextWidth(l, 10, false) > 80.01 {
			t.Fatal("unbroken word not cut")
		}
	}
}

func TestDocument(t *testing.T) {
	d := New(A4W, A4H, "Test (doc)")
	p := d.Add()
	p.Text(50, 800, 12, true, RGB(0, 0, 0), "Halo (dunia) \\ café · 100% – ok")
	p.Rect(50, 700, 100, 20, RGB(200, 200, 200))
	p.Polyline([][2]float64{{50, 600}, {100, 650}, {150, 620}}, 1.5, RGB(255, 0, 0))
	p.Area([][2]float64{{50, 600}, {100, 650}, {150, 620}}, 580, RGB(250, 220, 220))
	d.Add().Line(0, 0, 10, 10, 1, RGB(0, 0, 0))
	b := d.Bytes()
	if !bytes.HasPrefix(b, []byte("%PDF-1.4")) || !bytes.HasSuffix(b, []byte("%%EOF\n")) {
		t.Fatal("bad framing")
	}
	if !bytes.Contains(b, []byte("/Count 2")) || !bytes.Contains(b, []byte("startxref")) {
		t.Fatal("missing structure")
	}
	// Every xref offset must point at "N 0 obj".
	i := bytes.LastIndex(b, []byte("xref\n0 "))
	var n int
	if _, err := fmt.Sscanf(string(b[i:]), "xref\n0 %d", &n); err != nil || n != 5+2*2+1 {
		t.Fatalf("object count %d err %v", n, err)
	}
}
