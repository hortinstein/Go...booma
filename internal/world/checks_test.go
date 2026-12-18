package world

import (
	"strings"
	"testing"

	"bogoma/internal/gamedata"
	"bogoma/internal/mapgeo"
	"bogoma/internal/protocol"
)

// A kill reported well short of the enemy's HP is flagged, and so is an
// enemy still alive after far more damage than its HP.
func TestDamageCheck(t *testing.T) {
	w := New(16)
	a := newChar(t, w, "Alice")
	res, err := w.CreateGame(a, "g", "", 1, 1) // Hard
	if err != nil {
		t.Fatal(err)
	}
	v := res.Room.Variations[1]
	w.SetBestiary(&gamedata.Bestiary{Names: []string{"Unknown", "Booma"},
		Sets: map[string][]int{gamedata.SetKey(mapgeo.Areas[1].ID, int(v[0]), int(v[1])): {1, 1, 1, 1}}})
	var st [4]gamedata.EnemyStats
	st[1].HP = 400
	w.SetEnemyStats(&gamedata.EnemyStatsFile{Stats: map[int][4]gamedata.EnemyStats{1: st}})

	hit := func(e, total uint16, dead bool) { w.ObserveSubcommands(a, protocol.BuildEnemyHit(e, total, dead), nil) }
	hit(0, 200, false)
	hit(0, 400, true) // a fair kill
	hit(1, 300, true) // 75% of HP
	hit(2, 50, true)  // one-shot
	hit(3, 500, false)
	hit(3, 650, false) // past 150% and alive
	hit(3, 700, false) // flagged once only
	hit(2, 60, true)   // already dead: ignored

	fl := w.Flags()
	if len(fl) != 3 {
		t.Fatalf("flags %+v", fl)
	}
	if fl[0].Severity != 2 || !strings.Contains(fl[0].Detail, "Booma #1") || fl[0].Player != "Alice" || fl[0].Innocent == "" {
		t.Errorf("75%% kill %+v", fl[0])
	}
	if fl[1].Severity != 3 || !strings.Contains(fl[1].Detail, "50 damage") {
		t.Errorf("one-shot %+v", fl[1])
	}
	if fl[2].Severity != 1 || !strings.Contains(fl[2].Detail, "still alive") {
		t.Errorf("tank %+v", fl[2])
	}

	// Without disc stats there is nothing to compare with.
	w2 := New(16)
	b := newChar(t, w2, "Bob")
	if _, err := w2.CreateGame(b, "g", "", 1, 1); err != nil {
		t.Fatal(err)
	}
	w2.ObserveSubcommands(b, protocol.BuildEnemyHit(0, 1, true), nil)
	if len(w2.Flags()) != 0 {
		t.Error("flagged without stats")
	}
}
