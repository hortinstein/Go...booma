package world

import (
	"fmt"
	"testing"

	"bogoma/internal/protocol"
)

// A room remembers where its players walked on each floor (thinned) and
// where combat happened, and serves it incrementally.
func TestRoomDetailTracksAndEvents(t *testing.T) {
	w := New(16)
	a := newChar(t, w, "Alice")
	g, err := w.CreateGame(a, "g", "", 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	obs := func(sub []byte) { w.ObserveSubcommands(a, sub, nil) }
	obs(protocol.BuildSetPosition(0, 1, 10, 0, 20))
	obs(protocol.BuildSetPosition(0, 1, 11, 0, 20)) // < trackMinMove: thinned out
	obs(protocol.BuildSetPosition(0, 1, 40, 0, 60))
	obs(protocol.BuildEnemyHit(7, 50, true))
	obs(protocol.BuildPlayerDied(0))
	obs(protocol.BuildSetPosition(0, 2, -5, 0, -5)) // next floor

	d, ok := w.RoomDetail(g.Room.ID, 0)
	if !ok {
		t.Fatal("room not found")
	}
	if len(d.Members) != 1 || d.Members[0].Name != "Alice" || d.Members[0].Floor != 2 {
		t.Fatalf("members %+v", d.Members)
	}
	if len(d.Floors) != 2 || d.Floors[0].Floor != 1 || d.Floors[1].Floor != 2 {
		t.Fatalf("floors %+v", d.Floors)
	}
	f1 := d.Floors[0]
	if len(f1.Points) != 2 || f1.Points[1].X != 40 || f1.Points[1].Z != 60 {
		t.Fatalf("floor 1 points %+v", f1.Points)
	}
	kinds := map[string]MapEvent{}
	for _, e := range f1.Events {
		kinds[e.Kind] = e
	}
	if k, ok := kinds["kill"]; !ok || k.X != 40 || k.Z != 60 || k.Enemy != 7 {
		t.Fatalf("kill not placed at the attacker: %+v", f1.Events)
	}
	if _, ok := kinds["death"]; !ok {
		t.Fatalf("death missing: %+v", f1.Events)
	}
	if len(d.Enemies) != 1 || !d.Enemies[0].Dead || d.Enemies[0].Damage != 50 {
		t.Fatalf("enemies %+v", d.Enemies)
	}
	if d.Totals.Kills != 1 || d.Totals.Deaths != 1 {
		t.Fatalf("totals %+v", d.Totals)
	}

	// Incremental: nothing new since the returned clock.
	again, _ := w.RoomDetail(g.Room.ID, d.Clock)
	for _, f := range again.Floors {
		if len(f.Points)+len(f.Events) != 0 {
			t.Fatalf("since=%d still returned %+v", d.Clock, f)
		}
	}
	if _, ok := w.RoomDetail(999999, 0); ok {
		t.Fatal("unknown room found")
	}
}

func TestRandomVariations(t *testing.T) {
	seen := map[[2]int]map[[2]uint32]bool{}
	for seed := uint32(0); seed < 400; seed++ {
		v := RandomVariations(seed)
		if v != RandomVariations(seed) {
			t.Fatal("not deterministic")
		}
		for floor, fv := range v {
			lim := [2]uint32{1, 1}
			switch {
			case floor == 1 || floor == 2:
				lim = [2]uint32{1, 5}
			case floor >= 3 && floor <= 10:
				lim = [2]uint32{3, 2}
			}
			if fv[0] >= lim[0] || fv[1] >= lim[1] {
				t.Fatalf("seed %d floor %d: %v outside %v", seed, floor, fv, lim)
			}
			k := [2]int{floor, 0}
			if seen[k] == nil {
				seen[k] = map[[2]uint32]bool{}
			}
			seen[k][fv] = true
		}
	}
	if len(seen[[2]int{1, 0}]) != 5 || len(seen[[2]int{3, 0}]) != 6 || len(seen[[2]int{0, 0}]) != 1 {
		t.Fatalf("coverage: forest %d cave %d p2 %d", len(seen[[2]int{1, 0}]), len(seen[[2]int{3, 0}]), len(seen[[2]int{0, 0}]))
	}
}

func TestRoomDetailLayouts(t *testing.T) {
	w := New(16)
	a := newChar(t, w, "Alice")
	g, err := w.CreateGame(a, "g", "", 0, 7)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := w.RoomDetail(g.Room.ID, 0)
	if len(d.Layouts) != 15 {
		t.Fatalf("layouts %+v", d.Layouts)
	}
	want := RandomVariations(7)[3]
	c1 := d.Layouts[3]
	if c1.Name != "Cave 1" || c1.Layout != int(want[0]) || c1.Key != fmt.Sprintf("03-%02X", want[0]) || c1.Scene != fmt.Sprintf("MAP_CAVE01_%02d", want[0]) {
		t.Fatalf("cave 1 %+v want %v", c1, want)
	}
	w.SetQuest(a, "q")
	d, _ = w.RoomDetail(g.Room.ID, 0)
	if !d.Layouts[3].Quest || d.Layouts[3].Key != "03-00" {
		t.Fatalf("quest layout %+v", d.Layouts[3])
	}
}
