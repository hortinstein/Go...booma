package world

import (
	"fmt"
	"sort"
	"time"
)

// A game's story in one list: combat, drops, pickups and chat, merged by
// time. The match view shows it under the map. Entries are found by room ID,
// so the timeline still works after the game has ended (for as long as the
// server's in-memory logs reach back).

// TimelineEntry is one moment in a room.
type TimelineEntry struct {
	Time    time.Time `json:"time"`
	Kind    string    `json:"kind"` // combat kinds (damage, kill, hit, death, revive, pickup), "drop" or "chat"
	Who     string    `json:"who"`
	Text    string    `json:"text"`
	Floor   string    `json:"floor,omitempty"`
	Verdict string    `json:"verdict,omitempty"` // drops: "", "suspicious" or "illegal"
	Raw     string    `json:"raw,omitempty"`     // drops: the item's 20 bytes
}

// maxTimeline bounds a timeline (newest kept).
const maxTimeline = 600

// RoomTimeline returns room id's timeline, oldest first.
func (w *World) RoomTimeline(id uint32) []TimelineEntry {
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := []TimelineEntry{}
	for _, e := range w.combat {
		if e.RoomID == id {
			out = append(out, TimelineEntry{Time: e.Time, Kind: e.Kind, Who: e.Player, Text: e.Details, Floor: e.Floor})
		}
	}
	for _, c := range w.chat {
		if c.RoomID == id {
			out = append(out, TimelineEntry{Time: c.Time, Kind: "chat", Who: c.From, Text: c.Message})
		}
	}
	for _, d := range w.dropLog {
		if d.RoomID != id {
			continue
		}
		what := d.Item.Name
		if what == "" {
			what = d.Item.Kind
		}
		if d.Item.Kind == "Meseta" {
			what = fmt.Sprintf("%d Meseta", d.Amount)
		} else if d.Item.Detail != "" {
			what += " " + d.Item.Detail
		}
		out = append(out, TimelineEntry{Time: d.Time, Kind: "drop", Who: d.By, Floor: d.Floor, Verdict: d.Verdict, Raw: d.Raw,
			Text: fmt.Sprintf("%s dropped %s (%s)", d.Source, what, d.Via)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	if len(out) > maxTimeline {
		out = out[len(out)-maxTimeline:]
	}
	return out
}
