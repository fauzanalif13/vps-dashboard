package agent

import (
	"fmt"
	"math"
	"strings"
	"time"

	"vpsdash/internal/pdf"
)

var (
	cInk    = pdf.RGB(28, 30, 36)
	cMuted  = pdf.RGB(105, 110, 122)
	cLine   = pdf.RGB(218, 221, 228)
	cBand   = pdf.RGB(244, 245, 248)
	cAccent = pdf.RGB(24, 128, 96)
	cBlue   = pdf.RGB(46, 108, 200)
	cOrange = pdf.RGB(224, 122, 36)
	cViolet = pdf.RGB(123, 86, 204)
	cRed    = pdf.RGB(200, 56, 56)
	cAmber  = pdf.RGB(204, 146, 14)
	cWhite  = pdf.RGB(255, 255, 255)
)

const (
	pgMargin = 40.0
	pgTop    = 52.0
	pgBottom = 48.0
)

// layout is a tiny top-to-bottom flow on top of the pdf package. y is the
// distance from the top of the page to the next thing to draw.
type layout struct {
	d    *pdf.Doc
	p    *pdf.Page
	y    float64
	lang string
	head string
}

func newLayout(lang, title string) *layout {
	l := &layout{d: pdf.New(pdf.A4W, pdf.A4H, title), lang: lang, head: title}
	l.newPage()
	return l
}

func (l *layout) width() float64         { return l.d.W - 2*pgMargin }
func (l *layout) py(top float64) float64 { return l.d.H - top }

func (l *layout) newPage() {
	l.p = l.d.Add()
	l.y = pgTop
}

// need starts a new page unless h points remain.
func (l *layout) need(h float64) {
	if l.y+h > l.d.H-pgBottom {
		l.newPage()
	}
}

func (l *layout) text(x, size float64, bold bool, c pdf.Color, s string) {
	l.p.Text(x, l.py(l.y+size), size, bold, c, s)
}

func (l *layout) h1(s string) {
	l.need(40)
	l.y += 8
	l.p.Rect(pgMargin, l.py(l.y+22), l.width(), 24, cBand)
	l.p.Rect(pgMargin, l.py(l.y+22), 4, 24, cAccent)
	l.p.Text(pgMargin+12, l.py(l.y+16), 12.5, true, cInk, s)
	l.y += 34
}

func (l *layout) h2(s string) {
	l.need(30)
	l.y += 6
	l.text(pgMargin, 10.5, true, cInk, s)
	l.y += 18
}

func (l *layout) para(s string, size float64, c pdf.Color) {
	for _, line := range pdf.Wrap(s, size, false, l.width()) {
		l.need(size + 4)
		l.text(pgMargin, size, false, c, line)
		l.y += size + 3.5
	}
	l.y += 3
}

func (l *layout) gap(n float64) { l.y += n }

// col describes a table column.
type col struct {
	title string
	w     float64 // share of the table width
	right bool
}

// table draws a header row and rows, repeating the header on a new page.
func (l *layout) table(cols []col, rows [][]string) {
	var sum float64
	for _, c := range cols {
		sum += c.w
	}
	width := l.width()
	ws := make([]float64, len(cols))
	for i, c := range cols {
		ws[i] = c.w / sum * width
	}
	const size, rowH = 8.2, 15.0
	header := func() {
		l.need(rowH * 2)
		l.p.Rect(pgMargin, l.py(l.y+rowH-2), width, rowH, cBand)
		x := pgMargin
		for i, c := range cols {
			t := pdf.Fit(c.title, size, true, ws[i]-8)
			tx := x + 4
			if c.right {
				tx = x + ws[i] - 4 - pdf.TextWidth(t, size, true)
			}
			l.p.Text(tx, l.py(l.y+size+1.5), size, true, cMuted, t)
			x += ws[i]
		}
		l.y += rowH
	}
	header()
	for ri, r := range rows {
		if l.y+rowH > l.d.H-pgBottom {
			l.newPage()
			header()
		}
		x := pgMargin
		for i := range cols {
			cell := ""
			if i < len(r) {
				cell = r[i]
			}
			t := pdf.Fit(cell, size, false, ws[i]-8)
			tx := x + 4
			if cols[i].right {
				tx = x + ws[i] - 4 - pdf.TextWidth(t, size, false)
			}
			l.p.Text(tx, l.py(l.y+size+1.5), size, false, cInk, t)
			x += ws[i]
		}
		l.p.Line(pgMargin, l.py(l.y+rowH-2), pgMargin+width, l.py(l.y+rowH-2), 0.4, cLine)
		_ = ri
		l.y += rowH
	}
	l.y += 6
}

// kv draws label/value pairs in two columns.
func (l *layout) kv(rows [][2]string) {
	l.need(float64(len(rows))*14.5 + 8)
	for _, r := range rows {
		l.need(15)
		l.text(pgMargin, 8.6, true, cMuted, r[0])
		v := pdf.Fit(r[1], 9, false, l.width()-130)
		l.p.Text(pgMargin+130, l.py(l.y+9), 9, false, cInk, v)
		l.y += 14.5
	}
	l.y += 4
}

// bar draws a labelled horizontal bar at the current line.
func (l *layout) bar(label string, frac float64, value string, c pdf.Color) {
	l.need(16)
	const lw, vw = 150.0, 110.0
	bw := l.width() - lw - vw - 10
	l.p.Text(pgMargin, l.py(l.y+9), 8.4, false, cInk, pdf.Fit(label, 8.4, false, lw-6))
	l.p.Rect(pgMargin+lw, l.py(l.y+9), bw, 8, cBand)
	frac = math.Max(0, math.Min(1, frac))
	if frac > 0 {
		l.p.Rect(pgMargin+lw, l.py(l.y+9), math.Max(1.5, bw*frac), 8, c)
	}
	v := pdf.Fit(value, 8.2, false, vw)
	l.p.Text(pgMargin+lw+bw+8, l.py(l.y+9), 8.2, false, cMuted, v)
	l.y += 15
}

func (l *layout) callout(level, title, body string) {
	c := cBlue
	tag := L(l.lang, "lvl_info")
	switch level {
	case "crit":
		c, tag = cRed, L(l.lang, "lvl_crit")
	case "warn":
		c, tag = cAmber, L(l.lang, "lvl_warn")
	case "ok":
		c, tag = cAccent, L(l.lang, "lvl_ok")
	}
	const size = 8.8
	lines := pdf.Wrap(body, size, false, l.width()-24)
	h := 24 + float64(len(lines))*(size+3.2) + 4
	l.need(h + 6)
	l.p.Rect(pgMargin, l.py(l.y+h), l.width(), h, cBand)
	l.p.Rect(pgMargin, l.py(l.y+h), 3.5, h, c)
	l.p.Text(pgMargin+12, l.py(l.y+13), 7.4, true, c, tag)
	l.p.Text(pgMargin+12+pdf.TextWidth(tag, 7.4, true)+8, l.py(l.y+13), 9.6, true, cInk, pdf.Fit(title, 9.6, true, l.width()-30-pdf.TextWidth(tag, 7.4, true)))
	yy := l.y + 24
	for _, ln := range lines {
		l.p.Text(pgMargin+12, l.py(yy+size), size, false, cInk, ln)
		yy += size + 3.2
	}
	l.y += h + 7
}

type lineSeries struct {
	label string
	color pdf.Color
	val   func(Point) float64
}

// lineChart draws series over time with a y axis and a few time labels.
func (l *layout) lineChart(title string, pts []Point, series []lineSeries, fixedMax float64, fmtY func(float64) string, r *Report) {
	const h = 118.0
	l.need(h + 40)
	l.text(pgMargin, 9, true, cInk, title)
	// legend on the right of the title line
	lx := pgMargin + l.width()
	for i := len(series) - 1; i >= 0; i-- {
		w := pdf.TextWidth(series[i].label, 8, false)
		lx -= w
		l.p.Text(lx, l.py(l.y+9), 8, false, cMuted, series[i].label)
		lx -= 10
		l.p.Rect(lx, l.py(l.y+9), 7, 7, series[i].color)
		lx -= 12
	}
	l.y += 16
	const axisW = 46.0
	x0, w := pgMargin+axisW, l.width()-axisW-4
	top, bottom := l.y, l.y+h
	max := fixedMax
	if max <= 0 {
		for _, p := range pts {
			for _, s := range series {
				max = math.Max(max, s.val(p))
			}
		}
		max = niceCeil(max * 1.1)
	}
	if max <= 0 {
		max = 1
	}
	for i := 0; i <= 4; i++ {
		v := max / 4 * float64(i)
		yy := l.py(bottom - h*float64(i)/4)
		l.p.Line(x0, yy, x0+w, yy, 0.35, cLine)
		t := fmtY(v)
		l.p.Text(x0-4-pdf.TextWidth(t, 7, false), yy-2.5, 7, false, cMuted, t)
	}
	if len(pts) >= 2 {
		span := float64(pts[len(pts)-1].T - pts[0].T)
		if span <= 0 {
			span = 1
		}
		for si, s := range series {
			var line [][2]float64
			for _, p := range pts {
				x := x0 + float64(p.T-pts[0].T)/span*w
				v := math.Max(0, math.Min(max, s.val(p)))
				line = append(line, [2]float64{x, l.py(bottom - v/max*h)})
			}
			if si == 0 && len(series) <= 2 {
				l.p.Area(line, l.py(bottom), pdf.RGB(int(s.color.R*255*0.15+217), int(s.color.G*255*0.15+217), int(s.color.B*255*0.15+217)))
			}
		}
		for _, s := range series {
			var line [][2]float64
			for _, p := range pts {
				x := x0 + float64(p.T-pts[0].T)/span*w
				v := math.Max(0, math.Min(max, s.val(p)))
				line = append(line, [2]float64{x, l.py(bottom - v/max*h)})
			}
			l.p.Polyline(line, 1.2, s.color)
		}
		// time labels
		for i := 0; i <= 4; i++ {
			ts := pts[0].T + int64(span*float64(i)/4)
			lab := chartTimeLabel(r, ts)
			tx := x0 + w*float64(i)/4
			tw := pdf.TextWidth(lab, 7, false)
			switch i {
			case 0:
			case 4:
				tx -= tw
			default:
				tx -= tw / 2
			}
			l.p.Text(tx, l.py(bottom+10), 7, false, cMuted, lab)
		}
	}
	l.y = top + h + 22
}

func chartTimeLabel(r *Report, ts int64) string {
	if r.Until-r.Since > 2*86400 {
		return fmtDay(r.Lang, ts, r.Loc)
	}
	t := time.Unix(ts, 0).In(locOrLocal(r.Loc))
	return fmt.Sprintf("%02d:%02d", t.Hour(), t.Minute())
}

func niceCeil(v float64) float64 {
	if v <= 0 {
		return 1
	}
	exp := math.Pow(10, math.Floor(math.Log10(v)))
	n := v / exp
	switch {
	case n <= 1:
		return exp
	case n <= 2:
		return 2 * exp
	case n <= 5:
		return 5 * exp
	}
	return 10 * exp
}

func (l *layout) finish() []byte {
	n := l.d.Pages()
	for i := 0; i < n; i++ {
		p := l.d.Page(i)
		y := 26.0
		p.Line(pgMargin, y+10, l.d.W-pgMargin, y+10, 0.4, cLine)
		p.Text(pgMargin, y-2, 7.6, false, cMuted, "VPS Dashboard · "+l.head)
		t := L(l.lang, "page", i+1, n)
		p.Text(l.d.W-pgMargin-pdf.TextWidth(t, 7.6, false), y-2, 7.6, false, cMuted, t)
	}
	return l.d.Bytes()
}

// renderPDF lays out the report.
func renderPDF(r *Report) []byte {
	lang := r.Lang
	l := newLayout(lang, L(lang, "title"))
	rl := L(lang, "r"+r.Range)

	// Cover block
	l.p.Rect(0, l.py(118), l.d.W, 118, pdf.RGB(20, 24, 30))
	l.p.Text(pgMargin, l.py(52), 20, true, pdf.RGB(240, 242, 246), L(lang, "title"))
	l.p.Text(pgMargin, l.py(72), 10, false, pdf.RGB(180, 190, 200), L(lang, "subtitle")+" · "+rl)
	srv := r.Server
	if srv == "" {
		srv = r.Host.Name
	}
	l.p.Text(pgMargin, l.py(98), 9, false, pdf.RGB(207, 255, 74), srv+"  ·  "+fmtTime(lang, r.Since, r.Loc)+"  –  "+fmtTime(lang, r.Until, r.Loc)+" ("+r.Host.Zone+")")
	l.y = 134
	l.kv([][2]string{
		{L(lang, "server"), srv},
		{L(lang, "range"), rl},
		{L(lang, "period"), fmtTime(lang, r.Since, r.Loc) + " – " + fmtTime(lang, r.Until, r.Loc) + " (" + r.Host.Zone + ")"},
		{L(lang, "coverage"), L(lang, "coverageV", fmtPct(r.Coverage.Percent), r.Coverage.Points)},
		{L(lang, "generated"), fmtTime(lang, r.Generated, r.Loc)},
	})

	l.h1(L(lang, "s_summary"))
	for _, in := range r.Insights {
		l.callout(in.Level, in.Title, in.Text)
	}

	// Host profile
	l.h1(L(lang, "s_host"))
	l.kv([][2]string{
		{L(lang, "h_name"), r.Host.Name},
		{L(lang, "h_os"), r.Host.OS},
		{L(lang, "h_kernel"), r.Host.Kernel},
		{L(lang, "h_cpu"), strings.TrimSpace(L(lang, "cores", r.Host.CPUs) + " " + r.Host.CPUName)},
		{L(lang, "h_mem"), fmtBytes(float64(r.Host.MemTot))},
		{L(lang, "h_swap"), fmtBytes(float64(r.Host.SwapTot))},
		{L(lang, "h_uptime"), fmtDuration(lang, r.Host.Uptime)},
		{L(lang, "h_zone"), r.Host.Zone},
	})

	// Resources
	l.h1(L(lang, "s_resource"))
	if len(r.Series) < 2 {
		l.para(L(lang, "nodata"), 9, cMuted)
	} else {
		pctFmt := func(v float64) string { return fmt.Sprintf("%.0f%%", v) }
		l.lineChart(L(lang, "ch_cpu"), r.Series, []lineSeries{
			{L(lang, "lg_mem"), cViolet, func(p Point) float64 { return p.Mem }},
			{L(lang, "lg_cpu"), cAccent, func(p Point) float64 { return p.CPU }},
			{L(lang, "lg_load"), cBlue, func(p Point) float64 { return p.Load }},
		}, 100, pctFmt, r)
		l.lineChart(L(lang, "ch_net"), r.Series, []lineSeries{
			{L(lang, "lg_in"), cAccent, func(p Point) float64 { return p.Rx }},
			{L(lang, "lg_out"), cOrange, func(p Point) float64 { return p.Tx }},
		}, 0, fmtRate, r)
		l.lineChart(L(lang, "ch_io"), r.Series, []lineSeries{
			{L(lang, "lg_read"), cBlue, func(p Point) float64 { return p.DiskR }},
			{L(lang, "lg_write"), cOrange, func(p Point) float64 { return p.DiskW }},
		}, 0, fmtRate, r)
	}
	type mrow struct {
		key string
		f   func(float64) string
	}
	pf := func(v float64) string { return fmtPct(v) }
	rows := [][]string{}
	for _, m := range []mrow{{"cpu", pf}, {"mem", pf}, {"load", func(v float64) string { return fmt.Sprintf("%.2f", v) }}, {"iowait", pf}, {"steal", pf},
		{"rx", fmtRate}, {"tx", fmtRate}, {"diskR", fmtRate}, {"diskW", fmtRate}} {
		st, ok := r.Stats[m.key]
		if !ok {
			continue
		}
		rows = append(rows, []string{L(lang, "m_"+m.key), m.f(st.Avg), m.f(st.P95), m.f(st.Max), fmtTime(lang, st.MaxAt, r.Loc)})
	}
	if len(rows) > 0 {
		l.table([]col{{L(lang, "c_metric"), 3, false}, {L(lang, "c_avg"), 2, true}, {L(lang, "c_p95"), 2, true}, {L(lang, "c_peak"), 2, true}, {L(lang, "c_peakat"), 3.2, true}}, rows)
		l.para(L(lang, "totals", fmtBytes(float64(r.NetIn)), fmtBytes(float64(r.NetOut)), fmtBytes(float64(r.DiskRead)), fmtBytes(float64(r.DiskWrite))), 8.6, cMuted)
		if r.Host.SwapTot > 0 {
			l.para(L(lang, "swapline", fmtBytes(float64(r.SwapAvg)), fmtBytes(float64(r.SwapMax)), fmtBytes(float64(r.Host.SwapTot))), 8.6, cMuted)
		}
	}

	// Memory
	l.h1(L(lang, "s_memory"))
	if st, ok := r.Stats["mem"]; ok {
		l.para(L(lang, "mem_intro", fmtPct(st.Avg), fmtBytes(float64(r.Host.MemTot))), 9, cInk)
	}
	var mrows [][]string
	var maxMem float64
	for _, c := range r.Ctrs {
		maxMem = math.Max(maxMem, float64(c.MemAvg))
	}
	count := 0
	for _, c := range r.Ctrs {
		if c.MemAvg == 0 {
			continue
		}
		lim := "–"
		if c.MemLimit > 0 {
			lim = fmtBytes(float64(c.MemLimit))
		}
		mrows = append(mrows, []string{c.Name, fmtBytes(float64(c.MemAvg)), fmtBytes(float64(c.MemMax)), fmtPct(c.MemShare), lim, fmtPct(c.Presence)})
		count++
		if count >= 25 {
			break
		}
	}
	if len(mrows) == 0 {
		l.para(L(lang, "noctr"), 9, cMuted)
	} else {
		for i, c := range r.Ctrs {
			if i >= 8 || c.MemAvg == 0 {
				break
			}
			l.bar(c.Name, float64(c.MemAvg)/math.Max(1, maxMem), fmtBytes(float64(c.MemAvg))+" · "+fmtPct(c.MemShare), cViolet)
		}
		l.gap(6)
		l.table([]col{{L(lang, "t_ctr"), 3.2, false}, {L(lang, "t_memavg"), 1.8, true}, {L(lang, "t_mempeak"), 1.8, true}, {L(lang, "t_share"), 1.2, true}, {L(lang, "t_limit"), 1.5, true}, {L(lang, "t_seen"), 1.2, true}}, mrows)
		if r.OutsideMem > 0 {
			l.para(L(lang, "outside", fmtBytes(float64(r.OutsideMem))), 8.6, cMuted)
		}
	}

	// CPU
	l.h1(L(lang, "s_cpu"))
	if st, ok := r.Stats["cpu"]; ok {
		l.para(L(lang, "cpu_intro", fmtPct(st.Avg), r.Host.CPUs), 9, cInk)
	}
	byCPU := append([]CtrAgg(nil), r.Ctrs...)
	sortCtrByCPU(byCPU)
	var crows [][]string
	var maxCPU float64
	for _, c := range byCPU {
		maxCPU = math.Max(maxCPU, c.CPUAvg)
	}
	for i, c := range byCPU {
		if c.CPUAvg == 0 && c.CPUMax == 0 || i >= 25 {
			continue
		}
		crows = append(crows, []string{c.Name, fmtPct(c.CPUAvg), fmtPct(c.CPUMax), fmtPct(c.Presence)})
	}
	if len(crows) == 0 {
		l.para(L(lang, "noctr"), 9, cMuted)
	} else {
		for i, c := range byCPU {
			if i >= 8 || c.CPUAvg == 0 {
				break
			}
			l.bar(c.Name, c.CPUAvg/math.Max(1, maxCPU), fmtPct(c.CPUAvg), cAccent)
		}
		l.gap(6)
		l.table([]col{{L(lang, "t_ctr"), 3.5, false}, {L(lang, "t_cpuavg"), 1.8, true}, {L(lang, "t_cpupeak"), 1.8, true}, {L(lang, "t_seen"), 1.2, true}}, crows)
	}

	// Storage
	l.h1(L(lang, "s_storage"))
	l.h2(L(lang, "disk_t"))
	var drows [][]string
	for _, d := range r.Disks {
		growth, perDay, full := "–", "–", "–"
		if d.PerDay != 0 || d.Delta != 0 {
			growth, perDay = fmtSigned(float64(d.Delta)), fmtSigned(d.PerDay)
		}
		if d.DaysToFull > 0 {
			full = fmtDays(lang, d.DaysToFull)
		}
		drows = append(drows, []string{d.Mount, fmtBytes(float64(d.Used)) + " (" + fmtPct(d.UsedPct) + ")", fmtBytes(float64(d.Free)), fmtBytes(float64(d.Total)), growth, perDay, full})
	}
	for _, d := range r.Disks {
		c := cAccent
		if d.UsedPct >= 90 {
			c = cRed
		} else if d.UsedPct >= 80 {
			c = cAmber
		}
		l.bar(d.Mount, d.UsedPct/100, fmtPct(d.UsedPct)+" · "+fmtBytes(float64(d.Used)), c)
	}
	l.gap(6)
	if len(drows) > 0 {
		l.table([]col{{L(lang, "t_mount"), 1.6, false}, {L(lang, "t_used"), 2.4, true}, {L(lang, "t_free"), 1.4, true}, {L(lang, "t_total"), 1.4, true}, {L(lang, "t_growth"), 1.4, true}, {L(lang, "t_perday"), 1.4, true}, {L(lang, "t_full"), 1.4, true}}, drows)
	}
	if s := r.Storage; s == nil {
		l.para(L(lang, "nostorage"), 9, cMuted)
	} else {
		if s.DockerErr == "" {
			l.h2(L(lang, "docker_t"))
			l.table([]col{{L(lang, "t_kind"), 3, false}, {L(lang, "t_count"), 1, true}, {L(lang, "t_size"), 1.6, true}, {L(lang, "t_reclaim"), 1.8, true}}, [][]string{
				{L(lang, "k_images"), fmt.Sprint(s.Images.Count), fmtBytes(float64(s.Images.Size)), fmtBytes(float64(s.Images.Reclaimable))},
				{L(lang, "k_ctrs"), fmt.Sprint(s.Ctrs.Count), fmtBytes(float64(s.Ctrs.Size)), fmtBytes(float64(s.Ctrs.Reclaimable))},
				{L(lang, "k_vols"), fmt.Sprint(s.Volumes.Count), fmtBytes(float64(s.Volumes.Size)), fmtBytes(float64(s.Volumes.Reclaimable))},
				{L(lang, "k_build"), fmt.Sprint(s.Build.Count), fmtBytes(float64(s.Build.Size)), fmtBytes(float64(s.Build.Reclaimable))},
			})
			if len(s.TopVols) > 0 {
				l.h2(L(lang, "top_vols"))
				var vr [][]string
				for _, v := range s.TopVols {
					by := strings.Join(v.Users, ", ")
					if v.Unused {
						by = L(lang, "unused")
					}
					vr = append(vr, []string{v.Name, fmtBytes(float64(v.Size)), by})
				}
				l.table([]col{{L(lang, "t_name"), 3.6, false}, {L(lang, "t_size"), 1.4, true}, {L(lang, "t_usedby"), 3, false}}, vr)
			}
			if len(s.TopImages) > 0 {
				l.h2(L(lang, "top_images"))
				var ir [][]string
				for _, v := range s.TopImages {
					by := ""
					if v.Unused {
						by = L(lang, "unused")
					}
					ir = append(ir, []string{v.Name, fmtBytes(float64(v.Size)), by})
				}
				l.table([]col{{L(lang, "t_name"), 4, false}, {L(lang, "t_size"), 1.4, true}, {L(lang, "t_state"), 2, false}}, ir)
			}
			l.para(L(lang, "stnote"), 7.8, cMuted)
		}
		if len(s.Dirs) > 0 {
			l.h2(L(lang, "top_dirs"))
			var dr [][]string
			for _, d := range s.Dirs {
				dr = append(dr, []string{d.Path, fmtBytes(float64(d.Size))})
			}
			l.table([]col{{L(lang, "t_path"), 6, false}, {L(lang, "t_size"), 1.6, true}}, dr)
		}
		if len(s.Largest) > 0 {
			l.h2(L(lang, "top_files"))
			var fr [][]string
			for i, f := range s.Largest {
				if i >= 10 {
					break
				}
				fr = append(fr, []string{f.Path, fmtBytes(float64(f.Size))})
			}
			l.table([]col{{L(lang, "t_path"), 6, false}, {L(lang, "t_size"), 1.6, true}}, fr)
		}
		if s.Truncated {
			l.para(L(lang, "truncated"), 7.8, cMuted)
		}
	}

	// Events
	l.h1(L(lang, "s_events"))
	if len(r.Events) == 0 {
		l.para(L(lang, "ev_none"), 9, cMuted)
	} else {
		l.para(L(lang, "ev_intro"), 9, cInk)
		var er [][]string
		for i, e := range r.Events {
			if i >= 40 {
				break
			}
			er = append(er, []string{fmtTime(lang, e.T, r.Loc), e.Name, L(lang, "ev_"+e.Kind), e.Detail})
		}
		l.table([]col{{L(lang, "t_time"), 2.4, false}, {L(lang, "t_ctr"), 2.6, false}, {L(lang, "t_event"), 2, false}, {L(lang, "t_detail"), 3.2, false}}, er)
		if len(r.Events) > 40 {
			l.para(L(lang, "ev_more", len(r.Events)-40), 8.4, cMuted)
		}
	}
	var down [][]string
	for _, c := range r.Ctrs {
		if !c.Running {
			down = append(down, []string{c.Name, c.State})
		}
	}
	if len(down) > 0 {
		l.h2(L(lang, "stopped"))
		l.table([]col{{L(lang, "t_ctr"), 3, false}, {L(lang, "t_state"), 4, false}}, down)
	}

	// Processes
	l.h1(L(lang, "s_procs"))
	if len(r.Procs) == 0 {
		l.para(L(lang, "p_none"), 9, cMuted)
	} else {
		l.para(L(lang, "p_intro"), 9, cInk)
		var pr [][]string
		for _, p := range r.Procs {
			pr = append(pr, []string{fmt.Sprint(p.PID), p.Name, p.User, fmtBytes(float64(p.RSS)), p.Container})
		}
		l.table([]col{{L(lang, "t_pid"), 1, false}, {L(lang, "t_proc"), 2.6, false}, {L(lang, "t_user"), 2, false}, {L(lang, "t_rss"), 1.8, true}, {L(lang, "t_ctr"), 3, false}}, pr)
	}

	// Notes
	l.h1(L(lang, "s_notes"))
	for _, k := range []string{"n_1", "n_2", "n_3", "n_4", "n_5"} {
		l.para("• "+L(lang, k), 8.6, cMuted)
	}
	return l.finish()
}
