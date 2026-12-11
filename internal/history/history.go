// Package history rebuilds a game from its recording (internal/recording):
// who played, where everyone walked and when, what was hit, killed and
// dropped, who picked it up, chat, and a count of every packet type with
// whether this package understands it yet.
//
// Everything here comes from the recorded packets, so improving a decoder
// improves every recording already on disk.
package history

import (
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"bogoma/internal/gamedata"
	"bogoma/internal/mapgeo"
	"bogoma/internal/protocol"
	"bogoma/internal/recording"
)

// History is one game, rebuilt.
type History struct {
	File    string          `json:"file"`
	Room    *recording.Room `json:"room"`
	Start   time.Time       `json:"start"`
	End     time.Time       `json:"end"`
	Seconds float64         `json:"seconds"`
	Closed  bool            `json:"closed"` // the game ended (otherwise it is still running, or the server stopped abruptly)
	Note    string          `json:"note,omitempty"`
	Players []*Player       `json:"players"`
	Events  []Event         `json:"events"`
	Paths   []*Path         `json:"paths"`
	Floors  []Floor         `json:"floors"`
	Drops   []*Drop         `json:"drops"`
	Enemies []*Enemy        `json:"enemies"`
	Traffic []*Count        `json:"traffic"`
	Packets int             `json:"packets"`
	Bytes   int             `json:"bytes"`
}

// Player is one connection's time in the game.
type Player struct {
	Session      int                  `json:"session"`
	Slot         int                  `json:"slot"`
	Name         string               `json:"name"`
	GuildCard    uint32               `json:"guild_card"`
	Class        string               `json:"class,omitempty"`
	SectionID    string               `json:"section_id,omitempty"`
	Bot          bool                 `json:"bot,omitempty"`
	Joined       float64              `json:"joined"`
	Left         float64              `json:"left"` // -1 while still in the game
	LevelStart   int                  `json:"level_start,omitempty"`
	LevelEnd     int                  `json:"level_end,omitempty"`
	Meseta       int                  `json:"meseta_end,omitempty"`
	FloorSeconds map[string]float64   `json:"floor_seconds"`
	Distance     float64              `json:"distance"`
	Kills        int                  `json:"kills"`
	Hits         int                  `json:"hits"`
	Damage       int                  `json:"damage"`
	TimesHit     int                  `json:"times_hit"`
	DamageTaken  int                  `json:"damage_taken"`
	Deaths       int                  `json:"deaths"`
	PickedUp     int                  `json:"picked_up"`
	Discarded    int                  `json:"discarded"`
	Chat         int                  `json:"chat"`
	Techs        int                  `json:"techs"`
	Attacks      int                  `json:"attacks"` // swings (6x43-45), hit or not
	Boxes        int                  `json:"boxes"`
	Inventory    []gamedata.Described `json:"inventory,omitempty"` // from the last character data sent (98 on leaving)

	floor    int
	since    float64 // time floor was entered
	x, z     float32
	posKnown bool
	hp       int
	hpKnown  bool
	items    map[uint32]gamedata.Described
	path     *Path
	lastPt   float64
	gone     bool
	killer   int // enemy index from 6x89, -1 none
}

// Event is one line of the game's timeline.
type Event struct {
	T       float64 `json:"t"` // seconds since the game was created
	Kind    string  `json:"kind"`
	Session int     `json:"s,omitempty"`
	Floor   int     `json:"floor"` // -1 when unknown
	X       float32 `json:"x"`
	Z       float32 `json:"z"`
	Pos     bool    `json:"pos"` // X and Z are known
	Text    string  `json:"text"`
	Amount  int     `json:"amount,omitempty"`
	Image   string  `json:"image,omitempty"` // item picture in data/items
}

// Path is a run of position samples on one floor. A new path starts on a
// floor change or a jump (telepipe, warp, respawn).
type Path struct {
	Session int          `json:"s"`
	Floor   int          `json:"floor"`
	Points  [][3]float32 `json:"points"` // t, x, z
}

// Floor is a floor somebody stood on, with the map it used.
type Floor struct {
	Floor    int     `json:"floor"`
	Name     string  `json:"name"`
	Key      string  `json:"key"` // data/maps key
	Layout   int     `json:"layout"`
	Entities int     `json:"entities"`
	Seconds  float64 `json:"seconds"` // player-seconds spent here
}

// Drop is an item that appeared on the floor.
type Drop struct {
	ID       uint32             `json:"id"`
	T        float64            `json:"t"`
	Floor    int                `json:"floor"`
	X        float32            `json:"x"`
	Z        float32            `json:"z"`
	Source   string             `json:"source"` // enemy, box, or the player who dropped it
	Item     gamedata.Described `json:"item"`
	Amount   int                `json:"amount,omitempty"` // meseta
	PickedBy int                `json:"picked_by,omitempty"`
	PickedAt float64            `json:"picked_at,omitempty"`
	Raw      string             `json:"raw"` // the subcommand in hex, while its layout is being checked
}

// Enemy is an enemy somebody hit.
type Enemy struct {
	Index    int     `json:"index"`
	Name     string  `json:"name"`
	Floor    int     `json:"floor"`
	Damage   int     `json:"damage"`
	Hits     int     `json:"hits"`
	First    float64 `json:"first"`
	Killed   bool    `json:"killed"`
	KilledBy int     `json:"killed_by,omitempty"`
	KilledAt float64 `json:"killed_at,omitempty"`
}

// Count is how often one command or subcommand was seen.
type Count struct {
	Key   string `json:"key"` // "C 6x40", "S 64", ...
	Name  string `json:"name"`
	Count int    `json:"count"`
	Bytes int    `json:"bytes"`
	Known bool   `json:"known"` // this package reads it
	Last  string `json:"last"`  // hex of the latest one
}

// Data is what the rebuild uses from the disc; either may be nil.
type Data struct {
	Items   *gamedata.Catalog
	Enemies *gamedata.Bestiary
}

// known lists the subcommands this package decodes.
var known = map[byte]bool{
	protocol.SubEnemyState: true, protocol.SubSetFloor: true, protocol.SubInterLevelWarp: true,
	protocol.SubStopMoving: true, protocol.SubSetPosition: true, protocol.SubWalk: true, protocol.SubRun: true, protocol.SubSetPosition20: true,
	protocol.SubHitMinor: true, protocol.SubHitMajor: true, protocol.SubPlayerDied: true, protocol.SubPlayerRevived: true,
	protocol.SubSymbolChat: true, protocol.SubWordSelect: true, protocol.SubCastTech: true,
	subDropItem: true, subPickUp: true, subPickUpRequest: true, subPlayerDrop: true, subDropStacked: true,
	subUseItem: true, subEquip: true, subUnequip: true, subChangeLevel: true,
	protocol.SubAttack1: true, protocol.SubAttack2: true, protocol.SubAttack3: true, protocol.SubPlayerRevivable: true,
	subDestroyObject: true, subSetKiller: true, subTriggerSetEvent: true, subDeleteItem: true, subDropRequest: true,
}

// Item subcommands (layouts from newserv's CommandFormats.hh, DC v2 sizes;
// marked where checked against a real client).
const (
	subEquip           = 0x25 // header, u32 item_id, u32 equip_slot
	subUnequip         = 0x26 // header, u32 item_id, u32 unused
	subUseItem         = 0x27 // header, u32 item_id
	subPlayerDrop      = 0x2A // header, u16 unknown, u16 floor, u32 item_id, f32 x, y, z
	subChangeLevel     = 0x30 // header, u16 atp, mst, evp, hp, dfp, ata, u32 level (0-based)
	subPickUp          = 0x59 // header, u16 client_id, u16 floor, u32 item_id
	subPickUpRequest   = 0x5A // header, u32 item_id, u8 floor, 3 unused
	subDropStacked     = 0x5D // header, u16 floor, u16 unused, f32 x, z, item (20 bytes)
	subDropItem        = 0x5F // header, u8 floor, u8 source (1 enemy, 2 box), u16 entity, f32 x, z, u16, u16, item (20 bytes), u32 (checked)
	subDropRequest     = 0x60 // header, u8 floor, u8 rare table, u16 entity, f32 x, z, ... (checked: sent to the leader, who answers with 6x5F)
	subDeleteItem      = 0x29 // header, u32 item_id (0xFFFFFFFF: meseta), u32 amount (checked)
	subDestroyObject   = 0x0B // header, u16 entity (0x4000 + object), u16, u32, u32 object (checked: a box breaking)
	subTriggerSetEvent = 0x67 // header (client 0x4080?), u32, u32 event, u32: an enemy wave starting
	subSetKiller       = 0x89 // header, u16 entity (0x1000 + enemy index) that killed the sender (checked)
)

// maxStep: longer moves between two reports are jumps, not walking.
const maxStep = 150

type builder struct {
	h        *History
	d        Data
	t0       int64
	players  map[int]*Player
	slots    [4]int // session in each slot (0: empty)
	drops    map[uint32]*Drop
	enemies  map[int]*Enemy
	traffic  map[string]*Count
	sets     []gamedata.FloorSet
	floorSec map[int]float64
}

// Load rebuilds the game recorded in rel (relative to root).
func Load(root *os.Root, rel string, d Data) (*History, error) {
	b := &builder{h: &History{File: rel}, d: d, players: map[int]*Player{}, drops: map[uint32]*Drop{},
		enemies: map[int]*Enemy{}, traffic: map[string]*Count{}, floorSec: map[int]float64{}}
	var last int64
	err := recording.Read(root, rel, func(l recording.Line) error {
		if b.t0 == 0 {
			b.t0 = l.T
		}
		last = max(last, l.T)
		b.line(l)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if b.h.Room == nil {
		return nil, fmt.Errorf("%s is not a game recording", rel)
	}
	b.finish(last)
	return b.h, nil
}

func (b *builder) sec(t int64) float64 { return float64(t-b.t0) / 1000 }

func (b *builder) line(l recording.Line) {
	t := b.sec(l.T)
	switch l.Event {
	case "open":
		b.h.Room, b.h.Start = l.Room, l.Time()
		for floor, a := range mapgeo.Areas {
			v := l.Room.Variations[floor]
			b.sets = append(b.sets, gamedata.FloorSet{Floor: floor, Area: a.ID, Layout: int(v[0]), Entities: int(v[1])})
		}
	case "join":
		if l.Player == nil {
			return
		}
		p := b.player(l.Player.Session)
		p.Slot, p.Name, p.GuildCard, p.Class, p.SectionID, p.Bot = l.Player.Slot, l.Player.Name, l.Player.GuildCard, l.Player.Class, l.Player.SectionID, l.Player.Bot
		p.Joined, p.Left, p.gone, p.floor, p.since, p.posKnown = t, -1, false, 0, t, false
		if p.LevelStart == 0 {
			p.LevelStart = l.Player.Level
		}
		p.LevelEnd = max(p.LevelEnd, l.Player.Level)
		if l.Player.Slot >= 0 && l.Player.Slot < 4 {
			b.slots[l.Player.Slot] = p.Session
		}
		b.event(t, "join", p, fmt.Sprintf("%s joined (slot %d, %s Lv.%d)", p.Name, p.Slot, p.Class, l.Player.Level), 0)
	case "leave":
		if l.Player == nil {
			return
		}
		p := b.player(l.Player.Session)
		b.leave(p, t)
		b.event(t, "leave", p, p.Name+" left", 0)
	case "quest":
		b.event(t, "quest", b.playerOrNil(l.Player), "quest started: "+l.Text, 0)
	case "close":
		b.h.Closed = true
		if l.Text != "" {
			b.h.Note = l.Text
		}
	case "":
		if pkt, ok := l.Packet(); ok {
			b.packet(t, l, pkt)
		}
	}
}

func (b *builder) playerOrNil(rp *recording.Player) *Player {
	if rp == nil {
		return nil
	}
	return b.player(rp.Session)
}

func (b *builder) player(session int) *Player {
	p := b.players[session]
	if p == nil {
		p = &Player{Session: session, Name: fmt.Sprintf("session %d", session), Left: -1, FloorSeconds: map[string]float64{}, items: map[uint32]gamedata.Described{}, killer: -1}
		b.players[session] = p
		b.h.Players = append(b.h.Players, p)
	}
	return p
}

func (b *builder) bySlot(slot int) *Player {
	if slot < 0 || slot >= 4 || b.slots[slot] == 0 {
		return nil
	}
	return b.players[b.slots[slot]]
}

func (b *builder) leave(p *Player, t float64) {
	if p.gone {
		return
	}
	b.addFloorTime(p, t)
	p.Left, p.gone, p.path = t, true, nil
	if p.Slot >= 0 && p.Slot < 4 && b.slots[p.Slot] == p.Session {
		b.slots[p.Slot] = 0
	}
}

func (b *builder) addFloorTime(p *Player, t float64) {
	if p.gone || t <= p.since {
		p.since = t
		return
	}
	p.FloorSeconds[protocol.FloorName(p.floor)] += t - p.since
	b.floorSec[p.floor] += t - p.since
	p.since = t
}

func (b *builder) event(t float64, kind string, p *Player, text string, amount int) *Event {
	e := Event{T: t, Kind: kind, Floor: -1, Text: text, Amount: amount}
	if p != nil {
		e.Session, e.Floor = p.Session, p.floor
		if p.posKnown {
			e.X, e.Z, e.Pos = p.x, p.z, true
		}
	}
	b.h.Events = append(b.h.Events, e)
	return &b.h.Events[len(b.h.Events)-1]
}

func (b *builder) count(key, name string, n int, known bool, raw []byte) {
	c := b.traffic[key]
	if c == nil {
		c = &Count{Key: key, Name: name, Known: known}
		b.traffic[key] = c
	}
	c.Count++
	c.Bytes += n
	if len(raw) > 64 {
		raw = raw[:64]
	}
	c.Last = fmt.Sprintf("%x", raw)
}

func (b *builder) packet(t float64, l recording.Line, pkt protocol.Packet) {
	b.h.Packets++
	b.h.Bytes += len(pkt.Payload) + protocol.HeaderSize
	sub := pkt.Command == protocol.CmdGameCommand || pkt.Command == protocol.CmdTargetCommand ||
		pkt.Command == protocol.CmdLargeBcast || pkt.Command == protocol.CmdLargeTarget
	if !sub {
		k := l.Dir + " " + fmt.Sprintf("%02X", pkt.Command)
		knownCmd := pkt.Command == protocol.CmdPlayerData || pkt.Command == protocol.CmdLeaveGameReq || pkt.Command == protocol.CmdChat
		b.count(k, protocol.CommandName(pkt.Command), len(pkt.Payload)+protocol.HeaderSize, knownCmd, pkt.Payload)
	}
	if l.Dir != "C" {
		return
	}
	p := b.player(l.S)
	switch {
	case pkt.Command == protocol.CmdPlayerData || pkt.Command == protocol.CmdLeaveGameReq:
		b.character(t, p, pkt.Payload)
	case pkt.Command == protocol.CmdChat:
		_, text := protocol.ParseHeaderText(pkt.Payload)
		text = protocol.StripColor(text)
		p.Chat++
		b.event(t, "chat", p, fmt.Sprintf("%s: %s", p.Name, text), 0)
	case sub:
		for _, s := range protocol.SplitSubcommands(pkt.Payload) {
			name := protocol.SubcommandName(s.Num)
			if name == "" {
				name = "unknown"
			}
			b.count(fmt.Sprintf("C 6x%02X", s.Num), name, len(s.Data), known[s.Num], s.Data)
			b.subcommand(t, p, s)
		}
	}
}

func (b *builder) character(t float64, p *Player, payload []byte) {
	c, err := protocol.ParseCharacter(payload)
	if err != nil {
		return
	}
	if p.Name == "" || strings.HasPrefix(p.Name, "session ") {
		p.Name = c.Name
	}
	lv := int(c.Level)
	if p.LevelStart == 0 {
		p.LevelStart = lv
	}
	if p.LevelEnd != 0 && lv > p.LevelEnd {
		b.event(t, "level", p, fmt.Sprintf("%s is now Lv.%d", p.Name, lv), lv)
	}
	p.LevelEnd, p.Meseta = max(p.LevelEnd, lv), int(c.Meseta)
	p.Inventory = p.Inventory[:0]
	for _, it := range c.Items {
		d := b.d.Items.Describe(it.Data1)
		d.Equipped = it.Equipped
		p.Inventory = append(p.Inventory, d)
		p.items[it.ID] = d
	}
}

func (b *builder) itemName(d gamedata.Described, amount int) string {
	if d.Kind == "Meseta" {
		return fmt.Sprintf("%d Meseta", amount)
	}
	if d.Detail != "" {
		return d.Name + " " + d.Detail
	}
	return d.Name
}

// floorItem reads the 20-byte ItemData at off: data1[12], u32 id, data2[4].
func floorItem(d []byte, off int) (data1 [12]byte, id uint32, amount int, ok bool) {
	if len(d) < off+20 {
		return data1, 0, 0, false
	}
	copy(data1[:], d[off:off+12])
	id = protocol.U32At(d, off+12)
	if data1[0] == 0x04 {
		amount = int(protocol.U32At(d, off+16))
	}
	return data1, id, amount, true
}

func (b *builder) subcommand(t float64, p *Player, s protocol.Subcommand) {
	d := s.Data
	switch s.Num {
	case protocol.SubEnemyState:
		if h, ok := s.EnemyHit(); ok {
			b.enemyHit(t, p, h)
		}
	case protocol.SubHitMinor, protocol.SubHitMajor:
		if h, ok := s.PlayerHit(); ok {
			v := b.bySlot(h.ClientID)
			if v == nil {
				v = p
			}
			// The hit carries only the HP left; the damage is the drop
			// since the last report. Before the first report (and after a
			// respawn) the HP isn't known: max HP isn't in the character data.
			dmg, how := 0, ""
			if v.hpKnown && v.hp > int(h.CurrentHP) {
				dmg = v.hp - int(h.CurrentHP)
				how = fmt.Sprintf(" for %d", dmg)
			} else if !v.hpKnown {
				how = " (damage unknown: HP before not reported)"
			}
			v.hp, v.hpKnown = int(h.CurrentHP), true
			v.TimesHit++
			v.DamageTaken += dmg
			b.event(t, "hit", v, fmt.Sprintf("%s was hit%s, %d HP left", v.Name, how, h.CurrentHP), dmg)
		}
	case protocol.SubPlayerDied:
		v := b.bySlot(s.ClientID())
		if v == nil {
			v = p
		}
		v.Deaths++
		v.hp, v.hpKnown = 0, true
		by := ""
		if v.killer >= 0 {
			by = " to " + b.enemy(v.killer, v.floor).Name
		}
		v.killer = -1
		b.event(t, "death", v, fmt.Sprintf("%s died%s on %s", v.Name, by, protocol.FloorName(v.floor)), 0)
	case protocol.SubPlayerRevivable:
		// The client's HP comes back on respawn; until it is reported again it is unknown.
		p.hpKnown = false
	case subSetKiller:
		if len(d) >= 6 {
			if e := int(protocol.U16At(d, 4)); e >= 0x1000 && e < 0x4000 {
				p.killer = e - 0x1000
			}
		}
	case protocol.SubAttack1, protocol.SubAttack2, protocol.SubAttack3:
		p.Attacks++
	case subDestroyObject:
		if len(d) >= 12 {
			p.Boxes++
			b.event(t, "box", p, fmt.Sprintf("%s broke box #%d", p.Name, protocol.U32At(d, 8)), 0)
		}
	case subTriggerSetEvent:
		if len(d) >= 12 {
			b.event(t, "wave", p, fmt.Sprintf("enemy wave (event %d) started near %s", protocol.U32At(d, 8), p.Name), 0)
		}
	case protocol.SubPlayerRevived:
		v := b.bySlot(s.ClientID())
		if v == nil {
			v = p
		}
		v.hpKnown = false
		b.event(t, "revive", v, v.Name+" was revived", 0)
	case protocol.SubSetFloor, protocol.SubInterLevelWarp:
		if cid, floor, ok := s.FloorChange(); ok {
			if v := b.bySlot(cid); v != nil {
				b.setFloor(t, v, floor)
			}
		}
	case protocol.SubSymbolChat:
		p.Chat++
		b.event(t, "chat", p, p.Name+" sent a symbol chat", 0)
	case protocol.SubWordSelect:
		p.Chat++
		b.event(t, "chat", p, p.Name+" used word select", 0)
	case protocol.SubCastTech:
		if len(d) >= 7 {
			p.Techs++
			name := fmt.Sprintf("technique %d", d[4])
			if b.d.Items != nil && int(d[4]) < len(b.d.Items.Techniques) {
				name = b.d.Items.Techniques[d[4]]
			}
			b.event(t, "tech", p, fmt.Sprintf("%s cast %s Lv.%d", p.Name, name, int(d[6])+1), 0)
		}
	case subChangeLevel:
		if len(d) >= 0x14 {
			lv := int(protocol.U32At(d, 0x10)) + 1
			v := b.bySlot(s.ClientID())
			if v == nil {
				v = p
			}
			if lv > v.LevelEnd {
				v.LevelEnd = lv
				b.event(t, "level", v, fmt.Sprintf("%s reached Lv.%d", v.Name, lv), lv)
			}
		}
	case subDropItem:
		if len(d) < 0x14 {
			return
		}
		data1, id, amount, ok := floorItem(d, 0x14)
		if !ok {
			return
		}
		src := map[byte]string{1: "enemy", 2: "box"}[d[5]]
		if src == "" {
			src = fmt.Sprintf("source %d", d[5])
		}
		b.drop(t, &Drop{ID: id, Floor: int(d[4]), X: protocol.F32At(d, 8), Z: protocol.F32At(d, 12), Source: src, Amount: amount,
			Item: b.d.Items.Describe(data1), Raw: fmt.Sprintf("%x", d)})
	case subDropStacked:
		data1, id, amount, ok := floorItem(d, 0x10)
		if !ok {
			return
		}
		b.drop(t, &Drop{ID: id, Floor: int(protocol.U16At(d, 4)), X: protocol.F32At(d, 8), Z: protocol.F32At(d, 12), Source: p.Name, Amount: amount,
			Item: b.d.Items.Describe(data1), Raw: fmt.Sprintf("%x", d)})
	case subPlayerDrop:
		if len(d) < 0x18 {
			return
		}
		id := protocol.U32At(d, 8)
		it, ok := p.items[id]
		if !ok {
			it = gamedata.Described{Name: fmt.Sprintf("item %08X", id)}
		}
		p.Discarded++
		dr := &Drop{ID: id, T: t, Floor: int(protocol.U16At(d, 6)), X: protocol.F32At(d, 12), Z: protocol.F32At(d, 20), Source: p.Name, Item: it, Raw: fmt.Sprintf("%x", d)}
		b.drops[id] = dr
		b.h.Drops = append(b.h.Drops, dr)
		e := b.event(t, "discard", p, fmt.Sprintf("%s dropped %s", p.Name, b.itemName(it, 0)), 0)
		e.X, e.Z, e.Pos, e.Image = dr.X, dr.Z, true, it.Image
	case subPickUp:
		if len(d) < 0x0C {
			return
		}
		v := b.bySlot(int(protocol.U16At(d, 4)))
		if v == nil {
			v = p
		}
		id := protocol.U32At(d, 8)
		dr := b.drops[id]
		text := fmt.Sprintf("%s picked up item %08X", v.Name, id)
		if dr != nil && dr.PickedBy == 0 {
			dr.PickedBy, dr.PickedAt = v.Session, t
			text = fmt.Sprintf("%s picked up %s", v.Name, b.itemName(dr.Item, dr.Amount))
			if dr.Item.Kind != "Meseta" {
				v.items[id] = dr.Item
			}
		}
		v.PickedUp++
		e := b.event(t, "pickup", v, text, 0)
		if dr != nil {
			e.Image = dr.Item.Image
		}
	case subUseItem:
		if len(d) >= 8 {
			id := protocol.U32At(d, 4)
			if it, ok := p.items[id]; ok {
				b.event(t, "use", p, fmt.Sprintf("%s used %s", p.Name, it.Name), 0).Image = it.Image
			} else {
				b.event(t, "use", p, fmt.Sprintf("%s used item %08X", p.Name, id), 0)
			}
		}
	case subEquip, subUnequip:
		if len(d) >= 8 {
			id := protocol.U32At(d, 4)
			verb := map[byte]string{subEquip: "equipped", subUnequip: "unequipped"}[s.Num]
			name := fmt.Sprintf("item %08X", id)
			if it, ok := p.items[id]; ok {
				name = it.Name
			}
			b.event(t, "equip", p, fmt.Sprintf("%s %s %s", p.Name, verb, name), 0)
		}
	default:
		if pos, ok := s.Position(); ok {
			if v := b.bySlot(pos.ClientID); v != nil && v == p {
				b.move(t, v, pos)
			}
		}
	}
}

func (b *builder) drop(t float64, dr *Drop) {
	dr.T = t
	b.drops[dr.ID] = dr
	b.h.Drops = append(b.h.Drops, dr)
	text := fmt.Sprintf("%s dropped from %s", b.itemName(dr.Item, dr.Amount), dr.Source)
	e := b.event(t, "drop", nil, text, dr.Amount)
	e.Floor, e.X, e.Z, e.Pos, e.Image = dr.Floor, dr.X, dr.Z, true, dr.Item.Image
}

func (b *builder) setFloor(t float64, p *Player, floor int) {
	if floor == p.floor || floor < 0 || floor > 17 {
		return
	}
	b.addFloorTime(p, t)
	p.floor, p.posKnown, p.path = floor, false, nil
	b.event(t, "floor", p, fmt.Sprintf("%s went to %s", p.Name, protocol.FloorName(floor)), 0)
}

func (b *builder) move(t float64, p *Player, pos protocol.Position) {
	if pos.Floor >= 0 && pos.Floor != p.floor {
		b.setFloor(t, p, pos.Floor)
	}
	jump := false
	if p.posKnown {
		step := math.Hypot(float64(pos.X-p.x), float64(pos.Z-p.z))
		if step < maxStep {
			p.Distance += step
		} else {
			jump = true
		}
	}
	moved := !p.posKnown || math.Hypot(float64(pos.X-p.x), float64(pos.Z-p.z)) > 0
	p.x, p.z, p.posKnown = pos.X, pos.Z, true
	if p.path == nil || jump {
		p.path = &Path{Session: p.Session, Floor: p.floor}
		b.h.Paths = append(b.h.Paths, p.path)
		p.lastPt = -1
	}
	// Keep a sample every quarter second, and every stop.
	if moved && (t-p.lastPt >= 0.25 || pos.Floor >= 0) {
		p.path.Points = append(p.path.Points, [3]float32{float32(t), pos.X, pos.Z})
		p.lastPt = t
	}
}

func (b *builder) enemyHit(t float64, p *Player, h protocol.EnemyHit) {
	e := b.enemy(int(h.EnemyIndex), p.floor)
	if e.First < 0 {
		e.First = t
		b.h.Enemies = append(b.h.Enemies, e)
	}
	dmg := int(h.TotalDamage) - e.Damage
	if dmg < 0 {
		dmg = int(h.TotalDamage)
	}
	e.Damage = int(h.TotalDamage)
	if dmg > 0 {
		e.Hits++
		p.Hits++
		p.Damage += dmg
		b.event(t, "damage", p, fmt.Sprintf("%s hit %s for %d", p.Name, e.Name, dmg), dmg)
	}
	if h.Dead() && !e.Killed {
		e.Killed, e.KilledBy, e.KilledAt = true, p.Session, t
		p.Kills++
		b.event(t, "kill", p, fmt.Sprintf("%s defeated %s", p.Name, e.Name), 0)
	}
}

// enemy returns the record of enemy idx, creating it (named from the
// disc's enemy lists when they are loaded) the first time.
func (b *builder) enemy(idx, floor int) *Enemy {
	e := b.enemies[idx]
	if e == nil {
		e = &Enemy{Index: idx, Floor: floor, First: -1, Name: fmt.Sprintf("enemy #%d", idx)}
		if b.d.Enemies != nil && b.h.Room != nil {
			if fl, kind, ok := b.d.Enemies.Locate(b.sets, idx); ok {
				e.Name, e.Floor = b.d.Enemies.Name(kind, b.h.Room.Difficulty == 3), fl
			}
		}
		b.enemies[idx] = e
	}
	return e
}

func (b *builder) finish(last int64) {
	h := b.h
	h.End = time.UnixMilli(last)
	h.Seconds = b.sec(last)
	for _, p := range h.Players {
		b.addFloorTime(p, h.Seconds)
	}
	for floor, secs := range b.floorSec {
		f := Floor{Floor: floor, Name: protocol.FloorName(floor), Seconds: secs}
		if floor < len(mapgeo.Areas) && h.Room != nil {
			v := h.Room.Variations[floor]
			f.Layout, f.Entities, f.Key = int(v[0]), int(v[1]), mapgeo.Key(mapgeo.Areas[floor].ID, int(v[0]))
		}
		h.Floors = append(h.Floors, f)
	}
	sort.Slice(h.Floors, func(i, j int) bool { return h.Floors[i].Floor < h.Floors[j].Floor })
	for _, c := range b.traffic {
		h.Traffic = append(h.Traffic, c)
	}
	sort.Slice(h.Traffic, func(i, j int) bool {
		if h.Traffic[i].Count != h.Traffic[j].Count {
			return h.Traffic[i].Count > h.Traffic[j].Count
		}
		return h.Traffic[i].Key < h.Traffic[j].Key
	})
	if h.Players == nil {
		h.Players = []*Player{}
	}
	if h.Events == nil {
		h.Events = []Event{}
	}
	if h.Paths == nil {
		h.Paths = []*Path{}
	}
	if h.Drops == nil {
		h.Drops = []*Drop{}
	}
	if h.Enemies == nil {
		h.Enemies = []*Enemy{}
	}
}

// Summary is a recording's line in a list.
type Summary struct {
	recording.Info
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
	Seconds float64   `json:"seconds"`
	Closed  bool      `json:"closed"`
	Players []string  `json:"players"`
	Kills   int       `json:"kills"`
	Deaths  int       `json:"deaths"`
	Drops   int       `json:"drops"`
	Packets int       `json:"packets"`
	Error   string    `json:"error,omitempty"`
}

// Summarize shortens a history for a list.
func Summarize(info recording.Info, h *History) Summary {
	s := Summary{Info: info, Players: []string{}}
	if h == nil {
		return s
	}
	if h.Room != nil {
		s.Name, s.Created = h.Room.Name, h.Room.Created
	}
	s.Seconds, s.Closed, s.Drops, s.Packets = h.Seconds, h.Closed, len(h.Drops), h.Packets
	for _, p := range h.Players {
		s.Players = append(s.Players, p.Name)
		s.Kills += p.Kills
		s.Deaths += p.Deaths
	}
	return s
}
