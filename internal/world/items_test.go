package world

import (
	"strings"
	"testing"

	"bogoma/internal/gamedata"
	"bogoma/internal/mapgeo"
	"bogoma/internal/protocol"
)

func TestDropsAndPickups(t *testing.T) {
	w := New(16)
	a := newChar(t, w, "Alice")
	b := newChar(t, w, "Bob")
	res, err := w.CreateGame(a, "g", "", 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	g := res.Room
	if _, err := w.JoinGame(b, g.ID, ""); err != nil {
		t.Fatal(err)
	}
	mate := protocol.FloorItem{Data1: [12]byte{0x03, 0x00, 0x00}, ID: 0x00810001}
	cash := protocol.FloorItem{Data1: [12]byte{0x04}, ID: 0x00810002, Amount: 37}
	w.ObserveSubcommands(a, protocol.BuildDropItem(1, protocol.DropFromEnemy, 5, 10, 20, mate), nil)
	w.ObserveSubcommands(a, protocol.BuildDropItem(1, protocol.DropFromBox, 9, 30, 40, cash), nil)
	// The leader announces Bob (client 1) picking both up, then an unknown ID.
	w.ObserveSubcommands(a, protocol.BuildPickUp(1, 1, mate.ID), nil)
	w.ObserveSubcommands(a, protocol.BuildPickUp(1, 1, cash.ID), nil)
	w.ObserveSubcommands(a, protocol.BuildPickUp(1, 1, 0x1234), nil)

	d, ok := w.PlayerDetail(b.SessionID)
	if !ok || len(d.PickedUp) != 3 {
		t.Fatalf("picked up %+v", d.PickedUp)
	}
	if p := d.PickedUp[0]; p.Source != "enemy" || p.Floor != "Forest 1" || p.Item.Kind == "" {
		t.Fatalf("first pickup %+v", p)
	}
	if p := d.PickedUp[1]; p.Source != "box" || p.Amount != 37 || p.Item.Kind != "Meseta" {
		t.Fatalf("meseta pickup %+v", p)
	}
	if p := d.PickedUp[2]; p.Source != "unknown" {
		t.Fatalf("unknown pickup %+v", p)
	}
	if d, _ := w.PlayerDetail(a.SessionID); len(d.PickedUp) != 0 {
		t.Fatalf("Alice picked up %+v", d.PickedUp)
	}
	// Picked-up items leave the floor.
	w.mu.RLock()
	left := len(g.drops)
	w.mu.RUnlock()
	if left != 0 {
		t.Fatalf("%d drops still on the floor", left)
	}
	var picks int
	for _, e := range w.Snapshot().Combat {
		if e.Kind == "pickup" && e.Player == "Bob" {
			picks++
		}
	}
	if picks != 3 {
		t.Fatalf("%d pickup events, want 3", picks)
	}
	// The drop log keeps the raw bytes, newest first, marked when picked up.
	log := w.RecentDrops()
	if len(log) != 2 {
		t.Fatalf("drop log %+v", log)
	}
	if r := log[1]; r.Via != "6x5F" || r.By != "Alice" || r.Source != "enemy" || r.PickedBy != "Bob" || r.PickedAt == nil ||
		r.Raw != "030000000000000000000000"+"01008100"+"00000000" {
		t.Fatalf("monomate record %+v", r)
	}
	if r := log[0]; r.Raw != "04000000000000000000000002008100"+"25000000" || r.Amount != 37 || r.Seq != 2 {
		t.Fatalf("meseta record %+v", r)
	}
}

func TestPlayerSyncMakesFirstHitCount(t *testing.T) {
	w := New(16)
	a := newChar(t, w, "Alice")
	if _, err := w.CreateGame(a, "g", "", 0, 1); err != nil {
		t.Fatal(err)
	}
	// Alice describes herself to a newcomer with 6x70: 40 HP.
	w.ObserveSubcommands(a, protocol.BuildPlayerSync(0, 1, 2, 3, 40), nil)
	w.ObserveSubcommands(a, protocol.BuildPlayerHit(0, 31), nil)
	v := w.PlayerView(a)
	if v.Combat.DamageTaken != 9 {
		t.Fatalf("damage taken %d, want 9 (40 -> 31)", v.Combat.DamageTaken)
	}
}

// A drop no game could make is flagged, and so is an item ID the leader
// announces twice in one game (a duplicated item).
func TestCheatedDrops(t *testing.T) {
	w := New(16)
	a := newChar(t, w, "Alice")
	if _, err := w.CreateGame(a, "g", "", 0, 1); err != nil {
		t.Fatal(err)
	}
	ok := protocol.FloorItem{Data1: [12]byte{0x00, 0x01, 0x00, 3}, ID: 0x00010001}
	ground := protocol.FloorItem{Data1: [12]byte{0x00, 0x01, 0x00, 200}, ID: 0x00010002} // Saber +200
	w.ObserveSubcommands(a, protocol.BuildDropItem(1, protocol.DropFromEnemy, 1, 0, 0, ok), nil)
	w.ObserveSubcommands(a, protocol.BuildDropItem(1, protocol.DropFromEnemy, 2, 0, 0, ground), nil)
	w.ObserveSubcommands(a, protocol.BuildDropItem(1, protocol.DropFromBox, 3, 0, 0, ok), nil) // same ID again
	log := w.RecentDrops()
	if len(log) != 3 {
		t.Fatalf("drop log %+v", log)
	}
	if v := log[2].Verdict; v != "" {
		t.Errorf("clean drop: %q %+v", v, log[2].Problems)
	}
	if v := log[1].Verdict; v != "illegal" || !strings.Contains(log[1].Problems[0].Text, "+200") {
		t.Errorf("Saber +200: %q %+v", v, log[1].Problems)
	}
	if v := log[0].Verdict; v != "suspicious" || !strings.Contains(log[0].Problems[0].Text, "already dropped") {
		t.Errorf("duplicate ID: %q %+v", v, log[0].Problems)
	}
}

// Kills and enemy drops are counted per drop table (difficulty and the
// leader's Section ID) and enemy kind.
func TestDropTallies(t *testing.T) {
	w := New(16)
	a := newChar(t, w, "Alice") // Section ID 0, Viridia
	res, err := w.CreateGame(a, "g", "", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	g := res.Room
	v := g.Variations[1]
	b := &gamedata.Bestiary{Names: []string{"Unknown", "Booma", "Rag Rappy"},
		Sets: map[string][]int{gamedata.SetKey(mapgeo.Areas[1].ID, int(v[0]), int(v[1])): {1, 1, 2}}}
	w.SetBestiary(b)
	for e := 0; e < 3; e++ {
		w.ObserveSubcommands(a, protocol.BuildEnemyHit(uint16(e), 500, true), nil)
	}
	mate := protocol.FloorItem{Data1: [12]byte{0x03}, ID: 0x00010001}
	cash := protocol.FloorItem{Data1: [12]byte{0x04}, ID: 0x00010002, Amount: 9}
	w.ObserveSubcommands(a, protocol.BuildDropItem(1, protocol.DropFromEnemy, 0, 0, 0, mate), nil)
	w.ObserveSubcommands(a, protocol.BuildDropItem(1, protocol.DropFromEnemy, 2, 0, 0, cash), nil)
	w.ObserveSubcommands(a, protocol.BuildDropItem(1, protocol.DropFromBox, 0, 0, 0, protocol.FloorItem{Data1: [12]byte{0x03}, ID: 0x00010003}), nil)
	ts := w.DropTallies()
	if len(ts) != 2 {
		t.Fatalf("tallies %+v", ts)
	}
	boo, rap := ts[0], ts[1] // most kills first
	if boo.Kind != 1 || boo.Kills != 2 || boo.Drops != 1 || boo.Classes[4] != 1 || boo.Codes["030000"] != 1 || boo.Difficulty != 1 || boo.SectionID != 0 {
		t.Errorf("Booma %+v", boo)
	}
	if rap.Kind != 2 || rap.Kills != 1 || rap.Drops != 1 || rap.Classes[5] != 1 {
		t.Errorf("Rag Rappy %+v", rap)
	}
}

// A game's timeline merges its combat, drops and chat, and leaves other
// rooms' out.
func TestRoomTimeline(t *testing.T) {
	w := New(16)
	a := newChar(t, w, "Alice")
	res, err := w.CreateGame(a, "g", "", 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	b := newChar(t, w, "Bob")
	if _, err := w.CreateGame(b, "other", "", 0, 1); err != nil {
		t.Fatal(err)
	}
	w.ObserveSubcommands(a, protocol.BuildEnemyHit(0, 50, true), nil)
	w.ObserveSubcommands(a, protocol.BuildDropItem(1, protocol.DropFromEnemy, 0, 0, 0, protocol.FloorItem{Data1: [12]byte{0x03}, ID: 0x00010001}), nil)
	w.RecordChat(a, "nice")
	w.RecordChat(b, "elsewhere")
	tl := w.RoomTimeline(res.Room.ID)
	var kinds []string
	for _, e := range tl {
		kinds = append(kinds, e.Kind)
		if e.Who != "Alice" {
			t.Errorf("entry from another room: %+v", e)
		}
	}
	if strings.Join(kinds, ",") != "damage,kill,drop,chat" {
		t.Errorf("kinds %v", kinds)
	}
}
