package world

import (
	"errors"
	"fmt"
	"time"

	"bogoma/internal/protocol"
)

// Server-side bots (internal/bots, run by internal/server) are players with
// no connection. These are the world's side of them.

// AddNPC registers a server-side bot. s receives every packet sent to it.
func (w *World) AddNPC(name string, s Sender) *Player {
	p := w.AddPlayer("bot", s)
	w.mu.Lock()
	p.NPC, p.Bot = true, true
	w.mu.Unlock()
	return p
}

// Player returns the connected player with a session ID.
func (w *World) Player(session int) *Player {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.players[session]
}

// Players returns every connected player (including bots), by session.
func (w *World) Players() []*Player {
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := make([]*Player, 0, len(w.players))
	for id := 1; len(out) < len(w.players) && id < w.nextSession; id++ {
		if p := w.players[id]; p != nil {
			out = append(out, p)
		}
	}
	return out
}

// Where is a player's place for a bot: room, floor and position (Known is
// false until the client has reported a position on this floor).
type Where struct {
	Room   *Room
	InGame bool
	Floor  int
	X, Y   float32
	Z      float32
	Known  bool
}

// WhereIs reports where p is.
func (w *World) WhereIs(p *Player) Where {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return Where{Room: p.room, InGame: p.room != nil && p.room.Kind == KindGame, Floor: p.Floor,
		X: p.X, Y: p.Y, Z: p.Z, Known: p.posKnown}
}

// PlaceNPC records a bot's own position (the server sends its movement, so
// nothing else reports it).
func (w *World) PlaceNPC(p *Player, floor int, x, y, z float32) {
	w.mu.Lock()
	p.Floor, p.X, p.Y, p.Z, p.posKnown = floor, x, y, z, true
	w.recordTrackLocked(p)
	w.mu.Unlock()
}

// ServerItemIDBase is where the IDs of items the server drops start, as in
// newserv (Lobby::next_game_item_id): clients number their own items from
// 0x00010000 + (client ID << 21), so they never reach it.
const ServerItemIDBase = 0xCC000000

// ServerDrop puts an item on the floor next to target, who must be in a game
// with a known position. It assigns the item ID, records the drop (so a
// pickup says it came from source) and returns the 6x5D to send and who to
// send it to.
func (w *World) ServerDrop(target *Player, it protocol.FloorItem, source string) (payload []byte, to []*Player, dropped protocol.FloorItem, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	r := target.room
	if r == nil || r.Kind != KindGame {
		return nil, nil, it, errors.New(target.Name() + " is not in a game")
	}
	if !target.posKnown {
		return nil, nil, it, errors.New(target.Name() + "'s position isn't known yet")
	}
	if r.nextItemID < ServerItemIDBase {
		r.nextItemID = ServerItemIDBase
	}
	it.ID = r.nextItemID
	r.nextItemID++
	// A step in front of the player rather than under their feet, where
	// the item is hard to see.
	x, z := target.X+8, target.Z+8
	d := w.describe(it.Data1)
	w.putDropLocked(r, it.ID, &FloorDrop{Item: d, Amount: it.Amount, Source: source,
		Floor: protocol.FloorName(target.Floor), X: x, Z: z, Time: time.Now()})
	for _, m := range r.Members() {
		if !m.NPC {
			to = append(to, m)
		}
	}
	w.Recorder.Event(r.ID, "server_drop", recPlayer(target, target.ClientID), fmt.Sprintf("%s: %s (item %08X)", source, d.Name, it.ID))
	return protocol.BuildDropStacked(target.Floor, x, z, it), to, it, nil
}

// HeldItem is an item in a connected character's inventory.
type HeldItem struct {
	Player    string
	GuildCard uint32
	Item      protocol.Item
}

// Inventories lists the items every connected character (not bots) holds,
// as of their last character data (61 at login, 98 on leaving a game).
func (w *World) Inventories() []HeldItem {
	w.mu.RLock()
	defer w.mu.RUnlock()
	var out []HeldItem
	for _, p := range w.players {
		if p.NPC || !p.HasChar {
			continue
		}
		for _, it := range p.Char.Items {
			out = append(out, HeldItem{Player: p.Name(), GuildCard: p.GuildCard, Item: it})
		}
	}
	return out
}
