package world

import (
	"encoding/hex"
	"fmt"
	"math"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bogoma/internal/gamedata"
	"bogoma/internal/obs"
	"bogoma/internal/protocol"
)

// ObserveSubcommands inspects game subcommands sent by p (inside 60/62/6C/6D)
// and updates position, combat and guild card telemetry. It never modifies the
// packet; the server forwards it unchanged.
func (w *World) ObserveSubcommands(p *Player, payload []byte, target *Player) {
	for _, sub := range protocol.SplitSubcommands(payload) {
		switch sub.Num {
		case protocol.SubEnemyState:
			if h, ok := sub.EnemyHit(); ok {
				w.enemyHit(p, h)
			}
		case protocol.SubHitMinor, protocol.SubHitMajor:
			if h, ok := sub.PlayerHit(); ok {
				w.playerHit(p, h)
			}
		case protocol.SubPlayerDied:
			w.playerDied(p, sub.ClientID())
		case protocol.SubPlayerRevived:
			w.combatEvent(p, CombatEvent{Kind: "revive", Player: w.nameOfClient(p, sub.ClientID())})
		case protocol.SubSetFloor, protocol.SubInterLevelWarp:
			if cid, floor, ok := sub.FloorChange(); ok {
				w.setFloor(p, cid, floor)
			}
		case protocol.SubDropItem, protocol.SubDropStacked:
			w.itemDropped(p, sub)
		case protocol.SubPlayerDrop:
			w.playerDropped(p, sub)
		case protocol.SubPickUp:
			w.pickedUp(p, sub)
		case protocol.SubSyncPlayer:
			w.playerSynced(p, sub)
		case protocol.SubSendGuildCard:
			if gc, ok := protocol.ParseGuildCard(sub.Data); ok {
				w.RecordGuildCard(p, target, gc)
			}
		default:
			if pos, ok := sub.Position(); ok {
				w.setPosition(p, pos)
			}
		}
	}
}

func (w *World) nameOfClient(p *Player, cid int) string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if p.room != nil && cid >= 0 && cid < len(p.room.Slots) && p.room.Slots[cid] != nil {
		return p.room.Slots[cid].Name()
	}
	return p.Name()
}

// enemyHit turns 6x0A into per-hit damage. The client reports the enemy's
// *cumulative* damage, so we diff against the last value we saw for that
// enemy in this room. The attacker is the client that sent the subcommand.
func (w *World) enemyHit(p *Player, h protocol.EnemyHit) {
	w.mu.Lock()
	r := p.room
	if r == nil || r.Kind != KindGame {
		w.mu.Unlock()
		return
	}
	prev := r.enemyDamage[h.EnemyIndex]
	alreadyDead := r.enemyDead[h.EnemyIndex]
	dmg := int(h.TotalDamage) - prev
	if dmg < 0 {
		dmg = int(h.TotalDamage)
	}
	r.enemyDamage[h.EnemyIndex] = int(h.TotalDamage)
	killed := h.Dead() && !r.enemyDead[h.EnemyIndex]
	if killed {
		r.enemyDead[h.EnemyIndex] = true
		p.Combat.Kills++
		w.tallyKillLocked(r, int(h.EnemyIndex))
		obs.Kills.Inc()
	}
	if !alreadyDead && !p.NPC {
		w.checkDamageLocked(p, r, h.EnemyIndex, prev, int(h.TotalDamage), killed)
	}
	if dmg > 0 {
		p.Combat.DamageDealt += dmg
		p.Combat.Hits++
	}
	room, floor := r.Label(), protocol.FloorName(p.Floor)
	name := w.enemyNameLocked(r, int(h.EnemyIndex))
	if killed {
		w.eventLocked(p, "kill", obs.A("enemy.index", int(h.EnemyIndex)), obs.A("enemy.name", name), obs.A("floor", protocol.FloorName(p.Floor)))
	}
	if w.Stats != nil && !p.Bot && (dmg > 0 || killed) {
		w.Stats.EnemyHit(p.GuildCard, r.ID, int(h.EnemyIndex), name, floor, dmg, killed)
	}
	w.mu.Unlock()
	label := fmt.Sprintf("enemy #%d", h.EnemyIndex)
	if name != "" {
		label = fmt.Sprintf("%s (#%d)", name, h.EnemyIndex)
	}
	if dmg > 0 {
		w.combatEvent(p, CombatEvent{Kind: "damage", Player: p.Name(), Room: room, Amount: dmg, Enemy: int(h.EnemyIndex), EnemyName: name, Floor: floor,
			Details: fmt.Sprintf("%s total %d", label, h.TotalDamage)})
	}
	if killed {
		w.combatEvent(p, CombatEvent{Kind: "kill", Player: p.Name(), Room: room, Enemy: int(h.EnemyIndex), EnemyName: name, Floor: floor,
			Details: label + " defeated"})
	}
}

func (w *World) playerHit(p *Player, h protocol.PlayerHit) {
	w.mu.Lock()
	victim := p
	if p.room != nil && h.ClientID >= 0 && h.ClientID < len(p.room.Slots) && p.room.Slots[h.ClientID] != nil {
		victim = p.room.Slots[h.ClientID]
	}
	// The hit only carries the HP left, so damage is the drop since the last
	// report. The first report has nothing to compare with.
	dmg := 0
	if victim.HPKnown && victim.CurrentHP > int(h.CurrentHP) {
		dmg = victim.CurrentHP - int(h.CurrentHP)
	}
	victim.CurrentHP, victim.HPKnown = int(h.CurrentHP), true
	victim.Combat.TimesHit++
	victim.Combat.DamageTaken += dmg
	if w.Stats != nil && !victim.Bot {
		w.Stats.Hurt(victim.GuildCard, dmg)
	}
	room, floor := victim.room.Label(), protocol.FloorName(victim.Floor)
	w.mu.Unlock()
	w.combatEvent(victim, CombatEvent{Kind: "hit", Player: victim.Name(), Room: room, Amount: dmg, Floor: floor,
		Details: fmt.Sprintf("HP now %d", h.CurrentHP)})
}

func (w *World) playerDied(p *Player, cid int) {
	w.mu.Lock()
	victim := p
	if p.room != nil && cid >= 0 && cid < len(p.room.Slots) && p.room.Slots[cid] != nil {
		victim = p.room.Slots[cid]
	}
	victim.Combat.Deaths++
	obs.Deaths.Inc()
	w.eventLocked(victim, "death", obs.A("floor", protocol.FloorName(victim.Floor)))
	victim.CurrentHP, victim.HPKnown = 0, true
	if w.Stats != nil && !victim.Bot {
		w.Stats.Died(victim.GuildCard, protocol.FloorName(victim.Floor))
	}
	room, floor := victim.room.Label(), protocol.FloorName(victim.Floor)
	w.mu.Unlock()
	w.combatEvent(victim, CombatEvent{Kind: "death", Player: victim.Name(), Room: room, Floor: floor})
}

func (w *World) setFloor(p *Player, cid, floor int) {
	w.mu.Lock()
	target := p
	if p.room != nil && cid >= 0 && cid < len(p.room.Slots) && p.room.Slots[cid] != nil {
		target = p.room.Slots[cid]
	}
	changed := target.Floor != floor
	if target.room != nil && target.room.Kind == KindGame {
		target.Floor = floor
		if changed {
			target.posKnown = false
			if w.Stats != nil && !target.Bot {
				w.Stats.Floor(target.GuildCard, protocol.FloorName(floor))
			}
		}
	}
	w.mu.Unlock()
	if changed {
		w.Broker.Publish(EvSession, map[string]any{"action": "floor", "session": target.SessionID, "floor": protocol.FloorName(floor)})
	}
}

func (w *World) setPosition(p *Player, pos protocol.Position) {
	w.mu.Lock()
	if pos.ClientID == p.ClientID {
		inGame := p.room != nil && p.room.Kind == KindGame
		if pos.Floor >= 0 && inGame && pos.Floor != p.Floor {
			p.Floor, p.posKnown = pos.Floor, false
			if w.Stats != nil && !p.Bot {
				w.Stats.Floor(p.GuildCard, protocol.FloorName(p.Floor))
			}
		}
		if inGame && p.posKnown && !p.NPC {
			w.checkMoveLocked(p, pos)
		} else if inGame && !p.NPC {
			p.mv = moveRef{}
		}
		// Distance moved: steps between position reports on one floor.
		// Bigger jumps are warps and floor changes, not movement.
		if inGame && p.posKnown && w.Stats != nil && !p.Bot {
			dx, dz := float64(pos.X-p.X), float64(pos.Z-p.Z)
			if d := math.Hypot(dx, dz); d > 0 && d < maxStep {
				w.Stats.Moved(p.GuildCard, protocol.FloorName(p.Floor), d)
			}
		}
		p.X, p.Z, p.posKnown = pos.X, pos.Z, true
		if !math.IsNaN(float64(pos.Y)) {
			p.Y = pos.Y
		}
		w.recordTrackLocked(p)
	}
	w.mu.Unlock()
}

// maxStep is the largest move between two position reports counted as
// walking or running (a run report comes every few frames; telepipes and
// warps jump much further).
const maxStep = 150

// enemyNameLocked names enemy index in game r from the disc's enemy lists,
// or "" when unknown (no disc data, or a quest's own enemies).
func (w *World) enemyNameLocked(r *Room, index int) string {
	kind, ok := w.enemyKindLocked(r, index)
	if !ok {
		return ""
	}
	return w.enemies.Load().Name(kind, r.Difficulty == 3)
}

// enemyKindLocked finds which kind of enemy (the bestiary's index, which
// the drop tables use too) index is in game r.
func (w *World) enemyKindLocked(r *Room, index int) (int, bool) {
	b := w.enemies.Load()
	if b == nil || r.QuestID != "" {
		return 0, false
	}
	var sets []gamedata.FloorSet
	for _, fl := range r.floorLayouts() {
		sets = append(sets, gamedata.FloorSet{Floor: fl.Floor, Area: fl.Area, Layout: fl.Layout, Entities: fl.Entities})
	}
	_, kind, ok := b.Locate(sets, index)
	return kind, ok
}

func (w *World) combatEvent(p *Player, e CombatEvent) {
	e.Time = time.Now()
	w.mu.Lock()
	if p.room != nil && e.RoomID == 0 {
		e.RoomID = p.room.ID
	}
	w.recordMapEventLocked(p, e)
	w.combat = append(w.combat, e)
	if len(w.combat) > maxCombat {
		w.combat = w.combat[len(w.combat)-maxCombat:]
	}
	w.mu.Unlock()
	w.Broker.Publish(EvCombat, e)
}

// ---------------------------------------------------------------------------
// Packet log

// PacketRecord is one logged packet.
//
// Hex holds the decrypted packet as it was framed: the 4-byte header followed
// by the payload (cut at maxDump bytes, see Truncated), with credentials
// overwritten. Fields annotate byte ranges of Hex (offsets from the header),
// so the dashboard can show each byte next to what it means.
type PacketRecord struct {
	Seq     uint64    `json:"seq"`
	Time    time.Time `json:"time"`
	Session int       `json:"session"`
	Dir     string    `json:"dir"` // C->S (server received) or S->C (server sent)
	Command byte      `json:"command"`
	Flag    byte      `json:"flag"`
	Size    int       `json:"size"`
	Name    string    `json:"name"`
	Hex     string    `json:"hex"`

	Truncated bool             `json:"truncated,omitempty"`
	Summary   string           `json:"summary"`
	Fields    []protocol.Field `json:"fields,omitempty"`
	More      bool             `json:"more_fields,omitempty"`

	PacketContext
}

// PacketContext says where a packet was in the world: whose connection it
// crossed, where that player was, and (for forwarded data) who it came from.
type PacketContext struct {
	Player   string `json:"player"`
	Stage    string `json:"stage"`
	Ship     int    `json:"ship"` // -1 at the login gate
	Block    int    `json:"block"`
	RoomID   uint32 `json:"room_id,omitempty"`
	Room     string `json:"room,omitempty"`
	From     int    `json:"from,omitempty"` // session whose data the server forwarded (0: the server's own)
	FromName string `json:"from_name,omitempty"`
}

// maxDump bounds the hex kept per packet. A quest chunk (13) is 0x418 bytes
// and fits; 61 character data (0x4F4) is cut short.
const maxDump = 0x420

// PacketLog keeps a ring buffer of recent packets plus rate counters.
type PacketLog struct {
	mu       sync.Mutex
	records  []PacketRecord
	size     int
	seq      uint64
	total    atomic.Uint64
	bytes    atomic.Uint64
	rate     atomic.Uint64 // packets in the last full second
	enabled  atomic.Bool   // capture hex dumps into the ring
	stream   atomic.Bool   // always publish each packet on the broker
	watchers atomic.Int32  // open live packet views (they also turn publishing on)
	broker   *Broker
	lastTick uint64
}

// NewPacketLog creates a log with capacity n.
func NewPacketLog(n int, b *Broker) *PacketLog {
	if n <= 0 {
		n = 500
	}
	l := &PacketLog{size: n, broker: b}
	l.enabled.Store(true)
	go l.sampler()
	return l
}

func (l *PacketLog) sampler() {
	t := time.NewTicker(time.Second)
	for range t.C {
		total := l.total.Load()
		l.rate.Store(total - l.lastTick)
		l.lastTick = total
	}
}

// SetEnabled toggles capture; SetStreaming toggles live SSE streaming.
func (l *PacketLog) SetEnabled(on bool)   { l.enabled.Store(on) }
func (l *PacketLog) SetStreaming(on bool) { l.stream.Store(on) }
func (l *PacketLog) Enabled() bool        { return l.enabled.Load() }
func (l *PacketLog) Streaming() bool      { return l.stream.Load() || l.watchers.Load() > 0 }
func (l *PacketLog) Rate() uint64         { return l.rate.Load() }
func (l *PacketLog) Total() uint64        { return l.total.Load() }
func (l *PacketLog) Bytes() uint64        { return l.bytes.Load() }

// Watch registers a live viewer: while at least one is registered, every
// captured packet is published as an EvPacket event. Call the returned
// function when the viewer goes away.
func (l *PacketLog) Watch() (unwatch func()) {
	l.watchers.Add(1)
	var once sync.Once
	return func() { once.Do(func() { l.watchers.Add(-1) }) }
}

// Record logs one packet with no world context (tests, tools).
func (l *PacketLog) Record(session int, dir protocol.Direction, p protocol.Packet) {
	l.RecordContext(session, dir, p, PacketContext{Ship: -1})
}

// RecordContext logs one packet together with where it happened.
func (l *PacketLog) RecordContext(session int, dir protocol.Direction, p protocol.Packet, ctx PacketContext) {
	l.total.Add(1)
	l.bytes.Add(uint64(len(p.Payload) + protocol.HeaderSize))
	if !l.enabled.Load() {
		return
	}
	name := protocol.CommandName(p.Command)
	if (p.Command == protocol.CmdGameCommand || p.Command == protocol.CmdTargetCommand ||
		p.Command == protocol.CmdLargeBcast || p.Command == protocol.CmdLargeTarget) && len(p.Payload) > 0 {
		sub := protocol.SubcommandName(p.Payload[0])
		if sub == "" {
			sub = fmt.Sprintf("6x%02X", p.Payload[0])
		}
		name = fmt.Sprintf("%s/%s", name, sub)
	}
	desc := protocol.Describe(dir, p)
	raw := protocol.RawPacket(p)
	for _, s := range desc.Secret {
		for i := s.Off; i < s.Off+s.Len && i < len(raw); i++ {
			if raw[i] != 0 {
				raw[i] = '*'
			}
		}
	}
	rec := PacketRecord{Time: time.Now(), Session: session, Dir: dir.String(), Command: p.Command, Flag: p.Flag,
		Size: len(raw), Name: name, Summary: desc.Summary, Fields: desc.Fields, More: desc.More, PacketContext: ctx}
	if len(raw) > maxDump {
		raw, rec.Truncated = raw[:maxDump], true
	}
	rec.Hex = hex.EncodeToString(raw)
	l.mu.Lock()
	l.seq++
	rec.Seq = l.seq
	l.records = append(l.records, rec)
	if len(l.records) > l.size {
		l.records = l.records[len(l.records)-l.size:]
	}
	l.mu.Unlock()
	if l.Streaming() {
		l.broker.Publish(EvPacket, rec)
	}
}

// RecordPacket logs a packet that crossed p's connection. relayedFrom is the
// session ID of the client whose data the server forwarded, or 0.
func (w *World) RecordPacket(p *Player, dir protocol.Direction, pkt protocol.Packet, relayedFrom int) {
	if w.Recorder != nil && relayedFrom == 0 {
		// Forwarded packets are on disk already, as their sender's.
		w.mu.RLock()
		var room uint32
		if p.room != nil && p.room.Kind == KindGame {
			room = p.room.ID
		}
		w.mu.RUnlock()
		w.Recorder.Packet(room, p.SessionID, dir, pkt)
	}
	if !w.Packets.Enabled() {
		w.Packets.RecordContext(p.SessionID, dir, pkt, PacketContext{})
		return
	}
	w.mu.RLock()
	ctx := PacketContext{Player: p.Name(), Stage: p.Stage, Ship: p.Ship, Block: p.Block}
	if p.room != nil {
		ctx.RoomID, ctx.Room = p.room.ID, p.room.Label()
	}
	if relayedFrom != 0 {
		ctx.From = relayedFrom
		if o, ok := w.players[relayedFrom]; ok {
			ctx.FromName = o.Name()
		}
	}
	w.mu.RUnlock()
	w.Packets.RecordContext(p.SessionID, dir, pkt, ctx)
}

// Recent returns up to n most recent records.
func (l *PacketLog) Recent(n int) []PacketRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	if n <= 0 || n > len(l.records) {
		n = len(l.records)
	}
	return append([]PacketRecord(nil), l.records[len(l.records)-n:]...)
}

// ---------------------------------------------------------------------------
// Snapshots for the dashboard

// PlayerView is the JSON shape of a player on the dashboard.
type PlayerView struct {
	SessionID int                  `json:"session_id"`
	Addr      string               `json:"addr"`
	Connected string               `json:"connected"`
	Stage     string               `json:"stage"`
	GuildCard uint32               `json:"guild_card"`
	Name      string               `json:"name"`
	Class     string               `json:"class"`
	SectionID string               `json:"section_id"`
	Level     uint32               `json:"level"`
	EXP       uint32               `json:"exp"`
	Meseta    uint32               `json:"meseta"`
	Stats     map[string]uint16    `json:"stats"`
	HP        *int                 `json:"current_hp"` // nil until the client reports HP
	Items     []string             `json:"items"`
	Ship      int                  `json:"ship"`
	Block     int                  `json:"block"`
	Room      string               `json:"room"`
	RoomID    uint32               `json:"room_id,omitempty"`
	ClientID  int                  `json:"client_id"`
	Floor     string               `json:"floor"`
	Position  [3]float32           `json:"position"`
	Combat    Combat               `json:"combat"`
	Bot       bool                 `json:"bot"`
	NPC       bool                 `json:"npc,omitempty"`  // a server-side bot
	Look      *protocol.Appearance `json:"look,omitempty"` // character-creation look
	Net       *NetStats            `json:"net,omitempty"`  // ping round trips (net.go); nil before the first ping
}

// PlayerView renders one player (takes the read lock).
func (w *World) PlayerView(p *Player) PlayerView {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.playerViewLocked(p)
}

func (w *World) playerViewLocked(p *Player) PlayerView {
	v := PlayerView{SessionID: p.SessionID, Addr: p.Addr, Connected: time.Since(p.ConnectedAt).Round(time.Second).String(),
		Stage: p.Stage, GuildCard: p.GuildCard, Name: p.Name(), Ship: p.Ship, Block: p.Block, Room: p.room.Label(),
		RoomID: p.room.id(), ClientID: p.ClientID, Floor: protocol.FloorName(p.Floor), Position: [3]float32{p.X, p.Y, p.Z}, Combat: p.Combat,
		Bot: p.Bot, NPC: p.NPC, Net: p.Net.view()}
	if p.HPKnown {
		hp := p.CurrentHP
		v.HP = &hp
	}
	if p.HasChar {
		c := p.Char
		v.Class, v.SectionID, v.Level, v.EXP, v.Meseta = c.ClassName(), c.SectionIDName(), c.Level, c.EXP, c.Meseta
		v.Stats = map[string]uint16{"ATP": c.ATP, "MST": c.MST, "EVP": c.EVP, "HP stat": c.HP, "DFP": c.DFP, "ATA": c.ATA, "LCK": c.LCK}
		look := c.Look
		v.Look = &look
		for _, it := range c.Items {
			s := strings.ToUpper(hex.EncodeToString(it.Data1[:6]))
			if it.Equipped {
				s += " (E)"
			}
			v.Items = append(v.Items, s)
		}
	}
	return v
}

// RoomView is a lobby/game on the dashboard.
type RoomView struct {
	ID         uint32   `json:"id"`
	Kind       RoomKind `json:"kind"`
	Label      string   `json:"label"`
	Ship       int      `json:"ship"`
	Block      int      `json:"block"`
	Difficulty string   `json:"difficulty"`
	Quest      string   `json:"quest"`
	Leader     int      `json:"leader"`
	Members    []string `json:"members"`
	Sessions   []int    `json:"sessions"` // session IDs of the members, in slot order
	Name       string   `json:"name"`
	Number     int      `json:"number,omitempty"` // lobby number
	Age        string   `json:"age"`
}

// Leaderboard row.
type LeaderRow struct {
	Name   string `json:"name"`
	Online bool   `json:"online"`
	Combat
}

// Snapshot is everything the dashboard shows.
type Snapshot struct {
	Time        time.Time           `json:"time"`
	Uptime      string              `json:"uptime"`
	Players     []PlayerView        `json:"players"`
	Rooms       []RoomView          `json:"rooms"`
	Chat        []ChatEntry         `json:"chat"`
	Combat      []CombatEvent       `json:"combat"`
	Leaderboard []LeaderRow         `json:"leaderboard"`
	GuildCards  []GuildCardRecord   `json:"guild_cards"`
	Exchanges   []GuildCardExchange `json:"guild_card_exchanges"`
	Runtime     RuntimeStats        `json:"runtime"`
}

// RuntimeStats are Go runtime numbers for the telemetry tab.
type RuntimeStats struct {
	HeapAllocMB   float64 `json:"heap_alloc_mb"`
	HeapSysMB     float64 `json:"heap_sys_mb"`
	SysMB         float64 `json:"sys_mb"`
	NumGC         uint32  `json:"num_gc"`
	Goroutines    int     `json:"goroutines"`
	PacketsPerSec uint64  `json:"packets_per_sec"`
	PacketsTotal  uint64  `json:"packets_total"`
	BytesTotal    uint64  `json:"bytes_total"`
	SSEClients    int     `json:"sse_clients"`
	PacketLogOn   bool    `json:"packet_log_on"`
	PacketStream  bool    `json:"packet_stream"`
}

var difficultyNames = []string{"Normal", "Hard", "Very Hard", "Ultimate"}

// Runtime samples runtime.MemStats.
func (w *World) Runtime() RuntimeStats {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	mb := func(b uint64) float64 { return math.Round(float64(b)/1048576*100) / 100 }
	return RuntimeStats{HeapAllocMB: mb(m.HeapAlloc), HeapSysMB: mb(m.HeapSys), SysMB: mb(m.Sys), NumGC: m.NumGC,
		Goroutines: runtime.NumGoroutine(), PacketsPerSec: w.Packets.Rate(), PacketsTotal: w.Packets.Total(),
		BytesTotal: w.Packets.Bytes(), SSEClients: w.Broker.Subscribers(), PacketLogOn: w.Packets.Enabled(), PacketStream: w.Packets.Streaming()}
}

// Snapshot returns a consistent copy of the world for the dashboard.
func (w *World) Snapshot() Snapshot {
	w.mu.RLock()
	s := Snapshot{Time: time.Now(), Uptime: time.Since(w.started).Round(time.Second).String()}
	ids := make([]int, 0, len(w.players))
	for id := range w.players {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		p := w.players[id]
		s.Players = append(s.Players, w.playerViewLocked(p))
		if p.HasChar {
			s.Leaderboard = append(s.Leaderboard, LeaderRow{Name: p.Name(), Online: true, Combat: addCombat(w.retired[p.Name()], p.Combat)})
		}
	}
	online := map[string]bool{}
	for _, r := range s.Leaderboard {
		online[r.Name] = true
	}
	for name, c := range w.retired {
		if !online[name] {
			s.Leaderboard = append(s.Leaderboard, LeaderRow{Name: name, Combat: c})
		}
	}
	for _, r := range w.rooms {
		if len(r.Members()) == 0 {
			continue
		}
		rv := RoomView{ID: r.ID, Kind: r.Kind, Label: r.Label(), Ship: r.Ship, Block: r.Block, Quest: r.QuestID, Name: r.Name, Number: r.Number,
			Leader: r.Leader, Age: time.Since(r.Created).Round(time.Second).String()}
		if r.Kind == KindGame && int(r.Difficulty) < len(difficultyNames) {
			rv.Difficulty = difficultyNames[r.Difficulty]
		}
		for _, m := range r.Members() {
			rv.Members = append(rv.Members, fmt.Sprintf("%d:%s", m.ClientID, m.Name()))
			rv.Sessions = append(rv.Sessions, m.SessionID)
		}
		s.Rooms = append(s.Rooms, rv)
	}
	sort.Slice(s.Rooms, func(i, j int) bool { return s.Rooms[i].ID < s.Rooms[j].ID })
	sort.Slice(s.Leaderboard, func(i, j int) bool { return s.Leaderboard[i].DamageDealt > s.Leaderboard[j].DamageDealt })
	s.Chat = append([]ChatEntry(nil), w.chat...)
	s.Combat = append([]CombatEvent(nil), w.combat...)
	s.Exchanges = append([]GuildCardExchange(nil), w.exchanges...)
	for _, c := range w.cards {
		s.GuildCards = append(s.GuildCards, *c)
	}
	sort.Slice(s.GuildCards, func(i, j int) bool { return s.GuildCards[i].GuildCard < s.GuildCards[j].GuildCard })
	w.mu.RUnlock()
	s.Runtime = w.Runtime()
	return s
}
