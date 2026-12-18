package world

import (
	"bogoma/internal/obs"
	"encoding/binary"
	"fmt"
	"time"

	"bogoma/internal/gamedata"
	"bogoma/internal/protocol"
)

// Items on the floor and who picked them up.
//
// In PSO Ver.2 the leader's client decides every drop and announces it with
// 6x5F; a player putting something down sends 6x2A (or 6x5D for part of a
// stack); whoever picks an item up is announced with 6x59. The server just
// forwards all of these, so here it only watches: each game keeps the items
// on its floors by item ID, and a pickup looks the ID up to learn what the
// item was and where it came from.
//
// That is what ties pickups to inventory changes. The inventory itself is
// only sent in full as character data (61 at login, 98 when leaving a
// game). The stats store diffs those, and with the pickups noted here it
// can say "gained Monomate, picked up from a Booma on Forest 1" instead of
// just "gained Monomate".

// FloorDrop is an item lying on a floor in a game.
type FloorDrop struct {
	Item   gamedata.Described `json:"item"`
	Amount int                `json:"amount,omitempty"` // meseta
	Source string             `json:"source"`           // "Booma", "box", "enemy", or the player who put it down
	Floor  string             `json:"floor"`
	X      float32            `json:"x"`
	Z      float32            `json:"z"`
	Time   time.Time          `json:"time"`

	rec *DropRecord // its entry in the drop log, marked when picked up
}

// DropRecord is one item appearing on a floor, kept server-wide for the
// dashboard's item page with the item's raw 20 bytes so they can be
// explained byte by byte.
type DropRecord struct {
	Seq      int                `json:"seq"`
	Time     time.Time          `json:"time"`
	Room     string             `json:"room"`
	RoomID   uint32             `json:"room_id"`
	Floor    string             `json:"floor"`
	Source   string             `json:"source"`
	Via      string             `json:"via"` // the subcommand that announced it: 6x5F, 6x5D or 6x2A
	By       string             `json:"by"`  // the player whose client sent it
	Raw      string             `json:"raw"` // 20 bytes, hex: data1, item ID, data2
	Item     gamedata.Described `json:"item"`
	Amount   int                `json:"amount,omitempty"`
	X        float32            `json:"x"`
	Z        float32            `json:"z"`
	PickedBy string             `json:"picked_by,omitempty"`
	PickedAt *time.Time         `json:"picked_at,omitempty"`
	// Problems are what no unmodified game could have made (see
	// gamedata.Check), plus an item ID the leader announced twice.
	Problems []gamedata.Problem `json:"problems,omitempty"`
	Verdict  string             `json:"verdict,omitempty"` // "", "suspicious" or "illegal"
}

// maxDropIDs bounds the item IDs remembered per game for spotting
// duplicates; past it the memory starts over.
const maxDropIDs = 5000

// maxDropLog bounds the drop log.
const maxDropLog = 300

// RecentDrops returns the drop log, newest first.
func (w *World) RecentDrops() []DropRecord {
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := make([]DropRecord, 0, len(w.dropLog))
	for i := len(w.dropLog) - 1; i >= 0; i-- {
		out = append(out, *w.dropLog[i])
	}
	return out
}

// logDropLocked adds d to the drop log, links them and checks the item. It
// returns a log line when the item looks cheated (publish it after
// unlocking).
func (w *World) logDropLocked(r *Room, by *Player, via string, raw [20]byte, d *FloorDrop) string {
	w.dropSeq++
	rec := &DropRecord{Seq: w.dropSeq, Time: d.Time, Room: r.Label(), RoomID: r.ID, Floor: d.Floor, Source: d.Source, Via: via,
		By: by.Name(), Raw: fmt.Sprintf("%X", raw[:]), Item: d.Item, Amount: d.Amount, X: d.X, Z: d.Z}
	rec.Problems = w.items.Load().Check(raw)
	if via == "6x5F" { // a new item: its ID must be new too
		id := binary.LittleEndian.Uint32(raw[12:])
		if r.dropIDs == nil || len(r.dropIDs) >= maxDropIDs {
			r.dropIDs = map[uint32]bool{}
		}
		if r.dropIDs[id] {
			rec.Problems = append(rec.Problems, gamedata.Problem{Level: gamedata.Suspicious, Field: "item id",
				Text: fmt.Sprintf("Item ID %08X was already dropped in this game: a duplicated item?", id)})
		}
		r.dropIDs[id] = true
	}
	rec.Verdict = gamedata.Verdict(rec.Problems)
	d.rec = rec
	w.dropLog = append(w.dropLog, rec)
	if len(w.dropLog) > maxDropLog {
		w.dropLog = append(w.dropLog[:0:0], w.dropLog[len(w.dropLog)-maxDropLog:]...)
	}
	if rec.Verdict == "" {
		return ""
	}
	name := d.Item.Name
	if name == "" {
		name = d.Item.Kind
	}
	if !by.NPC {
		sev := 2
		if rec.Verdict == "illegal" {
			sev = 3
		}
		w.flagLocked(by, Flag{Check: "item", Severity: sev, Detail: fmt.Sprintf("announced %s (%s): %s", name, via, gamedata.ProblemText(rec.Problems)),
			Innocent: "The item checks know the disc's tables only: a quest or event reward, or a server-made item, can be outside them."})
	}
	return fmt.Sprintf("%s item announced by %s (%s, %s in %s): %s", rec.Verdict, by.Name(), via, name, r.Label(), gamedata.ProblemText(rec.Problems))
}

func (w *World) publishLog(line string) {
	if line != "" && w.Broker != nil {
		w.Broker.Publish(EvLog, line)
	}
}

// PickedItem is an item a player picked up this connection.
type PickedItem struct {
	FloorDrop
	Room string `json:"room"`
}

// maxDrops bounds the items remembered per game (a long game drops a few
// hundred; anything older than this was surely picked up or left behind).
const maxDrops = 1000

// maxPicked bounds the pickups shown per player.
const maxPicked = 200

// SetCatalog supplies the item tables extracted from the disc, which name
// items players drop and pick up. Safe to call while serving.
func (w *World) SetCatalog(c *gamedata.Catalog) { w.items.Store(c) }

func (w *World) describe(d [12]byte) gamedata.Described { return w.items.Load().Describe(d) }

// itemDropped records 6x5F/6x5D.
func (w *World) itemDropped(p *Player, s protocol.Subcommand) {
	dr, ok := s.ItemDrop()
	if !ok {
		return
	}
	item := w.describe(dr.Item.Data1)
	w.mu.Lock()
	r := p.room
	if r == nil || r.Kind != KindGame {
		w.mu.Unlock()
		return
	}
	src := p.Name()
	if s.Num == protocol.SubDropItem {
		switch dr.Source {
		case protocol.DropFromEnemy:
			src = "enemy"
			w.tallyDropLocked(r, dr.Entity, dr.Item)
			if n := w.enemyNameLocked(r, dr.Entity); n != "" {
				src = n
			}
		case protocol.DropFromBox:
			src = "box"
		default:
			src = fmt.Sprintf("source %d", dr.Source)
		}
	}
	obs.Drops.Inc(item.Kind)
	w.eventLocked(p, "drop", obs.A("item", item.Name), obs.A("item.kind", item.Kind), obs.A("source", src))
	d := &FloorDrop{Item: item, Amount: dr.Item.Amount, Source: src,
		Floor: protocol.FloorName(dr.Floor), X: dr.X, Z: dr.Z, Time: time.Now()}
	line := w.logDropLocked(r, p, fmt.Sprintf("6x%02X", s.Num), dr.Item.Raw(), d)
	w.putDropLocked(r, dr.Item.ID, d)
	w.mu.Unlock()
	w.publishLog(line)
}

// playerDropped records 6x2A: the item is looked up in the player's
// inventory, as only its ID is sent.
func (w *World) playerDropped(p *Player, s protocol.Subcommand) {
	pd, ok := s.PlayerDrop()
	if !ok {
		return
	}
	var line string
	defer func() { w.publishLog(line) }() // runs after the unlock below
	w.mu.Lock()
	defer w.mu.Unlock()
	r := p.room
	if r == nil || r.Kind != KindGame {
		return
	}
	owner := p
	if pd.ClientID >= 0 && pd.ClientID < len(r.Slots) && r.Slots[pd.ClientID] != nil {
		owner = r.Slots[pd.ClientID]
	}
	item := gamedata.Described{Name: fmt.Sprintf("item %08X", pd.ItemID)}
	raw := protocol.Item{ID: pd.ItemID}.Raw() // only the ID is known if the item isn't in the inventory
	for _, it := range owner.Char.Items {
		if it.ID == pd.ItemID {
			item, raw = w.describe(it.Data1), it.Raw()
			break
		}
	}
	d := &FloorDrop{Item: item, Source: owner.Name(), Floor: protocol.FloorName(pd.Floor),
		X: pd.X, Z: pd.Z, Time: time.Now()}
	line = w.logDropLocked(r, p, "6x2A", raw, d)
	w.putDropLocked(r, pd.ItemID, d)
}

func (w *World) putDropLocked(r *Room, id uint32, d *FloorDrop) {
	if r.drops == nil {
		r.drops = map[uint32]*FloorDrop{}
	}
	if len(r.drops) >= maxDrops {
		var oldID uint32
		var old time.Time
		for k, v := range r.drops {
			if old.IsZero() || v.Time.Before(old) {
				oldID, old = k, v.Time
			}
		}
		delete(r.drops, oldID)
	}
	r.drops[id] = d
}

// pickedUp records 6x59.
func (w *World) pickedUp(p *Player, s protocol.Subcommand) {
	pu, ok := s.PickUp()
	if !ok {
		return
	}
	w.mu.Lock()
	r := p.room
	if r == nil || r.Kind != KindGame {
		w.mu.Unlock()
		return
	}
	who := p
	if pu.ClientID >= 0 && pu.ClientID < len(r.Slots) && r.Slots[pu.ClientID] != nil {
		who = r.Slots[pu.ClientID]
	}
	d := r.drops[pu.ItemID]
	delete(r.drops, pu.ItemID)
	if d == nil {
		// Dropped before the server started watching (or a quest item).
		d = &FloorDrop{Item: gamedata.Described{Name: fmt.Sprintf("item %08X", pu.ItemID)}, Source: "unknown", Floor: protocol.FloorName(pu.Floor)}
	}
	pick := PickedItem{FloorDrop: *d, Room: r.Label()}
	pick.Time = time.Now()
	if d.rec != nil {
		at := pick.Time
		d.rec.PickedBy, d.rec.PickedAt = who.Name(), &at
	}
	who.PickedUp = append(who.PickedUp, pick)
	if len(who.PickedUp) > maxPicked {
		who.PickedUp = who.PickedUp[len(who.PickedUp)-maxPicked:]
	}
	if w.Stats != nil && !who.Bot {
		w.Stats.PickedUp(who.GuildCard, d.Item, d.Amount, d.Source, d.Floor)
	}
	w.mu.Unlock()
	what := d.Item.Name
	if d.Item.Kind == "Meseta" {
		what = fmt.Sprintf("%d Meseta", d.Amount)
	} else if d.Item.Detail != "" {
		what += " " + d.Item.Detail
	}
	w.combatEvent(who, CombatEvent{Kind: "pickup", Player: who.Name(), Room: pick.Room, Amount: d.Amount, Floor: d.Floor,
		Item: what, Details: fmt.Sprintf("picked up %s (from %s)", what, d.Source)})
}

// playerSynced reads 6x70: a player in the game describing itself to a
// newcomer. It carries current HP, which character data lacks, so hits
// after it count their damage.
func (w *World) playerSynced(p *Player, s protocol.Subcommand) {
	ps, ok := s.PlayerSync()
	if !ok || ps.CurrentHP <= 0 {
		return
	}
	w.mu.Lock()
	who := p
	if r := p.room; r != nil && ps.ClientID >= 0 && ps.ClientID < len(r.Slots) && r.Slots[ps.ClientID] != nil {
		who = r.Slots[ps.ClientID]
	}
	who.CurrentHP, who.HPKnown = ps.CurrentHP, true
	w.mu.Unlock()
}
