// Package obs is BoGoma's observability kit: Prometheus metrics, OpenTelemetry
// traces, profiles and a synthetic login probe. It has no dependencies
// outside the standard library; the formats it speaks are open standards, so
// the usual tools read them:
//
//   - /metrics is the Prometheus text exposition format 0.0.4
//     (https://prometheus.io/docs/instrumenting/exposition_formats/).
//   - Traces are exported as OTLP/HTTP JSON
//     (https://opentelemetry.io/docs/specs/otlp/), the protocol Jaeger,
//     Tempo, Honeycomb and the OpenTelemetry Collector all accept.
//   - Profiles are the pprof format `go tool pprof` opens.
package obs

import (
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Sample is one value of a metric with its labels, e.g.
// bogoma_players{stage="lobby"} 3.
type Sample struct {
	Labels []string // name, value, name, value…
	Value  float64
}

// Family is a metric with its samples, as written to /metrics.
type Family struct {
	Name, Help, Type string // Type: counter, gauge or histogram
	Samples          []Sample
}

type collector interface{ collect() []Family }

// Registry holds metrics. Most code uses Default.
type Registry struct {
	mu    sync.Mutex
	order []string
	byKey map[string]collector
}

// Default is the registry /metrics serves.
var Default = NewRegistry()

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{byKey: map[string]collector{}} }

func (r *Registry) add(key string, c collector) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.byKey[key]; !ok {
		r.order = append(r.order, key)
	}
	r.byKey[key] = c // a second registration replaces the first (tests build several dashboards)
}

// Collect returns every family, in registration order.
func (r *Registry) Collect() []Family {
	r.mu.Lock()
	cs := make([]collector, 0, len(r.order))
	for _, k := range r.order {
		cs = append(cs, r.byKey[k])
	}
	r.mu.Unlock()
	var out []Family
	for _, c := range cs {
		out = append(out, c.collect()...)
	}
	return out
}

// WriteText writes every metric in the Prometheus text format.
func (r *Registry) WriteText(w io.Writer) error {
	for _, f := range r.Collect() {
		if _, err := fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", f.Name, escHelp(f.Help), f.Name, f.Type); err != nil {
			return err
		}
		for _, s := range f.Samples {
			name := f.Name
			if len(s.Labels) > 0 && strings.HasPrefix(s.Labels[0], "__suffix") {
				name += s.Labels[1]
				s.Labels = s.Labels[2:]
			}
			if _, err := fmt.Fprintf(w, "%s%s %s\n", name, labelText(s.Labels), num(s.Value)); err != nil {
				return err
			}
		}
	}
	return nil
}

func escHelp(s string) string { return strings.NewReplacer(`\`, `\\`, "\n", `\n`).Replace(s) }

func labelText(l []string) string {
	if len(l) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteByte('{')
	for i := 0; i+1 < len(l); i += 2 {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(l[i])
		b.WriteString(`="`)
		b.WriteString(strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(l[i+1]))
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String()
}

func num(v float64) string {
	switch {
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	case math.IsNaN(v):
		return "NaN"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// ---------------------------------------------------------------------------
// Counters

// Counter is a value that only goes up, optionally split by labels.
type Counter struct {
	name, help string
	labels     []string
	mu         sync.Mutex
	vals       map[string]float64 // key: label values joined by \x00
}

// NewCounter registers a counter in Default. labels names its dimensions.
func NewCounter(name, help string, labels ...string) *Counter {
	c := &Counter{name: name, help: help, labels: labels, vals: map[string]float64{}}
	if len(labels) == 0 {
		c.vals[""] = 0 // an unlabelled counter shows 0 before its first event
	}
	Default.add(name, c)
	return c
}

// Inc adds one. values are the label values, in the order NewCounter named them.
func (c *Counter) Inc(values ...string) { c.Add(1, values...) }

// Add adds v (which must not be negative).
func (c *Counter) Add(v float64, values ...string) {
	if v < 0 {
		return
	}
	k := strings.Join(values, "\x00")
	c.mu.Lock()
	c.vals[k] += v
	c.mu.Unlock()
}

// Value returns the current count for the label values.
func (c *Counter) Value(values ...string) float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.vals[strings.Join(values, "\x00")]
}

func (c *Counter) collect() []Family {
	c.mu.Lock()
	defer c.mu.Unlock()
	f := Family{Name: c.name, Help: c.help, Type: "counter"}
	keys := make([]string, 0, len(c.vals))
	for k := range c.vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		f.Samples = append(f.Samples, Sample{Labels: pairs(c.labels, k), Value: c.vals[k]})
	}
	return []Family{f}
}

func pairs(names []string, key string) []string {
	if len(names) == 0 {
		return nil
	}
	vals := strings.Split(key, "\x00")
	out := make([]string, 0, 2*len(names))
	for i, n := range names {
		v := ""
		if i < len(vals) {
			v = vals[i]
		}
		out = append(out, n, v)
	}
	return out
}

// ---------------------------------------------------------------------------
// Gauges

// GaugeFunc registers metrics read when /metrics is scraped: fn returns the
// families (any type) at that moment. key identifies the registration, so
// registering the same key again replaces it.
func GaugeFunc(key string, fn func() []Family) { Default.add(key, funcCollector(fn)) }

type funcCollector func() []Family

func (f funcCollector) collect() []Family { return f() }

// Gauge is a shorthand for a single unlabelled gauge family.
func Gauge(name, help string, v float64) Family {
	return Family{Name: name, Help: help, Type: "gauge", Samples: []Sample{{Value: v}}}
}

// ---------------------------------------------------------------------------
// Histograms

// Histogram counts observations into buckets (cumulative, as Prometheus
// expects), so a dashboard can compute percentiles.
type Histogram struct {
	name, help string
	bounds     []float64 // upper bounds, ascending; +Inf is implicit
	mu         sync.Mutex
	counts     []uint64 // per bucket, not cumulative; last is +Inf
	sum        float64
	n          uint64
}

// NewHistogram registers a histogram in Default.
func NewHistogram(name, help string, bounds ...float64) *Histogram {
	h := &Histogram{name: name, help: help, bounds: bounds, counts: make([]uint64, len(bounds)+1)}
	Default.add(name, h)
	return h
}

// Observe records one value.
func (h *Histogram) Observe(v float64) {
	i := sort.SearchFloat64s(h.bounds, v) // first bound >= v
	h.mu.Lock()
	h.counts[i]++
	h.sum += v
	h.n++
	h.mu.Unlock()
}

// Count returns how many values were observed.
func (h *Histogram) Count() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.n
}

func (h *Histogram) collect() []Family {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := Family{Name: h.name, Help: h.help, Type: "histogram"}
	var cum uint64
	for i, b := range h.bounds {
		cum += h.counts[i]
		f.Samples = append(f.Samples, Sample{Labels: []string{"__suffix", "_bucket", "le", num(b)}, Value: float64(cum)})
	}
	cum += h.counts[len(h.bounds)]
	f.Samples = append(f.Samples,
		Sample{Labels: []string{"__suffix", "_bucket", "le", "+Inf"}, Value: float64(cum)},
		Sample{Labels: []string{"__suffix", "_sum"}, Value: h.sum},
		Sample{Labels: []string{"__suffix", "_count"}, Value: float64(h.n)})
	return []Family{f}
}

// ---------------------------------------------------------------------------
// The server's own metrics. They live here, not in the packages that count
// them, so /metrics lists them in one place.

var (
	Logins = NewCounter("bogoma_logins_total",
		"Login attempts at the login gate and ships, by result (ok or rejected).", "result")
	Connections = NewCounter("bogoma_connections_total",
		"TCP connections accepted, by port kind (login or ship).", "kind")
	SessionSeconds = NewHistogram("bogoma_session_duration_seconds",
		"How long connections stayed open.", 1, 5, 30, 60, 300, 900, 1800, 3600, 7200, 14400)
	PingRTT = NewHistogram("bogoma_ping_rtt_seconds",
		"Round trip time of the server's 1D pings: send to the client's reply.",
		0.005, 0.01, 0.025, 0.05, 0.1, 0.2, 0.3, 0.5, 1, 2, 5)
	Kills = NewCounter("bogoma_enemy_kills_total",
		"Enemies killed in games, as reported by clients (6x0A).")
	Drops = NewCounter("bogoma_item_drops_total",
		"Items dropped by enemies and boxes (6x5D/6x5F), by kind (weapon, armor, mag, tool, meseta).", "kind")
	Deaths = NewCounter("bogoma_player_deaths_total",
		"Player deaths in games (6x4D).")
	Chat = NewCounter("bogoma_chat_messages_total",
		"Chat lines sent (06).")
	Games = NewCounter("bogoma_games_created_total",
		"Games created (C1).")
	ProbeRuns = NewCounter("bogoma_probe_runs_total",
		"Synthetic login probes run, by result (ok or fail).", "result")
	ProbeSeconds = NewHistogram("bogoma_probe_duration_seconds",
		"How long a synthetic probe took to log in and reach a lobby.",
		0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10)
	SpansExported = NewCounter("bogoma_trace_spans_exported_total",
		"Spans sent to the OTLP endpoint, by result (ok or error).", "result")
)
