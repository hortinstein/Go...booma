package obs

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"sort"
	"sync"
	"time"

	"bogoma/internal/mockclient"
)

// The synthetic probe is a headless Dreamcast (internal/mockclient) that logs
// in every few minutes: login gate, ship, block, lobby, then disconnects. It
// sees the server the way a player does, so it catches what process metrics
// miss (a wedged handshake, a ship port nobody listens on). Its results feed
// service level objectives (SLOs): "99% of logins succeed" and "95% of
// logins reach the lobby within the latency target", measured over a window,
// with an error budget saying how many more failures the window can absorb.

// ProbeStep is one timed part of a probe.
type ProbeStep struct {
	Name string  `json:"name"`
	Ms   float64 `json:"ms"`
}

// ProbeResult is one probe run.
type ProbeResult struct {
	Time    time.Time   `json:"time"`
	OK      bool        `json:"ok"`
	Error   string      `json:"error,omitempty"`
	TotalMs float64     `json:"total_ms"`
	Steps   []ProbeStep `json:"steps,omitempty"`
	Trace   string      `json:"trace,omitempty"`
}

// ProbeName is the probe's character name. It starts with "Bot", so the
// server leaves it out of player statistics.
const ProbeName = "BotProbe"

// Prober runs probes and keeps a week of results.
type Prober struct {
	Path      string                // results file (JSON lines); "" keeps them in memory only
	Interval  func() time.Duration  // 0: paused
	LoginAddr func() string         // host:port of a login gate port
	Targets   func() (float64, int) // SLO: success percent, latency ms
	Run1      func() ProbeResult    // replaces the real probe (tests)
	mu        sync.Mutex
	results   []ProbeResult
	running   bool
}

const probeKeep = 7 * 24 * time.Hour

// Load reads saved results.
func (p *Prober) Load() error {
	if p.Path == "" {
		return nil
	}
	f, err := os.Open(p.Path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	cut := time.Now().Add(-probeKeep)
	var rs []ProbeResult
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r ProbeResult
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.Time.After(cut) {
			rs = append(rs, r)
		}
	}
	p.mu.Lock()
	p.results = rs
	p.mu.Unlock()
	return p.rewrite(rs)
}

func (p *Prober) rewrite(rs []ProbeResult) error {
	tmp := p.Path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	for _, r := range rs {
		enc.Encode(r)
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, p.Path)
}

// Loop probes on the interval until stop closes.
func (p *Prober) Loop(stop <-chan struct{}) {
	select { // let the listeners come up first
	case <-time.After(5 * time.Second):
	case <-stop:
		return
	}
	for {
		every := p.Interval()
		if every > 0 {
			p.Probe()
		} else {
			every = time.Minute // paused: look at the setting again in a minute
		}
		select {
		case <-time.After(every):
		case <-stop:
			return
		}
	}
}

// Probe runs one probe now and records it. A probe already running is not
// doubled: the caller gets that one's result.
func (p *Prober) Probe() ProbeResult {
	p.mu.Lock()
	if p.running {
		p.mu.Unlock()
		for i := 0; i < 200; i++ {
			time.Sleep(50 * time.Millisecond)
			p.mu.Lock()
			if !p.running {
				r := p.results[len(p.results)-1]
				p.mu.Unlock()
				return r
			}
			p.mu.Unlock()
		}
		return ProbeResult{Time: time.Now(), Error: "another probe is still running"}
	}
	p.running = true
	p.mu.Unlock()

	var r ProbeResult
	if p.Run1 != nil {
		r = p.Run1()
	} else {
		r = p.run()
	}
	res := "ok"
	if !r.OK {
		res = "fail"
	}
	ProbeRuns.Inc(res)
	ProbeSeconds.Observe(r.TotalMs / 1000)

	p.mu.Lock()
	p.results = append(p.results, r)
	cut := time.Now().Add(-probeKeep)
	i := 0
	for i < len(p.results) && p.results[i].Time.Before(cut) {
		i++
	}
	p.results = p.results[i:]
	p.running = false
	p.mu.Unlock()
	if p.Path != "" {
		if f, err := os.OpenFile(p.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			json.NewEncoder(f).Encode(r)
			f.Close()
		}
	}
	return r
}

func (p *Prober) run() ProbeResult {
	r := ProbeResult{Time: time.Now()}
	root := Tracing.Start("probe (client side)", nil, A("probe.target", p.LoginAddr()), A("player.name", "Synthetic probe"))
	r.Trace = root.TraceID()
	defer root.End()
	c := mockclient.New(ProbeName)
	c.Serial, c.AccessKey, c.Timeout = "BOGOPROBE", "SYNTHETIC0001", 5*time.Second
	defer c.Close()
	step := func(name string, fn func() error) bool {
		sp := root.Child(name)
		t := time.Now()
		err := fn()
		r.Steps = append(r.Steps, ProbeStep{name, ms(time.Since(t))})
		if err != nil {
			sp.Fail(err.Error())
			root.Fail(name + ": " + err.Error())
			r.Error = name + ": " + err.Error()
		}
		sp.End()
		return err == nil
	}
	var ship string
	ok := step("login gate", func() (err error) { ship, err = c.LoginGate(p.LoginAddr(), 0); return }) &&
		step("ship and lobby", func() error { return c.EnterShip(ship, 1) })
	r.OK = ok
	r.TotalMs = ms(time.Since(r.Time))
	root.Set("probe.ok", ok)
	return r
}

// ---------------------------------------------------------------------------
// SLOs

// SLOWindow summarises the probes in one window.
type SLOWindow struct {
	Label        string  `json:"label"`
	Runs         int     `json:"runs"`
	OK           int     `json:"ok"`
	Availability float64 `json:"availability"` // percent; -1 without runs
	FastPct      float64 `json:"fast_pct"`     // percent of successful runs within the latency target
	P50          float64 `json:"p50_ms"`
	P95          float64 `json:"p95_ms"`
	P99          float64 `json:"p99_ms"`
	BudgetLeft   float64 `json:"budget_left"` // percent of the error budget unused (negative: overspent)
	BurnRate     float64 `json:"burn_rate"`   // failure rate / allowed failure rate; 1 spends the budget exactly over the window
}

// ProbeReport is what the Health tab draws.
type ProbeReport struct {
	Interval      int           `json:"interval_s"`
	TargetSuccess float64       `json:"target_success"`
	TargetMs      int           `json:"target_ms"`
	Windows       []SLOWindow   `json:"windows"`
	Results       []ProbeResult `json:"results"` // the last day, oldest first
	Running       bool          `json:"running"`
}

// Report summarises the results.
func (p *Prober) Report() ProbeReport {
	p.mu.Lock()
	rs := append([]ProbeResult(nil), p.results...)
	running := p.running
	p.mu.Unlock()
	target, targetMs := 99.0, 1000
	if p.Targets != nil {
		target, targetMs = p.Targets()
	}
	rep := ProbeReport{TargetSuccess: target, TargetMs: targetMs, Running: running}
	if p.Interval != nil {
		rep.Interval = int(p.Interval() / time.Second)
	}
	now := time.Now()
	for _, w := range []struct {
		label string
		d     time.Duration
	}{{"1 hour", time.Hour}, {"24 hours", 24 * time.Hour}, {"7 days", probeKeep}} {
		rep.Windows = append(rep.Windows, window(w.label, rs, now.Add(-w.d), target, targetMs))
	}
	for i, r := range rs {
		if r.Time.After(now.Add(-24 * time.Hour)) {
			rep.Results = rs[i:]
			break
		}
	}
	return rep
}

func window(label string, rs []ProbeResult, since time.Time, target float64, targetMs int) SLOWindow {
	w := SLOWindow{Label: label, Availability: -1, FastPct: -1, BudgetLeft: 100}
	var lat []float64
	fast := 0
	for _, r := range rs {
		if r.Time.Before(since) {
			continue
		}
		w.Runs++
		if r.OK {
			w.OK++
			lat = append(lat, r.TotalMs)
			if r.TotalMs <= float64(targetMs) {
				fast++
			}
		}
	}
	if w.Runs == 0 {
		return w
	}
	w.Availability = round2(100 * float64(w.OK) / float64(w.Runs))
	if len(lat) > 0 {
		w.FastPct = round2(100 * float64(fast) / float64(len(lat)))
		sort.Float64s(lat)
		w.P50, w.P95, w.P99 = pct(lat, 50), pct(lat, 95), pct(lat, 99)
	}
	allowed := 1 - target/100 // allowed failure fraction
	failed := float64(w.Runs-w.OK) / float64(w.Runs)
	if allowed > 0 {
		w.BurnRate = round2(failed / allowed)
		w.BudgetLeft = round2(100 * (1 - failed/allowed))
	} else if failed > 0 {
		w.BurnRate, w.BudgetLeft = math.Inf(1), -100
	}
	if math.IsInf(w.BurnRate, 0) { // JSON has no infinity
		w.BurnRate = 999
	}
	return w
}

func pct(sorted []float64, p float64) float64 {
	i := int(math.Ceil(p/100*float64(len(sorted)))) - 1
	if i < 0 {
		i = 0
	}
	return round2(sorted[i])
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
