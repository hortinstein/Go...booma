package jev

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func field(now time.Time) Inputs {
	hp := 180
	return Inputs{Session: 3, Name: "Nova", Class: "HUmar", Level: 5, Floor: "Forest 1", Field: true, X: 0, Z: 0, HP: &hp,
		Now: now, Joined: now.Add(-5 * time.Minute), FloorSince: now.Add(-time.Minute),
		Enemies: []Enemy{
			{Index: 40, Name: "Booma", Section: 2, Wave: 1, X: 50, Z: 0},
			{Index: 41, Name: "Booma", Section: 2, Wave: 1, X: 60, Z: 20, Damage: 30},
			{Index: 42, Name: "Rag Rappy", Section: 5, Wave: 1, X: 900, Z: 0},
			{Index: 43, Name: "Booma", Section: 2, Wave: 1, X: 10, Z: 10, Dead: true},
		}}
}

func keys(c Context) string {
	var k []string
	for _, o := range c.Options {
		k = append(k, o.Key)
	}
	return strings.Join(k, ",")
}

func TestBuild(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	in := field(now)
	c := Build(in)
	if !c.Playable {
		t.Fatalf("not playable: %s", c.Why)
	}
	if got := keys(c); got != "fight_nearest,finish_hurt,back_off,hold,none_good" {
		t.Errorf("options %s", got)
	}
	o := c.Options[0]
	if o.Action.Kind != "fight" || o.Action.Target != 40 || !strings.Contains(o.Description, "Walk 50 units") || !strings.Contains(o.Description, "one of the 3 enemies left") {
		t.Errorf("fight_nearest: %+v", o)
	}
	if c.State.FloorProgress["left"] != 3 || c.State.FloorProgress["defeated"] != 1 || len(c.State.Threats) != 2 || c.State.Threats[0].Direction != "east" {
		t.Errorf("state: %+v", c.State)
	}
	q := c.Question()
	if q.Type != "choice" || len(q.Criteria) != len(c.Options) {
		t.Errorf("question: %+v", q)
	}

	// Facts change when an enemy dies; not when the character merely moves a little.
	in2 := field(now)
	in2.X = 2
	if Build(in2).Facts != c.Facts {
		t.Error("facts changed on a small move")
	}
	in2.Enemies[0].Dead = true
	if Build(in2).Facts == c.Facts {
		t.Error("facts unchanged after a kill")
	}

	// Nothing near: advance toward the nearest group.
	far := field(now)
	far.Enemies = far.Enemies[2:3]
	if got := keys(Build(far)); got != "advance,hold,none_good" {
		t.Errorf("far options %s", got)
	}

	// Behind a wall: the nearest in a straight line is a long walk, and one
	// has no route at all. Targets go by the walk; progress still counts all.
	walled := field(now)
	walled.Enemies[0].Route = 1200
	walled.Enemies[1].Unreachable = true
	wc := Build(walled)
	if o := wc.Options[0]; o.Key != "advance" || o.Action.X != 900 || !strings.Contains(o.Description, "Rag Rappy") {
		t.Errorf("walled: first option %+v", o)
	}
	if wc.State.FloorProgress["left"] != 3 || wc.State.FloorProgress["noRouteYet"] != 1 {
		t.Errorf("walled progress %+v", wc.State.FloorProgress)
	}

	// A later wave is not a target until its section's earlier wave is gone.
	waves := field(now)
	waves.Enemies = append(waves.Enemies, Enemy{Index: 44, Name: "Savage Wolf", Section: 2, Wave: 4, X: 5, Z: 0})
	wv := Build(waves)
	if wv.Options[0].Action.Target != 40 || wv.State.FloorProgress["comingLater"] != 1 || wv.State.FloorProgress["left"] != 4 {
		t.Errorf("waves: %+v %+v", wv.Options[0], wv.State.FloorProgress)
	}

	// Everything behind locked doors: a console in reach becomes open_door.
	locked := field(now)
	for i := range locked.Enemies {
		locked.Enemies[i].Unreachable = true
	}
	locked.Console = &Console{Flag: 6, X: 30, Z: 40, Route: 50, DoorX: 0, DoorZ: 100}
	lc := Build(locked)
	if o := lc.Options[0]; o.Key != "open_door" || o.Action.Kind != "use" || o.Action.Target != 6 || !strings.Contains(o.Description, "press A") {
		t.Errorf("locked: first option %+v", o)
	}
	if lc.Facts == Build(func() Inputs { l := locked; l.Console = nil; return l }()).Facts {
		t.Error("facts don't change when the console on offer does")
	}

	// Hurt with a Monomate: heal is offered, and HP reads against the max.
	hurt := field(now)
	low := 10
	hurt.HP, hurt.MaxHP, hurt.Items = &low, 40, map[string]int{"Monomate": 4}
	hc := Build(hurt)
	if !strings.Contains(keys(hc), "heal") || hc.State.Health["hp"] != "10 of about 40 (25%)" {
		t.Errorf("hurt: options %s, hp %v", keys(hc), hc.State.Health["hp"])
	}
	full := 40
	hurt.HP = &full
	if strings.Contains(keys(Build(hurt)), "heal") {
		t.Error("heal offered at full HP")
	}

	city := field(now)
	city.Field, city.Floor = false, "Pioneer 2"
	if c := Build(city); c.Playable || !strings.Contains(c.Why, "Pioneer 2") {
		t.Errorf("city: %+v", c)
	}
	unknown := field(now)
	unknown.Enemies, unknown.PlacedNote = nil, "no disc data"
	if c := Build(unknown); c.Playable || !strings.Contains(c.Why, "no disc data") {
		t.Errorf("unknown placements: %+v", c)
	}
}

func TestStandInAndDistribution(t *testing.T) {
	c := Build(field(time.Now()))
	r, _ := StandIn{Priors: c.Priors()}.Decide(context.Background(), c.Request())
	if r.Answers["next"].Choice != "fight_nearest" {
		t.Errorf("stand-in picked %+v", r.Answers["next"])
	}
	fixed := PickByDistribution(Response{Answers: map[string]Answer{"q": {Choice: "a", Probabilities: map[string]float64{"a": 0.26, "b": 0.27}}}})
	if fixed.Answers["q"].Choice != "b" {
		t.Errorf("pick by distribution: %+v", fixed)
	}
}

func TestClient(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path != "/v1/systemone" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("request %s auth %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		var req Request
		json.NewDecoder(r.Body).Decode(&req)
		if req.Model != "jev-test" || req.Questions["next"].Type != "choice" || req.State == nil {
			t.Errorf("body %+v", req)
		}
		json.NewEncoder(w).Encode(map[string]any{"answers": map[string]any{"next": map[string]any{"choice": "hold",
			"probabilities": map[string]float64{"hold": 0.6, "fight_nearest": 0.4}}}, "usage": map[string]int{"input_tokens": 812}})
	}))
	defer srv.Close()
	t.Setenv("TYPESAFE_API_KEY", "test-key")
	t.Setenv("TYPESAFE_BASE_URL", srv.URL)
	t.Setenv("TYPESAFE_DEFAULT_MODEL", "jev-test")
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Decide(context.Background(), Build(field(time.Now())).Request())
	if err != nil {
		t.Fatal(err)
	}
	if r.Answers["next"].Choice != "hold" || r.InputTokens() != 812 || calls.Load() != 2 {
		t.Errorf("answer %+v tokens %d calls %d", r.Answers, r.InputTokens(), calls.Load())
	}
	t.Setenv("TYPESAFE_API_KEY", "")
	if _, err := NewClient(); err == nil {
		t.Error("client without a key")
	}
}

func TestCost(t *testing.T) {
	req := Build(field(time.Now())).Request()
	n := EstimateTokens(req)
	if n < 300 || n > 3000 {
		t.Errorf("estimated %d tokens", n)
	}
	if got := Cost(1_000_000, DefaultPricePerMTok); got != DefaultPricePerMTok {
		t.Errorf("cost %v", got)
	}
}
