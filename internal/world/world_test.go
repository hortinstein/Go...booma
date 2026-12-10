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
