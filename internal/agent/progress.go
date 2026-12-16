package agent

import (
	"context"
	"io"
	"sync"
	"time"
)

// jobProgress is what the dashboard shows while a backup runs: a progress
// bar (Done/Total bytes) and the item currently being processed (Current,
// Detail, Item/Items within Section).
type jobProgress struct {
	Phase   string `json:"phase"`             // prepare | running | done | failed
	Section string `json:"section,omitempty"` // database | folder
	Item    int    `json:"item"`
	Items   int    `json:"items"`
	Current string `json:"current,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Done    int64  `json:"done"`
	Total   int64  `json:"total"`
	Percent int    `json:"percent"`
}

// pauseGate lets a running backup block at its next write. Writes are done
// through pauseWriter, so blocking there naturally backpressures pg_dump and
// the tar writer without buffering the whole archive.
type pauseGate struct {
	mu       sync.Mutex
	paused   bool
	resumeCh chan struct{}
}

func newPauseGate() *pauseGate { return &pauseGate{} }

func (g *pauseGate) pause() {
	if g == nil {
		return
	}
	g.mu.Lock()
	if !g.paused {
		g.paused = true
		g.resumeCh = make(chan struct{})
	}
	g.mu.Unlock()
}

func (g *pauseGate) resume() {
	if g == nil {
		return
	}
	g.mu.Lock()
	if g.paused {
		g.paused = false
		close(g.resumeCh)
		g.resumeCh = nil
	}
	g.mu.Unlock()
}

func (g *pauseGate) isPaused() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.paused
}

func (g *pauseGate) wait(ctx context.Context) error {
	if g == nil {
		return ctx.Err()
	}
	for {
		g.mu.Lock()
		if !g.paused {
			g.mu.Unlock()
			return ctx.Err()
		}
		ch := g.resumeCh
		g.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}

type pauseWriter struct {
	w   io.Writer
	g   *pauseGate
	ctx context.Context
}

func (p *pauseWriter) Write(b []byte) (int, error) {
	if p.g != nil {
		if err := p.g.wait(p.ctx); err != nil {
			return 0, err
		}
	}
	return p.w.Write(b)
}

// progressWriter counts bytes flowing through it and reports them.
type progressWriter struct {
	w   io.Writer
	add func(int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	if n > 0 && p.add != nil {
		p.add(int64(n))
	}
	return n, err
}

// progressUpdater owns the live jobProgress of one run. Updates are pushed
// into the runner's state at most every ~150 ms so polling the dashboard is
// cheap while small files still update quickly.
type progressUpdater struct {
	b        *backupRunner
	id       string
	mu       sync.Mutex
	p        jobProgress
	lastPush time.Time
}

func (u *progressUpdater) calcLocked() {
	pct := 0
	if u.p.Total > 0 {
		pct = int(u.p.Done * 100 / u.p.Total)
	} else if u.p.Items > 0 && u.p.Item > 1 {
		pct = 0
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 99 {
		pct = 99
	}
	u.p.Percent = pct
}

func (u *progressUpdater) pushLocked(force bool) {
	if u == nil {
		return
	}
	now := time.Now()
	if !force && now.Sub(u.lastPush) < 150*time.Millisecond {
		return
	}
	u.lastPush = now
	cp := u.p
	u.b.mu.Lock()
	if s := u.b.state[u.id]; s != nil && s.Running {
		s.Progress = &cp
	}
	u.b.mu.Unlock()
}

func (u *progressUpdater) update(fn func(*jobProgress), force bool) {
	if u == nil {
		return
	}
	u.mu.Lock()
	fn(&u.p)
	u.calcLocked()
	u.pushLocked(force)
	u.mu.Unlock()
}

func (u *progressUpdater) flush() {
	if u == nil {
		return
	}
	u.mu.Lock()
	u.pushLocked(true)
	u.mu.Unlock()
}

func (u *progressUpdater) startPlan(items int, total int64) {
	u.update(func(p *jobProgress) {
		p.Phase = "running"
		p.Items = items
		p.Item = 0
		p.Total = total
		p.Done = 0
		p.Current = ""
		p.Detail = ""
		p.Section = ""
	}, true)
}

func (u *progressUpdater) setItem(item, items int, section, current, detail string) {
	u.update(func(p *jobProgress) {
		p.Phase = "running"
		p.Item, p.Items = item, items
		p.Section, p.Current, p.Detail = section, current, detail
	}, true)
}

func (u *progressUpdater) setDetail(detail string) {
	u.update(func(p *jobProgress) { p.Detail = detail }, false)
}

func (u *progressUpdater) addBytes(n int64) {
	if n <= 0 {
		return
	}
	u.update(func(p *jobProgress) { p.Done += n }, false)
}

func (u *progressUpdater) addBytesNow(n int64) {
	if n <= 0 {
		return
	}
	u.update(func(p *jobProgress) { p.Done += n }, true)
}

// tarHooks lets a tar walker report progress while archiving files.
type tarHooks struct {
	file  func(name string, size int64)
	bytes func(int64)
}
