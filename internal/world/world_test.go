package world

import (
	"testing"

	"bogoma/internal/protocol"
)

type nopSender struct{}

func (nopSender) Send(cmd, flag byte, payload []byte) error { return nil }

func newChar(t *testing.T, w *World, name string) *Player {
	t.Helper()
	p := w.AddPlayer("127.0.0.1:1", nopSender{})
	c, err := protocol.ParseCharacter(protocol.NewCharacterRaw(name, 0, 0, 5, 100))
	if err != nil {
		t.Fatal(err)
	}
	w.SetCharacter(p, c)
	return p
}

func TestEnemyDamageIsDiffedAndKillsCountedOnce(t *testing.T) {
	w := New(16)
	a := newChar(t, w, "Alice")
	if _, err := w.CreateGame(a, "g", "", 0, 1); err != nil {
		t.Fatal(err)
	}
	// Cumulative totals 30, 70, 120 (dead), then a duplicate "dead" report.
	for _, sub := range [][]byte{
		protocol.BuildEnemyHit(3, 30, false),
		protocol.BuildEnemyHit(3, 70, false),
		protocol.BuildEnemyHit(3, 120, true),
		protocol.BuildEnemyHit(3, 120, true),
		protocol.BuildPlayerHit(0, 100),
		protocol.BuildPlayerHit(0, 60),
	} {
		w.ObserveSubcommands(a, sub, nil)
	}
	s := w.Snapshot()
	if len(s.Leaderboard) != 1 {
		t.Fatalf("leaderboard %+v", s.Leaderboard)
	}
	r := s.Leaderboard[0]
	if r.DamageDealt != 120 || r.Kills != 1 || r.Hits != 3 {
		t.Fatalf("got %+v, want 120 damage, 3 hits, 1 kill", r.Combat)
	}
	if r.DamageTaken != 40 {
		t.Fatalf("damage taken %d, want 40", r.DamageTaken)
	}

	// Disconnecting keeps the totals, marked offline.
	w.RemovePlayer(a)
	s = w.Snapshot()
	if len(s.Leaderboard) != 1 || s.Leaderboard[0].Online || s.Leaderboard[0].Kills != 1 {
		t.Fatalf("after disconnect: %+v", s.Leaderboard)
	}
	// Reconnecting under the same name continues the totals.
	a2 := newChar(t, w, "Alice")
	if _, err := w.CreateGame(a2, "g2", "", 0, 1); err != nil {
		t.Fatal(err)
	}
	w.ObserveSubcommands(a2, protocol.BuildEnemyHit(1, 10, true), nil)
	s = w.Snapshot()
	if len(s.Leaderboard) != 1 || !s.Leaderboard[0].Online || s.Leaderboard[0].Kills != 2 || s.Leaderboard[0].DamageDealt != 130 {
		t.Fatalf("after reconnect: %+v", s.Leaderboard)
	}
}

func TestAssignGuildCard(t *testing.T) {
	w := New(10)
	bogo := GuildCardIdentity{Serial: "1A2B3C4D", AccessKey: "AbCd1234", Hardware: 0x123456789ABC, Name: "Bogo"}
	a := w.AddPlayer("127.0.0.1:1", nopSender{})
	gc, err := w.AssignGuildCard(a, bogo)
	if err != nil || gc < GuildCardMin || gc > GuildCardMax || UnsetGuildCard(gc) {
		t.Fatalf("got %d, %v", gc, err)
	}
	// Same character logging in again (ship after redirect, or next boot).
	b := w.AddPlayer("127.0.0.1:2", nopSender{})
	if again, _ := w.AssignGuildCard(b, bogo); again != gc {
		t.Fatalf("same character got %d, want %d", again, gc)
	}
	// Anything that differs gives a different number: another character on the
	// same license, another console sharing the serial, another license.
	seen := map[uint32]string{gc: "bogo"}
	for name, id := range map[string]GuildCardIdentity{
		"other character": {Serial: bogo.Serial, AccessKey: bogo.AccessKey, Hardware: bogo.Hardware, Name: "Mira"},
		"other console":   {Serial: bogo.Serial, AccessKey: bogo.AccessKey, Hardware: 0x1234, Name: "Bogo"},
		"other license":   {Serial: "0B0C0D0E", AccessKey: "ZZZZ9999", Hardware: bogo.Hardware, Name: "Bogo"},
	} {
		got, _ := w.AssignGuildCard(w.AddPlayer("127.0.0.1:3", nopSender{}), id)
		if prev, dup := seen[got]; dup {
			t.Fatalf("%s got %d, already used by %s", name, got, prev)
		}
		seen[got] = name
	}
}

func TestGuildCardRegistryPersistsAndResolvesCollisions(t *testing.T) {
	path := t.TempDir() + "/guild_cards.json"
	r, err := LoadGuildCards(path)
	if err != nil {
		t.Fatal(err)
	}
	bogo := GuildCardIdentity{Serial: "1A2B3C4D", AccessKey: "AbCd1234", Name: "Bogo"}
	gc, _ := r.Assign(bogo)

	// Force a collision: pretend another identity already owns Bogo's slot.
	mira := GuildCardIdentity{Serial: "1A2B3C4D", AccessKey: "AbCd1234", Name: "Mira"}
	miraKey, _ := r.hash(mira)
	bogoKey, _ := r.hash(bogo)
	r.mu.Lock()
	delete(r.byID, bogoKey)
	r.owner[gc] = miraKey
	r.byID[miraKey] = gc
	r.mu.Unlock()
	moved, err := r.Assign(bogo)
	if err != nil || moved == gc {
		t.Fatalf("collision not resolved: %d (%v)", moved, err)
	}

	// A restart loads the same secret and assignments.
	r2, err := LoadGuildCards(path)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := r2.Assign(bogo); again != moved {
		t.Fatalf("after reload got %d, want %d", again, moved)
	}
	if again, _ := r2.Assign(mira); again != gc {
		t.Fatalf("Mira after reload got %d, want %d", again, gc)
	}
}

func TestHPUnknownUntilReported(t *testing.T) {
	w := New(16)
	a := newChar(t, w, "Alice")
	if v := w.PlayerView(a); v.HP != nil {
		t.Fatalf("HP before any report = %d, want unknown (the HP stat is not the HP pool)", *v.HP)
	}
	if _, err := w.CreateGame(a, "g", "", 0, 1); err != nil {
		t.Fatal(err)
	}
	// Level 1 HUmar: 40 max HP; first hit leaves 35, second 20.
	w.ObserveSubcommands(a, protocol.BuildPlayerHit(0, 35), nil)
	w.ObserveSubcommands(a, protocol.BuildPlayerHit(0, 20), nil)
	v := w.PlayerView(a)
	if v.HP == nil || *v.HP != 20 {
		t.Fatalf("HP = %v, want 20", v.HP)
	}
	if v.Combat.DamageTaken != 15 || v.Combat.TimesHit != 2 {
		t.Fatalf("combat %+v, want 15 damage over 2 hits", v.Combat)
	}
}
