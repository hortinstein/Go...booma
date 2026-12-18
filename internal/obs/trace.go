package obs

import (
	"bytes"
	crand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Traces follow OpenTelemetry's model: a trace is a tree of spans sharing a
// trace ID; each span has a name, a start and an end, attributes and
// timestamped events. BoGoma makes one trace per visit: the login gate
// connection is the root span, and the ship connection that follows from the
// same address is its child, so one trace shows a player's whole stay. Each
// stage of a connection (login, ship, block, lobby, game) is a child span of
// its connection, and game happenings (kills, deaths, drops) are span events.

// Attr is one span attribute.
type Attr struct {
	Key   string
	Value any // string, int, int64, uint32, float64 or bool
}

// A is shorthand for Attr{k, v}.
func A(k string, v any) Attr { return Attr{k, v} }

// SpanEvent is a timestamped note on a span.
type SpanEvent struct {
	Time  time.Time
	Name  string
	Attrs []Attr
}

// Span is one timed operation. A nil *Span is valid and ignores every call,
// so callers need not check whether tracing is on.
type Span struct {
	t      *Tracer
	mu     sync.Mutex
	trace  [16]byte
	id     [8]byte
	parent [8]byte
	name   string
	start  time.Time
	end    time.Time
	attrs  []Attr
	events []SpanEvent
	err    string
	ended  bool
}

const maxEvents = 200 // per span; a long game would otherwise grow without bound

// Tracer creates spans, keeps recent ones for the dashboard and exports
// finished ones to an OTLP endpoint.
type Tracer struct {
	// Endpoint returns the OTLP/HTTP traces URL, e.g.
	// http://localhost:4318/v1/traces; "" turns export off.
	Endpoint func() string
	Service  string

	mu       sync.Mutex
	open     map[*Span]struct{}
	done     []*Span // ring of finished spans, oldest first
	keep     int
	recall   map[string][]recalled
	queue    chan *Span
	status   ExportStatus
	client   *http.Client
	loopOnce sync.Once
}

type recalled struct {
	span  *Span
	until time.Time
}

// ExportStatus describes the OTLP exporter for the dashboard.
type ExportStatus struct {
	Endpoint  string    `json:"endpoint"`
	Exported  int       `json:"exported"`
	Dropped   int       `json:"dropped"`
	LastError string    `json:"last_error,omitempty"`
	LastTime  time.Time `json:"last_time,omitempty"`
}

// Tracing is the server's tracer.
var Tracing = NewTracer("bogoma", 4000)

// NewTracer returns a tracer keeping the last keep finished spans.
func NewTracer(service string, keep int) *Tracer {
	return &Tracer{Service: service, open: map[*Span]struct{}{}, keep: keep, recall: map[string][]recalled{},
		queue: make(chan *Span, 4096), client: &http.Client{Timeout: 10 * time.Second}}
}

func randID(b []byte) {
	crand.Read(b)
}

// Start begins a span; parent nil starts a new trace.
func (t *Tracer) Start(name string, parent *Span, attrs ...Attr) *Span {
	if t == nil {
		return nil
	}
	s := &Span{t: t, name: name, start: time.Now(), attrs: attrs}
	randID(s.id[:])
	if parent != nil {
		s.trace, s.parent = parent.trace, parent.id
	} else {
		randID(s.trace[:])
	}
	t.mu.Lock()
	t.open[s] = struct{}{}
	t.mu.Unlock()
	return s
}

// Remember queues s under key for ttl; Take hands it out once. The server
// uses the client's address, so the ship connection that follows a login
// gate connection joins its trace. Several clients behind one address each
// take the oldest waiting login, first come first served.
func (t *Tracer) Remember(key string, s *Span, ttl time.Duration) {
	if t == nil || s == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.expireLocked()
	t.recall[key] = append(t.recall[key], recalled{s, time.Now().Add(ttl)})
}

// Take returns and forgets the oldest span remembered under key, or nil.
func (t *Tracer) Take(key string) *Span {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.expireLocked()
	q := t.recall[key]
	if len(q) == 0 {
		return nil
	}
	if len(q) == 1 {
		delete(t.recall, key)
	} else {
		t.recall[key] = q[1:]
	}
	return q[0].span
}

func (t *Tracer) expireLocked() {
	now := time.Now()
	for k, q := range t.recall {
		i := 0
		for i < len(q) && now.After(q[i].until) {
			i++
		}
		if i == len(q) {
			delete(t.recall, k)
		} else {
			t.recall[k] = q[i:]
		}
	}
}

// Child starts a span under s.
func (s *Span) Child(name string, attrs ...Attr) *Span {
	if s == nil {
		return nil
	}
	return s.t.Start(name, s, attrs...)
}

// Set adds or replaces an attribute.
func (s *Span) Set(k string, v any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.attrs {
		if s.attrs[i].Key == k {
			s.attrs[i].Value = v
			return
		}
	}
	s.attrs = append(s.attrs, Attr{k, v})
}

// Event records a timestamped note.
func (s *Span) Event(name string, attrs ...Attr) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.events) < maxEvents {
		s.events = append(s.events, SpanEvent{time.Now(), name, attrs})
	}
}

// Fail marks the span as an error.
func (s *Span) Fail(msg string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.err = msg
	s.mu.Unlock()
}

// End finishes the span (a second End does nothing).
func (s *Span) End() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	s.ended, s.end = true, time.Now()
	s.mu.Unlock()
	t := s.t
	t.mu.Lock()
	delete(t.open, s)
	t.done = append(t.done, s)
	if len(t.done) > t.keep {
		t.done = append(t.done[:0:0], t.done[len(t.done)-t.keep:]...)
	}
	t.mu.Unlock()
	if t.Endpoint != nil && t.Endpoint() != "" {
		t.loopOnce.Do(func() { go t.exportLoop() })
		select {
		case t.queue <- s:
		default:
			t.mu.Lock()
			t.status.Dropped++
			t.mu.Unlock()
		}
	}
}

// TraceID returns the span's trace ID in hex ("" for nil).
func (s *Span) TraceID() string {
	if s == nil {
		return ""
	}
	return hex.EncodeToString(s.trace[:])
}

// ---------------------------------------------------------------------------
// The dashboard's view

// SpanView is a span as the dashboard draws it: times are milliseconds from
// the trace's start.
type SpanView struct {
	ID      string          `json:"id"`
	Parent  string          `json:"parent,omitempty"`
	Name    string          `json:"name"`
	StartMs float64         `json:"start_ms"`
	DurMs   float64         `json:"dur_ms"`
	Open    bool            `json:"open,omitempty"`
	Err     string          `json:"error,omitempty"`
	Attrs   map[string]any  `json:"attrs,omitempty"`
	Events  []SpanEventView `json:"events,omitempty"`
	start   time.Time
}

// SpanEventView is a span event for the dashboard.
type SpanEventView struct {
	AtMs  float64        `json:"at_ms"`
	Name  string         `json:"name"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

// TraceView is one trace.
type TraceView struct {
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	Start  time.Time  `json:"start"`
	DurMs  float64    `json:"dur_ms"`
	Open   bool       `json:"open"`
	Err    bool       `json:"error"`
	Spans  []SpanView `json:"spans"`
	Player string     `json:"player,omitempty"`
}

// Recent returns up to n traces, newest first.
func (t *Tracer) Recent(n int) []TraceView {
	now := time.Now()
	t.mu.Lock()
	all := make([]*Span, 0, len(t.done)+len(t.open))
	all = append(all, t.done...)
	for s := range t.open {
		all = append(all, s)
	}
	t.mu.Unlock()
	groups := map[[16]byte][]*Span{}
	for _, s := range all {
		groups[s.trace] = append(groups[s.trace], s)
	}
	out := make([]TraceView, 0, len(groups))
	for id, spans := range groups {
		tv := TraceView{ID: hex.EncodeToString(id[:])}
		first, last := now, time.Time{}
		for _, s := range spans {
			s.mu.Lock()
			if s.start.Before(first) {
				first = s.start
			}
			end := s.end
			if !s.ended {
				end, tv.Open = now, true
			}
			if end.After(last) {
				last = end
			}
			s.mu.Unlock()
		}
		tv.Start, tv.DurMs = first, ms(last.Sub(first))
		for _, s := range spans {
			s.mu.Lock()
			v := SpanView{ID: hex.EncodeToString(s.id[:]), Name: s.name, StartMs: ms(s.start.Sub(first)), Err: s.err, start: s.start}
			if s.parent != ([8]byte{}) {
				v.Parent = hex.EncodeToString(s.parent[:])
			}
			end := s.end
			if !s.ended {
				end, v.Open = now, true
			}
			v.DurMs = ms(end.Sub(s.start))
			if len(s.attrs) > 0 {
				v.Attrs = map[string]any{}
				for _, a := range s.attrs {
					v.Attrs[a.Key] = a.Value
					if a.Key == "player.name" && tv.Player == "" {
						tv.Player, _ = a.Value.(string)
					}
				}
			}
			for _, e := range s.events {
				ev := SpanEventView{AtMs: ms(e.Time.Sub(first)), Name: e.Name}
				if len(e.Attrs) > 0 {
					ev.Attrs = map[string]any{}
					for _, a := range e.Attrs {
						ev.Attrs[a.Key] = a.Value
					}
				}
				v.Events = append(v.Events, ev)
			}
			if s.err != "" {
				tv.Err = true
			}
			if v.Parent == "" || tv.Name == "" {
				tv.Name = s.name
			}
			s.mu.Unlock()
			tv.Spans = append(tv.Spans, v)
		}
		sort.Slice(tv.Spans, func(i, j int) bool { return tv.Spans[i].start.Before(tv.Spans[j].start) })
		// The root is the earliest span without a parent in this trace.
		for _, v := range tv.Spans {
			if v.Parent == "" {
				tv.Name = v.Name
				break
			}
		}
		out = append(out, tv)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.After(out[j].Start) })
	if len(out) > n {
		out = out[:n]
	}
	return out
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// Status reports the exporter's state.
func (t *Tracer) Status() ExportStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.status
	if t.Endpoint != nil {
		s.Endpoint = t.Endpoint()
	}
	return s
}

// ---------------------------------------------------------------------------
// OTLP/HTTP JSON export

func (t *Tracer) exportLoop() {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	var batch []*Span
	flush := func() {
		if len(batch) == 0 {
			return
		}
		url := t.Endpoint()
		var err error
		if url != "" {
			err = t.post(url, batch)
		}
		t.mu.Lock()
		if url != "" {
			t.status.LastTime = time.Now()
			if err != nil {
				t.status.LastError = err.Error()
				SpansExported.Add(float64(len(batch)), "error")
			} else {
				t.status.LastError = ""
				t.status.Exported += len(batch)
				SpansExported.Add(float64(len(batch)), "ok")
			}
		}
		t.mu.Unlock()
		batch = batch[:0]
	}
	for {
		select {
		case s := <-t.queue:
			batch = append(batch, s)
			if len(batch) >= 256 {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}

func (t *Tracer) post(url string, spans []*Span) error {
	body, err := json.Marshal(OTLP(t.Service, spans))
	if err != nil {
		return err
	}
	resp, err := t.client.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	return nil
}

type otlpValue map[string]any
type otlpAttr struct {
	Key   string    `json:"key"`
	Value otlpValue `json:"value"`
}

func otlpAttrs(attrs []Attr) []otlpAttr {
	out := make([]otlpAttr, 0, len(attrs))
	for _, a := range attrs {
		var v otlpValue
		switch x := a.Value.(type) {
		case bool:
			v = otlpValue{"boolValue": x}
		case int:
			v = otlpValue{"intValue": strconv.Itoa(x)}
		case int64:
			v = otlpValue{"intValue": strconv.FormatInt(x, 10)}
		case uint32:
			v = otlpValue{"intValue": strconv.FormatUint(uint64(x), 10)}
		case float64:
			v = otlpValue{"doubleValue": x}
		default:
			v = otlpValue{"stringValue": fmt.Sprint(x)}
		}
		out = append(out, otlpAttr{a.Key, v})
	}
	return out
}

func nanos(t time.Time) string { return strconv.FormatInt(t.UnixNano(), 10) }

// OTLP builds the OTLP/HTTP JSON request body for spans (exported for tests
// and for anyone wanting to see the wire format).
func OTLP(service string, spans []*Span) map[string]any {
	list := make([]map[string]any, 0, len(spans))
	for _, s := range spans {
		s.mu.Lock()
		m := map[string]any{
			"traceId": hex.EncodeToString(s.trace[:]), "spanId": hex.EncodeToString(s.id[:]),
			"name": s.name, "kind": 2, // SPAN_KIND_SERVER
			"startTimeUnixNano": nanos(s.start), "endTimeUnixNano": nanos(s.end),
			"attributes": otlpAttrs(s.attrs),
		}
		if s.parent != ([8]byte{}) {
			m["parentSpanId"] = hex.EncodeToString(s.parent[:])
		}
		if len(s.events) > 0 {
			evs := make([]map[string]any, 0, len(s.events))
			for _, e := range s.events {
				evs = append(evs, map[string]any{"timeUnixNano": nanos(e.Time), "name": e.Name, "attributes": otlpAttrs(e.Attrs)})
			}
			m["events"] = evs
		}
		if s.err != "" {
			m["status"] = map[string]any{"code": 2, "message": s.err} // STATUS_CODE_ERROR
		}
		s.mu.Unlock()
		list = append(list, m)
	}
	return map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   map[string]any{"attributes": otlpAttrs([]Attr{{"service.name", service}})},
		"scopeSpans": []any{map[string]any{"scope": map[string]any{"name": "bogoma"}, "spans": list}},
	}}}
}
