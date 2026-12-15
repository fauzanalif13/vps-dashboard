package agent

import (
	"fmt"
	"sort"
	"strings"
)

func (r *Report) buildInsights() []Insight {
	lang := r.Lang
	var out []Insight
	add := func(level, titleKey, text string) {
		out = append(out, Insight{Level: level, Title: L(lang, titleKey), Text: text})
	}
	if r.Coverage.Points == 0 {
		return []Insight{{Level: "info", Title: L(lang, "i_nodata_t"), Text: L(lang, "nodata")}}
	}
	if r.Coverage.Percent < 90 {
		add("info", "i_cov_t", L(lang, "i_cov", fmtPct(r.Coverage.Percent)))
	}
	cpu, mem := r.Stats["cpu"], r.Stats["mem"]
	bad := 0

	// Memory
	lvl, tk := "ok", "i_mem_ok_t"
	if mem.Max >= 90 || mem.Avg >= 85 {
		lvl, tk = "crit", "i_mem_crit_t"
	} else if mem.Max >= 75 || mem.Avg >= 70 {
		lvl, tk = "warn", "i_mem_warn_t"
	}
	text := L(lang, "i_mem", fmtPct(mem.Avg), fmtPct(mem.P95), fmtPct(mem.Max), fmtTime(lang, mem.MaxAt, r.Loc), fmtPct(r.MemHigh))
	var tops []string
	byMem := append([]CtrAgg(nil), r.Ctrs...)
	sort.Slice(byMem, func(i, j int) bool { return byMem[i].MemAvg > byMem[j].MemAvg })
	for _, c := range byMem {
		if c.MemAvg == 0 || len(tops) >= 3 {
			break
		}
		tops = append(tops, fmt.Sprintf("%s (%s, %s RAM)", c.Name, fmtBytes(float64(c.MemAvg)), fmtPct(c.MemShare)))
	}
	if len(tops) > 0 {
		text += " " + L(lang, "i_mem_top", strings.Join(tops, ", "))
	}
	if r.Host.MemTot > 0 && float64(r.OutsideMem)/float64(r.Host.MemTot) > 0.2 {
		text += " " + L(lang, "i_mem_out", fmtBytes(float64(r.OutsideMem)))
	}
	add(lvl, tk, text)
	if lvl != "ok" {
		bad++
	}
	for _, c := range r.Ctrs {
		if c.MemLimit > 0 && float64(c.MemMax)/float64(c.MemLimit) >= 0.9 {
			add("warn", "i_limit_t", L(lang, "i_limit", c.Name, fmtBytes(float64(c.MemMax)), fmtBytes(float64(c.MemLimit)), fmtPct(float64(c.MemMax)/float64(c.MemLimit)*100)))
			bad++
		}
	}
	if r.Host.SwapTot > 0 && (float64(r.SwapAvg) > 0.25*float64(r.Host.SwapTot) || r.SwapAvg > 256<<20) {
		add("warn", "i_swap_t", L(lang, "i_swap", fmtBytes(float64(r.SwapAvg)), fmtBytes(float64(r.SwapMax)), fmtBytes(float64(r.Host.SwapTot))))
		bad++
	}

	// CPU
	lvl, tk = "ok", "i_cpu_ok_t"
	if cpu.Avg >= 70 || r.CPUHigh >= 25 {
		lvl, tk = "warn", "i_cpu_warn_t"
		bad++
	}
	text = L(lang, "i_cpu", fmtPct(cpu.Avg), fmtPct(cpu.P95), fmtPct(cpu.Max), fmtTime(lang, cpu.MaxAt, r.Loc), fmtPct(r.CPUHigh))
	tops = nil
	byCPU := append([]CtrAgg(nil), r.Ctrs...)
	sort.Slice(byCPU, func(i, j int) bool { return byCPU[i].CPUAvg > byCPU[j].CPUAvg })
	for _, c := range byCPU {
		if c.CPUAvg < 0.5 || len(tops) >= 3 {
			break
		}
		tops = append(tops, fmt.Sprintf("%s (%s)", c.Name, fmtPct(c.CPUAvg)))
	}
	if len(tops) > 0 {
		text += " " + L(lang, "i_cpu_top", strings.Join(tops, ", "))
	}
	add(lvl, tk, text)
	if ld := r.Stats["load"]; ld.Avg > float64(r.Host.CPUs) {
		add("warn", "i_load_t", L(lang, "i_load", ld.Avg, r.Host.CPUs, ld.Max))
		bad++
	}
	if w := r.Stats["iowait"]; w.Avg >= 10 {
		add("warn", "i_iowait_t", L(lang, "i_iowait", fmtPct(w.Avg), fmtPct(w.Max)))
		bad++
	}
	if s := r.Stats["steal"]; s.Avg >= 5 {
		add("warn", "i_steal_t", L(lang, "i_steal", fmtPct(s.Avg), fmtPct(s.Max)))
		bad++
	}

	// Disk
	var worst *DiskAgg
	for i := range r.Disks {
		if worst == nil || r.Disks[i].UsedPct > worst.UsedPct {
			worst = &r.Disks[i]
		}
	}
	for i := range r.Disks {
		d := &r.Disks[i]
		if d.UsedPct < 80 && d.DaysToFull == 0 {
			continue
		}
		lvl, tk = "ok", "i_disk_ok_t"
		switch {
		case d.UsedPct >= 90 || (d.DaysToFull > 0 && d.DaysToFull < 3):
			lvl, tk = "crit", "i_disk_crit_t"
		case d.UsedPct >= 80 || (d.DaysToFull > 0 && d.DaysToFull < 14):
			lvl, tk = "warn", "i_disk_warn_t"
		}
		if lvl == "ok" {
			continue
		}
		bad++
		text = L(lang, "i_disk", d.Mount, fmtPct(d.UsedPct), fmtBytes(float64(d.Used)), fmtBytes(float64(d.Total)), fmtBytes(float64(d.Free)))
		if d.PerDay != 0 {
			text += " " + L(lang, "i_disk_grow", fmtSigned(float64(d.Delta)), fmtSigned(d.PerDay))
		}
		if d.DaysToFull > 0 {
			text += " " + L(lang, "i_disk_full", fmtDays(lang, d.DaysToFull))
		}
		add(lvl, tk, text)
	}
	if worst != nil && worst.UsedPct < 80 && bad == 0 {
		add("ok", "i_disk_ok_t", L(lang, "i_disk_okline"))
	}

	// Storage consumers
	if s := r.Storage; s != nil {
		type kv struct {
			name string
			size int64
		}
		var items []kv
		for _, v := range s.TopVols {
			items = append(items, kv{"volume " + v.Name, v.Size})
		}
		for _, v := range s.TopImages {
			items = append(items, kv{"image " + v.Name, v.Size})
		}
		for _, v := range s.Dirs {
			items = append(items, kv{v.Path, v.Size})
		}
		if s.Build.Size > 0 {
			items = append(items, kv{"build cache", s.Build.Size})
		}
		sort.Slice(items, func(i, j int) bool { return items[i].size > items[j].size })
		var parts []string
		for _, it := range items {
			if len(parts) >= 4 {
				break
			}
			parts = append(parts, fmt.Sprintf("%s (%s)", it.name, fmtBytes(float64(it.size))))
		}
		if len(parts) > 0 {
			add("info", "i_store_t", L(lang, "i_store", strings.Join(parts, ", ")))
		}
		rec := s.Images.Reclaimable + s.Build.Reclaimable + s.Ctrs.Reclaimable
		if rec > 1<<30 {
			var what []string
			if s.Images.Reclaimable > 0 {
				what = append(what, fmt.Sprintf("%s %s", L(lang, "k_images"), fmtBytes(float64(s.Images.Reclaimable))))
			}
			if s.Build.Reclaimable > 0 {
				what = append(what, fmt.Sprintf("%s %s", L(lang, "k_build"), fmtBytes(float64(s.Build.Reclaimable))))
			}
			if s.Ctrs.Reclaimable > 0 {
				what = append(what, fmt.Sprintf("%s %s", L(lang, "k_ctrs"), fmtBytes(float64(s.Ctrs.Reclaimable))))
			}
			text = L(lang, "i_reclaim", fmtBytes(float64(rec)), strings.Join(what, ", "))
			if s.Volumes.Reclaimable > 0 {
				text += " " + L(lang, "i_unusedvol", fmtBytes(float64(s.Volumes.Reclaimable)))
			}
			add("info", "i_reclaim_t", text)
		}
	}

	// Container stability
	if len(r.Events) > 0 {
		count := map[string]int{}
		for _, e := range r.Events {
			if e.Kind == "stopped" || e.Kind == "restarting" || e.Kind == "unhealthy" || e.Kind == "recreated" {
				count[e.Name]++
			}
		}
		type nc struct {
			n string
			c int
		}
		var arr []nc
		total := 0
		for n, c := range count {
			arr = append(arr, nc{n, c})
			total += c
		}
		sort.Slice(arr, func(i, j int) bool { return arr[i].c > arr[j].c || arr[i].c == arr[j].c && arr[i].n < arr[j].n })
		if total >= 3 {
			var parts []string
			for i, x := range arr {
				if i >= 3 {
					break
				}
				parts = append(parts, fmt.Sprintf("%s ×%d", x.n, x.c))
			}
			add("warn", "i_ev_t", L(lang, "i_ev", total, strings.Join(parts, ", ")))
			bad++
		}
	}
	var down []string
	for _, c := range r.Ctrs {
		if !c.Running && c.State != "" && !strings.Contains(c.State, "Exited (0)") {
			down = append(down, c.Name+" ("+c.State+")")
		} else if c.Running && strings.Contains(strings.ToLower(c.State), "unhealthy") {
			down = append(down, c.Name+" (unhealthy)")
		}
	}
	if len(down) > 0 {
		if len(down) > 5 {
			down = down[:5]
		}
		add("warn", "i_down_t", L(lang, "i_down", strings.Join(down, ", ")))
		bad++
	}

	// Traffic and disk activity, for context
	rx, tx, dr, dw := r.Stats["rx"], r.Stats["tx"], r.Stats["diskR"], r.Stats["diskW"]
	add("info", "i_net_t", L(lang, "i_net", fmtBytes(float64(r.NetIn)), fmtBytes(float64(r.NetOut)), fmtRate(rx.Max), fmtRate(tx.Max)))
	add("info", "i_io_t", L(lang, "i_io", fmtBytes(float64(r.DiskRead)), fmtBytes(float64(r.DiskWrite)), fmtRate(dr.Max), fmtRate(dw.Max)))

	if bad == 0 {
		out = append([]Insight{{Level: "ok", Title: L(lang, "i_allok_t"), Text: L(lang, "i_allok")}}, out...)
	}
	order := map[string]int{"crit": 0, "warn": 1, "ok": 2, "info": 3}
	sort.SliceStable(out, func(i, j int) bool { return order[out[i].Level] < order[out[j].Level] })
	return out
}
