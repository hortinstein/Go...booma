package world

import (
	"math"
	"time"

	"bogoma/internal/obs"
)

// Connection quality. The server pings every client (1D) on a timer and the
// client answers with 1D; the time between the two is the round trip time
// (RTT). Jitter is how much consecutive RTTs differ, smoothed the way RTP
// does it (RFC 3550 section 6.4.1): J += (|D| - J) / 16. High jitter shows as
// rubber-banding even when the average RTT looks fine.

// NetStats is a connection's measured quality.
type NetStats struct {
	RTTMs    float64   `json:"rtt_ms"`    // the last round trip
	AvgMs    float64   `json:"avg_ms"`    // smoothed like TCP's SRTT (RFC 6298): avg += (rtt - avg) / 8
	JitterMs float64   `json:"jitter_ms"` // RFC 3550 interarrival jitter, applied to RTTs
	MinMs    float64   `json:"min_ms"`
	MaxMs    float64   `json:"max_ms"`
	Sent     int       `json:"sent"`
	Answered int       `json:"answered"`
	LossPct  float64   `json:"loss_pct"` // pings never answered (the one in flight excepted)
	History  []float64 `json:"history"`  // the last RTTs, oldest first

	pingAt time.Time
}

const netHistory = 40

// PingSent notes that the server sent p a 1D ping.
func (w *World) PingSent(p *Player) {
	w.mu.Lock()
	defer w.mu.Unlock()
	p.Net.Sent++
	p.Net.pingAt = time.Now()
	p.Net.loss()
}

// PingAnswered handles a 1D from p: if it answers our ping, it updates the
// RTT figures and returns the round trip.
func (w *World) PingAnswered(p *Player) (time.Duration, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := &p.Net
	if n.pingAt.IsZero() {
		return 0, false // the client pinged on its own
	}
	d := time.Since(n.pingAt)
	n.pingAt = time.Time{}
	n.Answered++
	rtt := float64(d.Microseconds()) / 1000
	if n.Answered == 1 {
		n.AvgMs, n.MinMs, n.MaxMs = rtt, rtt, rtt
	} else {
		n.JitterMs += (math.Abs(rtt-n.RTTMs) - n.JitterMs) / 16
		n.AvgMs += (rtt - n.AvgMs) / 8
		n.MinMs, n.MaxMs = math.Min(n.MinMs, rtt), math.Max(n.MaxMs, rtt)
	}
	n.RTTMs = rtt
	n.History = append(n.History, round1(rtt))
	if len(n.History) > netHistory {
		n.History = n.History[len(n.History)-netHistory:]
	}
	n.loss()
	obs.PingRTT.Observe(d.Seconds())
	return d, true
}

func (n *NetStats) loss() {
	missing := n.Sent - n.Answered
	if !n.pingAt.IsZero() {
		missing-- // still in flight
	}
	if n.Sent > 0 && missing > 0 {
		n.LossPct = round1(100 * float64(missing) / float64(n.Sent))
	} else {
		n.LossPct = 0
	}
}

func (n NetStats) view() *NetStats {
	if n.Answered == 0 && n.Sent == 0 {
		return nil
	}
	n.RTTMs, n.AvgMs, n.JitterMs = round1(n.RTTMs), round1(n.AvgMs), round1(n.JitterMs)
	n.MinMs, n.MaxMs = round1(n.MinMs), round1(n.MaxMs)
	n.History = append([]float64(nil), n.History...)
	return &n
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// ---------------------------------------------------------------------------
// Tracing (see internal/obs/trace.go): the server starts a span per
// connection; the world adds a child span per stage and events for what
// happens in games.

// SetTrace attaches a connection's root span to p.
func (w *World) SetTrace(p *Player, s *obs.Span) {
	w.mu.Lock()
	p.span = s
	w.mu.Unlock()
}

// Span returns p's connection span (nil without one).
func (w *World) Span(p *Player) *obs.Span {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return p.span
}

// phaseLocked starts a new stage span under p's connection, ending the last.
// room is the lobby or game it is in (0: not known here, as in SetStage); a
// move to another room of the same kind is a new span, but a span started
// without a room is kept and given the room's attributes.
func (w *World) phaseLocked(p *Player, name string, room uint32, attrs ...obs.Attr) {
	if p.span == nil {
		return
	}
	if p.phase != nil && p.phaseName == name && (room == 0 || p.phaseRoom == 0 || p.phaseRoom == room) {
		for _, a := range attrs {
			p.phase.Set(a.Key, a.Value)
		}
		if room != 0 {
			p.phaseRoom = room
		}
		return
	}
	p.phase.End()
	p.phase, p.phaseName, p.phaseRoom = p.span.Child(name, attrs...), name, room
}

// eventLocked notes something on p's current stage span.
func (w *World) eventLocked(p *Player, name string, attrs ...obs.Attr) {
	if p.phase != nil {
		p.phase.Event(name, attrs...)
	} else {
		p.span.Event(name, attrs...)
	}
}

func difficultyName(d byte) string {
	if int(d) < len(difficultyNames) {
		return difficultyNames[d]
	}
	return "?"
}
