package world

import (
	"strings"
	"testing"
	"time"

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

// A jump across the floor and running far faster than anyone can are
// flagged; floor changes and ordinary running are not.
func TestMovementCheck(t *testing.T) {
	now := time.Unix(1000, 0)
	checkNow = func() time.Time { return now }
	defer func() { checkNow = time.Now }()
	w := New(16)
	a := newChar(t, w, "Alice")
	if _, err := w.CreateGame(a, "g", "", 0, 1); err != nil {
		t.Fatal(err)
	}
	send := func(b []byte, dt time.Duration) { now = now.Add(dt); w.ObserveSubcommands(a, b, nil) }
	send(protocol.BuildSetPosition(0, 1, 0, 0, 0), 0)
	for i := 1; i <= 10; i++ { // 25 units/s: normal running
		send(protocol.BuildRun(0, float32(5*i), 0), 200*time.Millisecond)
	}
	send(protocol.BuildFloorChange(0, 2), time.Second)
	send(protocol.BuildSetPosition(0, 2, 900, 0, 900), 0) // new floor: no jump
	if fl := w.Flags(); len(fl) != 0 {
		t.Fatalf("normal play flagged: %+v", fl)
	}
	send(protocol.BuildRun(0, 900, 300), 100*time.Millisecond) // 600 units at once
	send(protocol.BuildRun(0, 900, 290), 100*time.Millisecond)
	for i := 1; i <= 8; i++ { // 150 units/s
		send(protocol.BuildRun(0, 900, float32(290-30*i)), 200*time.Millisecond)
	}
	fl := w.Flags()
	if len(fl) != 2 || fl[0].Check != "movement" || fl[0].Severity != 2 || !strings.Contains(fl[0].Detail, "jumped 600") {
		t.Fatalf("flags %+v", fl)
	}
	if fl[1].Severity != 1 || !strings.Contains(fl[1].Detail, "units/s") {
		t.Errorf("speed %+v", fl[1])
	}
	// The same burst again within 30 seconds isn't flagged twice.
	send(protocol.BuildRun(0, 100, 100), 100*time.Millisecond)
	if n := len(w.Flags()); n != 2 {
		t.Errorf("%d flags after a second jump", n)
	}
}

// Each session's flags become one score: strong flags count for more, and
// many weak ones add up without reaching 100.
func TestRisk(t *testing.T) {
	w := New(16)
	a, b := newChar(t, w, "Alice"), newChar(t, w, "Bob")
	w.mu.Lock()
	w.flagLocked(a, Flag{Check: "damage", Severity: 3, Detail: "one-shot"})
	for i := 0; i < 3; i++ {
		w.flagLocked(b, Flag{Check: "movement", Severity: 1, Detail: "fast"})
	}
	w.flagLocked(b, Flag{Check: "item", Severity: 2, Detail: "Saber +99"})
	w.mu.Unlock()
	rs := w.Risk()
	if len(rs) != 2 {
		t.Fatalf("risk %+v", rs)
	}
	// Bob: 1 - 0.75 * 0.92^3 = 41.6%; Alice: 50%.
	if rs[0].Player != "Alice" || rs[0].Score != 50 || !rs[0].Online {
		t.Errorf("Alice %+v", rs[0])
	}
	bob := rs[1]
	if bob.Score != 42 || bob.Flags != 4 || len(bob.Reasons) != 2 || bob.Reasons[0].Check != "item" || bob.Reasons[1].Count != 3 {
		t.Errorf("Bob %+v", bob)
	}
	if bob.Reasons[0].Points != 25 || bob.Reasons[1].Points != 17 {
		t.Errorf("points %+v", bob.Reasons)
	}
}

// A cheated item is a flag too, so it counts towards the risk score.
func TestItemFlag(t *testing.T) {
	w := New(16)
	a := newChar(t, w, "Alice")
	if _, err := w.CreateGame(a, "g", "", 0, 1); err != nil {
		t.Fatal(err)
	}
	mate := protocol.FloorItem{Data1: [12]byte{0x03}, ID: 0x00010001}
	w.ObserveSubcommands(a, protocol.BuildDropItem(1, protocol.DropFromEnemy, 0, 0, 0, mate), nil)
	w.ObserveSubcommands(a, protocol.BuildDropItem(1, protocol.DropFromEnemy, 1, 0, 0, mate), nil)
	fl := w.Flags()
	if len(fl) != 1 || fl[0].Check != "item" || fl[0].Severity != 2 || !strings.Contains(fl[0].Detail, "already dropped") {
		t.Errorf("flags %+v", fl)
	}
}
