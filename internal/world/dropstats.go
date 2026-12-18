package world

import (
	"fmt"
	"sort"

	"bogoma/internal/protocol"
)

// Drops seen against the drop tables.
//
// A Ver.2 enemy's drop is rolled on the game leader's console from the
// tables for the game's difficulty and the leader's Section ID (ITEMPT and
// ITEMRT on the disc). The server never rolls anything, but it sees every
// kill (6x0A with the dead flag) and every enemy drop (6x5F names the
// enemy), so it can count them per table and enemy kind. The dashboard
// compares those counts with the tables: a leader whose enemies drop far
// more often, or hand out far more rares, than the tables allow is running
// a modified game.
//
// Counts are kept in memory since the server started; quests are left out
// (their enemies aren't the disc's standard layouts).

type tallyKey struct{ diff, sec, kind int }

// DropTally is what one kind of enemy did under one drop table.
type DropTally struct {
	Difficulty int            `json:"difficulty"` // index into gamedata.LootDifficulties
	SectionID  int            `json:"section_id"` // the leader's, which picks the table
	Kind       int            `json:"kind"`       // bestiary index, as in the drop tables
	Kills      int            `json:"kills"`
	Drops      int            `json:"drops"`   // 6x5F from this kind of enemy
	Classes    [7]int         `json:"classes"` // drops per item class (gamedata.LootItemClasses)
	Codes      map[string]int `json:"codes"`   // drops per item code, to count rares
}

// maxTally bounds the tallies (10 Section IDs × 4 difficulties × ~100 kinds
// is the most there can be).
const maxTally = 4000

// leaderSectionLocked is the Section ID that picks r's drop table.
func leaderSectionLocked(r *Room) (int, bool) {
	if r.Leader < 0 || r.Leader >= len(r.Slots) {
		return 0, false
	}
	l := r.Slots[r.Leader]
	if l == nil || !l.HasChar {
		return 0, false
	}
	return int(l.Char.SectionID), true
}

func (w *World) tallyLocked(r *Room, index int) *DropTally {
	kind, ok := w.enemyKindLocked(r, index)
	if !ok {
		return nil
	}
	sec, ok := leaderSectionLocked(r)
	if !ok {
		return nil
	}
	k := tallyKey{int(r.Difficulty), sec, kind}
	if w.tally == nil {
		w.tally = map[tallyKey]*DropTally{}
	}
	t := w.tally[k]
	if t == nil {
		if len(w.tally) >= maxTally {
			return nil
		}
		t = &DropTally{Difficulty: k.diff, SectionID: k.sec, Kind: k.kind, Codes: map[string]int{}}
		w.tally[k] = t
	}
	return t
}

func (w *World) tallyKillLocked(r *Room, index int) {
	if t := w.tallyLocked(r, index); t != nil {
		t.Kills++
	}
}

func (w *World) tallyDropLocked(r *Room, index int, it protocol.FloorItem) {
	t := w.tallyLocked(r, index)
	if t == nil {
		return
	}
	t.Drops++
	t.Classes[lootClass(it.Data1)]++
	t.Codes[fmt.Sprintf("%02X%02X%02X", it.Data1[0], it.Data1[1], it.Data1[2])]++
}

// lootClass maps an item to the drop tables' item classes: weapon, armor,
// shield, unit, tool, meseta; 6 for anything else (mags only drop as
// rares, which are counted by code).
func lootClass(d [12]byte) int {
	switch d[0] {
	case 0x00:
		return 0
	case 0x01:
		if d[1] >= 1 && d[1] <= 3 {
			return int(d[1])
		}
	case 0x03:
		return 4
	case 0x04:
		return 5
	}
	return 6
}

// DropTallies returns the counts, most kills first.
func (w *World) DropTallies() []DropTally {
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := make([]DropTally, 0, len(w.tally))
	for _, t := range w.tally {
		c := *t
		c.Codes = make(map[string]int, len(t.Codes))
		for k, v := range t.Codes {
			c.Codes[k] = v
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kills != out[j].Kills {
			return out[i].Kills > out[j].Kills
		}
		return fmt.Sprint(out[i].Difficulty, out[i].SectionID, out[i].Kind) < fmt.Sprint(out[j].Difficulty, out[j].SectionID, out[j].Kind)
	})
	return out
}
