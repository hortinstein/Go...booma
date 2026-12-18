package obs

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMetricsText(t *testing.T) {
	r := NewRegistry()
	c := &Counter{name: "t_total", help: "test", labels: []string{"result"}, vals: map[string]float64{}}
	r.add(c.name, c)
	c.Inc("ok")
	c.Add(2, "fail")
	c.Add(-1, "ok") // ignored: counters only go up
	h := &Histogram{name: "t_seconds", help: "h", bounds: []float64{0.1, 1}, counts: make([]uint64, 3)}
	r.add(h.name, h)
	h.Observe(0.05)
	h.Observe(0.5)
	h.Observe(3)
	var b strings.Builder
	if err := r.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	want := `# HELP t_total test
# TYPE t_total counter
t_total{result="fail"} 2
t_total{result="ok"} 1
# HELP t_seconds h
# TYPE t_seconds histogram
t_seconds_bucket{le="0.1"} 1
t_seconds_bucket{le="1"} 2
t_seconds_bucket{le="+Inf"} 3
t_seconds_sum 3.55
t_seconds_count 3
`
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
	if got := labelText([]string{"a", `q"\` + "\n"}); got != `{a="q\"\\\n"}` {
		t.Errorf("escaping: %s", got)
	}
}

func TestDefaultMetricsListed(t *testing.T) {
	var b strings.Builder
	Default.WriteText(&b)
	for _, name := range []string{"bogoma_logins_total", "bogoma_ping_rtt_seconds_bucket", "bogoma_probe_runs_total"} {
		if !strings.Contains(b.String(), name) {
			t.Errorf("/metrics lacks %s", name)
		}
	}
}

func TestProfiles(t *testing.T) {
	p := &Profiler{next: 1}
	for _, kind := range []string{"goroutine", "heap", "allocs"} {
		snap, err := p.Capture(context.Background(), kind, 0)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if snap.Tree == nil || snap.Total <= 0 || len(snap.Top) == 0 {
			t.Errorf("%s: empty profile: total %d, %d top rows", kind, snap.Total, len(snap.Top))
		}
	}
	snap, _ := p.Get(1)
	if snap.Sample != "goroutine" || snap.Unit != "count" {
		t.Errorf("goroutine profile shows %s in %s", snap.Sample, snap.Unit)
	}
	// This test runs in a goroutine, so some stack holds testing.tRunner.
	found := false
	var walk func(n *FlameNode)
	walk = func(n *FlameNode) {
		if strings.Contains(n.Name, "testing.tRunner") {
			found = true
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(snap.Tree)
	if !found {
		t.Error("no testing.tRunner frame in the goroutine profile")
	}
	if len(p.List()) != 3 || p.List()[0].Tree != nil {
		t.Error("List should give the 3 profiles, newest first, without trees")
	}
	if _, err := p.Capture(context.Background(), "nope", 0); err == nil {
		t.Error("unknown kind accepted")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	go func() { // something to sample
		for ctx.Err() == nil {
			_ = strings.Repeat("x", 1000)
		}
	}()
	cpu, err := p.Capture(ctx, "cpu", 5)
	if err != nil {
		t.Fatal(err)
	}
	if cpu.Sample != "cpu" || cpu.Unit != "nanoseconds" {
		t.Errorf("cpu profile shows %s in %s", cpu.Sample, cpu.Unit)
	}
	if _, err := Flame([]byte("not gzip"), ""); err == nil {
		t.Error("garbage decoded")
	}
}

func TestTraces(t *testing.T) {
	got := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
		got <- body
	}))
	defer srv.Close()
	tr := NewTracer("test", 100)
	tr.Endpoint = func() string { return srv.URL }
	root := tr.Start("login gate connection", nil, A("net.peer.address", "10.0.0.1"))
	tr.Remember("visit:10.0.0.1", root, time.Minute)
	stage := root.Child("login")
	stage.Event("kill", A("enemy.name", "Booma"))
	stage.End()
	root.End()
	ship := tr.Start("ship 1 connection", tr.Take("visit:10.0.0.1"), A("player.name", "Ash"))
	ship.Fail("boom")
	if tr.Take("visit:10.0.0.1") != nil {
		t.Error("a remembered span was handed out twice")
	}

	traces := tr.Recent(10)
	if len(traces) != 1 {
		t.Fatalf("%d traces, want 1 (the ship joins the login trace)", len(traces))
	}
	tv := traces[0]
	if tv.Name != "login gate connection" || !tv.Open || !tv.Err || tv.Player != "Ash" || len(tv.Spans) != 3 {
		t.Errorf("trace = %+v", tv)
	}
	if tv.Spans[1].Events[0].Name != "kill" {
		t.Errorf("events: %+v", tv.Spans[1].Events)
	}
	ship.End()

	tr.mu.Lock()
	n := len(tr.done)
	tr.mu.Unlock()
	if n != 3 {
		t.Fatalf("%d spans done", n)
	}
	select {
	case body := <-got:
		rs := body["resourceSpans"].([]any)[0].(map[string]any)
		spans := rs["scopeSpans"].([]any)[0].(map[string]any)["spans"].([]any)
		s0 := spans[0].(map[string]any)
		if len(s0["traceId"].(string)) != 32 || len(s0["spanId"].(string)) != 16 {
			t.Errorf("ids: %v", s0)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("nothing exported")
	}
	var nilSpan *Span // every method is safe on nil
	nilSpan.Set("a", 1)
	nilSpan.Event("x")
	nilSpan.Fail("y")
	nilSpan.End()
	if nilSpan.Child("c") != nil || nilSpan.TraceID() != "" {
		t.Error("nil span made something")
	}
}

func TestSLO(t *testing.T) {
	now := time.Now()
	var queue []ProbeResult
	for i := 0; i < 100; i++ {
		queue = append(queue, ProbeResult{Time: now.Add(-time.Duration(100-i) * time.Minute), OK: i != 50, TotalMs: float64(10 + i)})
	}
	p := &Prober{Interval: func() time.Duration { return 5 * time.Minute }, Targets: func() (float64, int) { return 99, 100 }}
	for range queue {
		p.Run1 = func() ProbeResult { r := queue[0]; queue = queue[1:]; return r }
		p.Probe()
	}
	rep := p.Report()
	day := rep.Windows[1]
	if day.Runs != 100 || day.OK != 99 || day.Availability != 99 {
		t.Errorf("24h window: %+v", day)
	}
	if day.BudgetLeft != 0 || day.BurnRate != 1 {
		t.Errorf("one failure in 100 at a 99%% target spends the budget exactly: %+v", day)
	}
	if day.FastPct != 90.91 { // 90 of the 99 successes took ≤100 ms
		t.Errorf("fast = %v", day.FastPct)
	}
	if day.P50 != 59 || day.P99 != 109 {
		t.Errorf("percentiles %v %v", day.P50, day.P99)
	}
	hour := rep.Windows[0]
	if hour.Runs != 59 || hour.OK != 58 || hour.BurnRate != 1.69 || hour.BudgetLeft != -69.49 { // the failure is 50 minutes old
		t.Errorf("1h window: %+v", hour)
	}
	if len(rep.Results) != 100 {
		t.Errorf("%d results", len(rep.Results))
	}
	empty := window("x", nil, now, 99, 100)
	if empty.Availability != -1 {
		t.Errorf("no runs: %+v", empty)
	}
}

func TestProbeFile(t *testing.T) {
	path := t.TempDir() + "/probes.jsonl"
	p := &Prober{Path: path, Run1: func() ProbeResult { return ProbeResult{Time: time.Now(), OK: true, TotalMs: 5} }}
	p.Probe()
	p.Probe()
	q := &Prober{Path: path}
	if err := q.Load(); err != nil {
		t.Fatal(err)
	}
	if len(q.Report().Results) != 2 {
		t.Errorf("reloaded %d results", len(q.Report().Results))
	}
}
