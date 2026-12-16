package dashboard

import (
	"math"
	"testing"
	"time"

	"bogoma/internal/jev"
)

func TestJevStatsTiers(t *testing.T) {
	now := time.Now()
	list := []jev.Decision{
		{Time: now.Add(-3 * time.Minute), By: "claude", Mode: "goal", Choice: "advance", Taken: "advance", Asked: "start", Why: "nothing near", LatencyMs: 6000, CostUSD: 0.03},
		{Time: now.Add(-2 * time.Minute), By: "pilot", Mode: "pilot", Choice: "advance", Taken: "advance", Outcome: "stalled"},
		{Time: now.Add(-110 * time.Second), By: "pilot", Mode: "pilot", Choice: "advance", Taken: "advance", Outcome: "gave up walking"},
		{Time: now.Add(-100 * time.Second), By: "claude", Mode: "goal", Choice: "open_door", Taken: "open_door", Asked: "stuck: advance failed 2 times in a row", Why: "a locked door", LatencyMs: 8000, CostUSD: 0.04},
		{Time: now.Add(-time.Minute), By: "jev", Mode: "fight", Choice: "attack", Taken: "attack", Probabilities: map[string]float64{"attack": 0.6}, LatencyMs: 60, CostUSD: 0.00004},
	}
	s := buildJevStats(list, now)
	tr := s.Tiers
	if tr.ClaudeCalls != 2 || tr.PilotRuns != 2 || tr.PilotFails != 2 {
		t.Fatalf("tiers %+v", tr)
	}
	if tr.Goal != "open_door" || tr.GoalWhy != "a locked door" || tr.Asked["start"] != 1 || tr.Asked["stuck"] != 1 {
		t.Errorf("goal %+v", tr)
	}
	if tr.ClaudeP50 != 8000 || tr.ClaudeUSD < 0.069 {
		t.Errorf("claude %+v", tr)
	}
	if s.Latency["p50"] != 60 {
		t.Errorf("Jev latency %v (Claude's calls must not count)", s.Latency)
	}
	if s.Choices["pilot"] != nil {
		t.Error("pilot runs counted as choices")
	}
}

func TestFenceLine(t *testing.T) {
	// Unturned, size 0: along x, 40 units long, centred.
	pts := fenceLine(100, 50, 0, 0)
	if len(pts) < 5 || pts[0][0] != 80 || pts[0][1] != 50 || pts[len(pts)-1][0] != 120 {
		t.Errorf("unturned %v", pts)
	}
	// A quarter turn: along z.
	for _, p := range fenceLine(0, 0, math.Pi/2, 2) {
		if math.Abs(p[0]) > 1e-9 {
			t.Fatalf("quarter turn left the z axis: %v", p)
		}
	}
}
