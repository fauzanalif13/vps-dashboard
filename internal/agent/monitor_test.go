package agent

import (
	"bytes"
	"context"
	"math"
	"os"
	"testing"
	"time"
)

func synthMonitor(t *testing.T, days int) *Agent {
	t.Helper()
	a, _ := newTestAgent(t)
	a.docker = newDocker("/nonexistent/docker.sock")
	a.mon = newMonitor(a)
	now := time.Now().Unix()
	step := int64(300)
	n := int64(days) * 86400 / step
	for i := n; i >= 0; i-- {
		ts := now - i*step
		ph := float64(i) / 20
		cpu := 25 + 20*math.Sin(ph)
		rec := monRec{
			S:       Sample{T: ts, CPU: cpu, User: cpu * .7, Sys: cpu * .3, Iowait: 2 + math.Abs(math.Sin(ph*3))*3, Mem: 60 + 15*math.Sin(ph/3), Load: 1.2 + math.Sin(ph), Rx: 40e3 + 30e3*math.Abs(math.Sin(ph)), Tx: 90e3 + 50e3*math.Abs(math.Cos(ph)), DiskR: 1e5, DiskW: 3e5},
			MemTot:  4 << 30, MaxCPU: cpu + 20, MaxMem: 60 + 15*math.Sin(ph/3) + 3,
			Disks: []diskSample{{M: "/", Used: uint64(20e9) + uint64(float64(n-i)*2e6), Total: 40e9}},
		}
		rec.MemUsed = uint64(rec.S.Mem / 100 * float64(rec.MemTot))
		rec.Ctrs = []ctrSample{
			{N: "app_backend", CPU: cpu * .5, Mem: 900 << 20, MaxC: cpu, MaxM: 1100 << 20, Lim: 1 << 30},
			{N: "example_db", CPU: cpu * .2, Mem: 1200 << 20, MaxC: cpu, MaxM: 1300 << 20},
		}
		a.mon.coarse = append(a.mon.coarse, rec)
	}
	a.mon.events = []monEvent{{T: now - 3600, Kind: "stopped", Name: "app_backend", Detail: "Exited (1) 1 hour ago"}, {T: now - 3000, Kind: "started", Name: "app_backend"}}
	a.mon.st = &Storage{At: now, Images: DockerPart{Size: 8 << 30, Count: 10, Reclaimable: 2 << 30}, Volumes: DockerPart{Size: 3 << 30, Count: 4},
		Build: DockerPart{Size: 4 << 30, Count: 20, Reclaimable: 4 << 30}, TopVols: []NameSize{{Name: "example_db_data", Size: 2 << 30, Users: []string{"example_db"}}},
		TopImages: []NameSize{{Name: "golang:1.25-alpine", Size: 600 << 20}}, Dirs: []DirRow{{Path: "/home/user/vps-system", Size: 3 << 30}},
		Largest: []bigFile{{Path: "/home/x/big.iso", Size: 1 << 30}}}
	a.mon.stAt = time.Now()
	return a
}

func TestReportRanges(t *testing.T) {
	a := synthMonitor(t, 30)
	for _, rng := range []string{"1h", "6h", "1d", "7d", "30d"} {
		for _, lang := range []string{"id", "en"} {
			r, err := a.buildReport(context.Background(), reportOpt{Range: rng, Lang: lang, Storage: true, Files: true})
			if err != nil {
				t.Fatal(err)
			}
			if r.Coverage.Points == 0 || len(r.Series) < 2 || len(r.Series) > 240 {
				t.Fatalf("%s: points %d series %d", rng, r.Coverage.Points, len(r.Series))
			}
			if len(r.Ctrs) == 0 || r.Ctrs[0].Name != "example_db" {
				t.Fatalf("%s: containers not ranked by memory: %+v", rng, r.Ctrs)
			}
			if len(r.Insights) == 0 || len(r.Disks) != 1 || r.Disks[0].DaysToFull <= 0 {
				t.Fatalf("%s: insights %d disks %+v", rng, len(r.Insights), r.Disks)
			}
			b := renderPDF(r)
			if !bytes.HasPrefix(b, []byte("%PDF-1.4")) || len(b) < 5000 {
				t.Fatalf("%s/%s: pdf too small (%d)", rng, lang, len(b))
			}
			if dir := os.Getenv("VD_PDF_OUT"); dir != "" {
				_ = os.WriteFile(dir+"/report-"+rng+"-"+lang+".pdf", b, 0o644)
			}
		}
	}
	if _, err := a.buildReport(context.Background(), reportOpt{Range: "2y"}); err == nil {
		t.Fatal("bad range accepted")
	}
}

func TestReportEmpty(t *testing.T) {
	a, _ := newTestAgent(t)
	a.docker = newDocker("/nonexistent/docker.sock")
	a.mon = newMonitor(a)
	r, err := a.buildReport(context.Background(), reportOpt{Range: "1h", Lang: "en"})
	if err != nil || len(r.Insights) != 1 || r.Insights[0].Level != "info" {
		t.Fatalf("%v %+v", err, r)
	}
	if len(renderPDF(r)) < 1000 {
		t.Fatal("empty report should still render")
	}
}

func TestMonitorPersistence(t *testing.T) {
	a := synthMonitor(t, 1)
	a.mon.rewrite()
	b := newMonitor(a)
	b.load()
	if len(b.coarse) != len(a.mon.coarse) || len(b.events) != 2 {
		t.Fatalf("reloaded %d/%d records, %d events", len(b.coarse), len(a.mon.coarse), len(b.events))
	}
	recs, _ := a.mon.window(time.Now().Add(-time.Hour))
	if len(recs) < 10 || len(recs) > 14 {
		t.Fatalf("1h window has %d records", len(recs))
	}
}

func TestMergeRecs(t *testing.T) {
	rs := []monRec{
		{S: Sample{T: 1, CPU: 10, Mem: 50}, MaxCPU: 30, Ctrs: []ctrSample{{N: "a", CPU: 10, Mem: 100, MaxM: 120}}},
		{S: Sample{T: 2, CPU: 30, Mem: 70}, MaxCPU: 90, Ctrs: []ctrSample{{N: "a", CPU: 30, Mem: 200, MaxM: 250}}},
	}
	m := mergeRecs(rs)
	if m.S.CPU != 20 || m.S.Mem != 60 || m.MaxCPU != 90 || m.Ctrs[0].Mem != 150 || m.Ctrs[0].MaxM != 250 || m.S.T != 2 {
		t.Fatalf("%+v", m)
	}
}
