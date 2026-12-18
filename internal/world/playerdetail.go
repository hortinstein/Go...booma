package world

import (
	"encoding/hex"
	"strings"
	"time"

	"bogoma/internal/gamedata"
)

// PlayerDetail is everything the dashboard knows about one session: the
// player card plus the decoded inventory and the player's recent combat.
type PlayerDetail struct {
	PlayerView
	Since       time.Time     `json:"since"` // connection time
	Inventory   []InvItem     `json:"inventory"`
	Events      []CombatEvent `json:"events"`    // newest last, up to 100
	PickedUp    []PickedItem  `json:"picked_up"` // this connection, newest last
	RoomLabel   string        `json:"room_label,omitempty"`
	RoomMembers []string      `json:"room_members,omitempty"`
}

// InvItem is one inventory slot. Data is the raw 12-byte item code; the
// dashboard fills in Name, Detail and Image from the disc's item tables.
type InvItem struct {
	Slot     int    `json:"slot"`
	Category string `json:"category"`
	Data     string `json:"data"`
	ID       string `json:"id"`
	Equipped bool   `json:"equipped"`
	Name     string `json:"name,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Image    string `json:"image,omitempty"`
	Raw      string `json:"raw"` // all 20 bytes, for the item decoder
	// Problems are what no unmodified game could have made (gamedata.Check).
	Problems []gamedata.Problem `json:"problems,omitempty"`
	Verdict  string             `json:"verdict,omitempty"`
}

// PlayerDetail returns the detail for a connected session.
func (w *World) PlayerDetail(session int) (PlayerDetail, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	p, ok := w.players[session]
	if !ok {
		return PlayerDetail{}, false
	}
	d := PlayerDetail{PlayerView: w.playerViewLocked(p), Since: p.ConnectedAt, Inventory: []InvItem{}, Events: []CombatEvent{},
		PickedUp: append([]PickedItem{}, p.PickedUp...)}
	if p.HasChar {
		cat := w.items.Load()
		for i, it := range p.Char.Items {
			raw := it.Raw()
			ps := cat.Check(raw)
			d.Inventory = append(d.Inventory, InvItem{Slot: i, Category: it.Category(), Data: strings.ToUpper(hex.EncodeToString(it.Data1[:])),
				ID: strings.ToUpper(hex.EncodeToString([]byte{byte(it.ID >> 24), byte(it.ID >> 16), byte(it.ID >> 8), byte(it.ID)})), Equipped: it.Equipped,
				Raw: strings.ToUpper(hex.EncodeToString(raw[:])), Problems: ps, Verdict: gamedata.Verdict(ps)})
		}
	}
	name := p.Name()
	for _, e := range w.combat {
		if e.Player == name {
			d.Events = append(d.Events, e)
		}
	}
	if len(d.Events) > 100 {
		d.Events = d.Events[len(d.Events)-100:]
	}
	if p.room != nil {
		d.RoomLabel = p.room.Label()
		for _, m := range p.room.Members() {
			d.RoomMembers = append(d.RoomMembers, m.Name())
		}
	}
	return d, true
}
