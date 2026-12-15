// Package pdf is a small PDF 1.4 writer: pages of text, lines, rectangles and
// polylines using the two standard fonts every viewer has (Helvetica and
// Helvetica-Bold), so nothing has to be embedded and there is no dependency.
// Text is encoded as WinAnsi (Windows-1252); other characters become "?".
package pdf

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
	"time"
)

// A4 in points.
const (
	A4W = 595.28
	A4H = 841.89
)

// Color is RGB in 0..1.
type Color struct{ R, G, B float64 }

// RGB builds a Color from 0..255 values.
func RGB(r, g, b int) Color { return Color{float64(r) / 255, float64(g) / 255, float64(b) / 255} }

// Helvetica advance widths (1/1000 em) for ASCII 32..126.
var helv = [95]int{
	278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
	1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
	333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
	556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584,
}

var helvB = [95]int{
	278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611,
	975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556,
	333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611,
	611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584,
}

// winAnsi maps the runes we expect beyond ASCII to their cp1252 byte.
var winAnsi = map[rune]byte{
	'…': 0x85, '‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94, '•': 0x95, '–': 0x96, '—': 0x97,
	'€': 0x80, '™': 0x99,
}

func encodeRune(r rune) byte {
	switch {
	case r >= 32 && r <= 126:
		return byte(r)
	case r >= 0xA0 && r <= 0xFF:
		return byte(r)
	case r == '\t':
		return ' '
	}
	if b, ok := winAnsi[r]; ok {
		return b
	}
	return '?'
}

func charWidth(b byte, bold bool) int {
	if b >= 32 && b <= 126 {
		if bold {
			return helvB[b-32]
		}
		return helv[b-32]
	}
	switch b {
	case 0x85, 0x97:
		return 1000
	case 0x96:
		return 556
	case 0x95:
		return 350
	case 0xB7:
		return 278
	case 0x91, 0x92:
		return 222
	case 0x93, 0x94:
		return 333
	}
	return 556
}

// TextWidth is the width of s in points at the given size.
func TextWidth(s string, size float64, bold bool) float64 {
	w := 0
	for _, r := range s {
		w += charWidth(encodeRune(r), bold)
	}
	return float64(w) * size / 1000
}

// Fit shortens s with an ellipsis so it is at most maxW points wide.
func Fit(s string, size float64, bold bool, maxW float64) string {
	if TextWidth(s, size, bold) <= maxW {
		return s
	}
	rs := []rune(s)
	for len(rs) > 0 {
		rs = rs[:len(rs)-1]
		c := string(rs) + "…"
		if TextWidth(c, size, bold) <= maxW {
			return c
		}
	}
	return ""
}

// Wrap breaks s into lines no wider than maxW points.
func Wrap(s string, size float64, bold bool, maxW float64) []string {
	var out []string
	for _, para := range strings.Split(s, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		line := ""
		for _, w := range words {
			// A single word wider than the line is cut.
			for TextWidth(w, size, bold) > maxW {
				cut := []rune(w)
				n := len(cut)
				for n > 1 && TextWidth(string(cut[:n]), size, bold) > maxW {
					n--
				}
				if line != "" {
					out = append(out, line)
					line = ""
				}
				out = append(out, string(cut[:n]))
				w = string(cut[n:])
			}
			try := w
			if line != "" {
				try = line + " " + w
			}
			if line != "" && TextWidth(try, size, bold) > maxW {
				out = append(out, line)
				line = w
			} else {
				line = try
			}
		}
		out = append(out, line)
	}
	return out
}

// Page is one page's content stream.
type Page struct {
	buf bytes.Buffer
}

// Doc is a document under construction.
type Doc struct {
	W, H  float64
	Title string
	pages []*Page
}

// New starts a document with the given page size.
func New(w, h float64, title string) *Doc { return &Doc{W: w, H: h, Title: title} }

// Add appends a page and returns it.
func (d *Doc) Add() *Page {
	p := &Page{}
	d.pages = append(d.pages, p)
	return p
}

// Pages is the page count so far.
func (d *Doc) Pages() int { return len(d.pages) }

// Page returns page i (0-based).
func (d *Doc) Page(i int) *Page { return d.pages[i] }

func (p *Page) color(c Color, stroke bool) {
	op := "rg"
	if stroke {
		op = "RG"
	}
	fmt.Fprintf(&p.buf, "%.3f %.3f %.3f %s\n", c.R, c.G, c.B, op)
}

// Y values are measured from the top of the page by the callers; this package
// uses PDF's bottom-left origin, so callers pass d.H - top.

// Text draws s with its baseline at (x, y).
func (p *Page) Text(x, y, size float64, bold bool, c Color, s string) {
	if s == "" {
		return
	}
	font := "F1"
	if bold {
		font = "F2"
	}
	var e bytes.Buffer
	for _, r := range s {
		b := encodeRune(r)
		switch b {
		case '(', ')', '\\':
			e.WriteByte('\\')
			e.WriteByte(b)
		default:
			if b < 32 {
				e.WriteByte(' ')
			} else {
				e.WriteByte(b)
			}
		}
	}
	p.color(c, false)
	fmt.Fprintf(&p.buf, "BT /%s %.2f Tf %.2f %.2f Td (", font, size, x, y)
	p.buf.Write(e.Bytes())
	p.buf.WriteString(") Tj ET\n")
}

// Rect fills a rectangle whose lower-left corner is (x, y).
func (p *Page) Rect(x, y, w, h float64, fill Color) {
	p.color(fill, false)
	fmt.Fprintf(&p.buf, "%.2f %.2f %.2f %.2f re f\n", x, y, w, h)
}

// Line strokes a straight line.
func (p *Page) Line(x1, y1, x2, y2, width float64, c Color) {
	p.color(c, true)
	fmt.Fprintf(&p.buf, "%.2f w %.2f %.2f m %.2f %.2f l S\n", width, x1, y1, x2, y2)
}

// Polyline strokes a connected path through pts ([x, y] pairs).
func (p *Page) Polyline(pts [][2]float64, width float64, c Color) {
	if len(pts) < 2 {
		return
	}
	p.color(c, true)
	fmt.Fprintf(&p.buf, "%.2f w 1 J 1 j ", width)
	for i, pt := range pts {
		op := "l"
		if i == 0 {
			op = "m"
		}
		fmt.Fprintf(&p.buf, "%.2f %.2f %s ", pt[0], pt[1], op)
	}
	p.buf.WriteString("S\n")
}

// Area fills the region between the polyline and the baseline y0.
func (p *Page) Area(pts [][2]float64, y0 float64, c Color) {
	if len(pts) < 2 {
		return
	}
	p.color(c, false)
	fmt.Fprintf(&p.buf, "%.2f %.2f m ", pts[0][0], y0)
	for _, pt := range pts {
		fmt.Fprintf(&p.buf, "%.2f %.2f l ", pt[0], pt[1])
	}
	fmt.Fprintf(&p.buf, "%.2f %.2f l f\n", pts[len(pts)-1][0], y0)
}

// Bytes renders the finished document.
func (d *Doc) Bytes() []byte {
	var out bytes.Buffer
	var offs []int
	obj := func(body string) {
		offs = append(offs, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offs), body)
	}
	out.WriteString("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")
	// 1 catalog, 2 pages, 3 F1, 4 F2, 5 info, then (page, content) pairs.
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	var kids []string
	for i := range d.pages {
		kids = append(kids, fmt.Sprintf("%d 0 R", 6+i*2))
	}
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(d.pages)))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	obj(fmt.Sprintf("<< /Title (%s) /Producer (VPS Dashboard) /CreationDate (D:%s) >>", escapeMeta(d.Title), time.Now().UTC().Format("20060102150405")+"Z"))
	for i, p := range d.pages {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>", d.W, d.H, 7+i*2))
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		_, _ = zw.Write(p.buf.Bytes())
		_ = zw.Close()
		offs = append(offs, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n<< /Length %d /Filter /FlateDecode >>\nstream\n", len(offs), z.Len())
		out.Write(z.Bytes())
		out.WriteString("\nendstream\nendobj\n")
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 5 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	return out.Bytes()
}

func escapeMeta(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '(' || r == ')' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r >= 32 && r <= 126:
			b.WriteRune(r)
		default:
			b.WriteByte('?')
		}
	}
	return b.String()
}
