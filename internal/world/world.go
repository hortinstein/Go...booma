// Package world is BoGoma's single source of truth for live state: who is
// connected, which ship/block/lobby/game they are in, their characters, and
// combat/chat/guild-card activity.
//
// Concurrency model: one sync.RWMutex guards everything in World. Each client
// connection runs in its own goroutine and calls World methods; the dashboard
// reads consistent snapshots via Snapshot(). Methods never perform network I/O
// while holding the lock — instead they return the list of players to notify,
// and the caller sends packets after the lock is released. Every state change
// is also published on the Broker so the dashboard can stream it live.
package world

import (
	"bogoma/internal/obs"
	"errors"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"bogoma/internal/gamedata"
	"bogoma/internal/protocol"
	"bogoma/internal/recording"
	"bogoma/internal/stats"
)

// Sender is implemented by a client session; the world uses it only to hand
// recipients back to the server, never to send while locked.
type Sender interface {
	Send(cmd, flag byte, payload []byte) error
}

// Combat holds per-player combat counters.
type Combat struct {
	DamageDealt int `json:"damage_dealt"`
	Hits        int `json:"hits"`
	Kills       int `json:"kills"`
	DamageTaken int `json:"damage_taken"`
	TimesHit    int `json:"times_hit"`
	Deaths      int `json:"deaths"`
}

// Player is one connected client.
type Player struct {
	SessionID   int       `json:"session_id"`
	Addr        string    `json:"addr"`
	ConnectedAt time.Time `json:"connected_at"`
	Stage       string    `json:"stage"` // login, ship, block, lobby, game
	Serial      string    `json:"serial"`
	GuildCard   uint32    `json:"guild_card"`
	Ship        int       `json:"ship"`  // index into config ships, -1 none
	Block       int       `json:"block"` // 1-based, 0 none
	ClientID    int       `json:"client_id"`
	Floor       int       `json:"floor"`
	X, Y, Z     float32   `json:"-"`
	// CurrentHP is the last HP the client reported (6x4B/6x4C hits, 0 on
	// death). The character data only carries the HP *stat*, not the HP pool
	// (a level 1 HUmar has HP stat 20 but 40 max HP), so until the client
	// reports a hit the value is unknown.
	CurrentHP int                `json:"current_hp"`
	HPKnown   bool               `json:"hp_known"`
	HasChar   bool               `json:"has_character"`
	Char      protocol.Character `json:"-"`
	Combat    Combat             `json:"combat"`
	Bot       bool               `json:"bot"` // set for the mock client (by character name prefix) and server bots
	// NPC is set for server-side bots (internal/bots): no Dreamcast, the
	// server sends their packets.
	NPC bool `json:"npc"`

	// PickedUp lists items picked up this connection (6x59), newest last.
	PickedUp []PickedItem `json:"-"`

	posKnown bool // X/Z hold a position on Floor (for distance moved)

	// mv is the movement check's reference point (checks.go).
	mv moveRef
	// flagged is when each check last flagged this player, to keep one
	// burst of reports from filling the list.
	flagged map[string]time.Time

	// Net is the connection's measured round trip time (net.go).
	Net NetStats `json:"-"`

	span      *obs.Span // the connection's trace span (net.go)
	phase     *obs.Span // the current stage's span
	phaseName string
	phaseRoom uint32

	room   *Room
	sender Sender
}

// Room returns the player's current lobby/game (may be nil). Caller must hold
// the world lock or accept a racy read.
func (p *Player) Room() *Room { return p.room }

// SendTo is a helper the server uses for recipients returned by World.
func (p *Player) Send(cmd, flag byte, payload []byte) error {
	if p.sender == nil {
		return errors.New("no sender")
	}
	return p.sender.Send(cmd, flag, payload)
}

// RelaySender is implemented by senders that can tag forwarded data with its
// origin for the packet inspector (see protocol.PacketHook).
type RelaySender interface {
	SendFrom(from int, cmd, flag byte, payload []byte) error
}

// Relay sends data that originated with another player (from may be nil).
func (p *Player) Relay(from *Player, cmd, flag byte, payload []byte) error {
	if rs, ok := p.sender.(RelaySender); ok && from != nil {
		return rs.SendFrom(from.SessionID, cmd, flag, payload)
	}
	return p.Send(cmd, flag, payload)
}

// Name returns the character name or a placeholder.
func (p *Player) Name() string {
	if p.HasChar && p.Char.Name != "" {
		return p.Char.Name
	}
	return fmt.Sprintf("Session%d", p.SessionID)
}

// LobbyPlayer converts to the protocol form used in join commands.
func (p *Player) LobbyPlayer() protocol.LobbyPlayer {
	raw := p.Char.Raw
	if len(raw) == 0 {
		raw = protocol.NewCharacterRaw(p.Name(), 0, 0, 1, 0)
	}
	return protocol.LobbyPlayer{ClientID: p.ClientID, GuildCard: p.GuildCard, Name: p.Name(), Raw: raw}
}

// RoomKind distinguishes lobbies (Pioneer 2 lobby, up to 12) from games (team
// rooms on Ragol, up to 4).
type RoomKind string

const (
	KindLobby RoomKind = "lobby"
	KindGame  RoomKind = "game"
)

// Room is a lobby or a game.
type Room struct {
	ID         uint32
	Kind       RoomKind
	Ship       int
	Block      int
	Number     int // lobby number (1-15) for lobbies
	Name       string
	Password   string
	Difficulty byte
	SectionID  byte
	Seed       uint32
	Variations protocol.Variations // map layouts per floor, sent in 64
	Leader     int
	QuestID    string
	Created    time.Time
	Slots      []*Player

	// enemy damage bookkeeping for telemetry: enemy index -> last total damage
	enemyDamage map[uint16]int
	enemyDead   map[uint16]bool

	// items lying on the floors (items.go), by item ID
	drops map[uint32]*FloorDrop
	// item IDs the leader has announced with 6x5F (items.go): one seen
	// twice is a duplicated item
	dropIDs map[uint32]bool
	// nextItemID numbers items the server drops (bots); see ServerDrop
	nextItemID uint32

	// match map (roommap.go): per-floor position samples and combat events,
	// and the names of every session that has been in the room
	tracks map[int]*floorTrack
	names  map[int]string
	seq    int64 // last sample number handed out
}

func (r *Room) id() uint32 {
	if r == nil {
		return 0
	}
	return r.ID
}

// Members returns non-nil slots.
func (r *Room) Members() []*Player {
	var out []*Player
	for _, p := range r.Slots {
		if p != nil {
			out = append(out, p)
		}
	}
	return out
}

func (r *Room) count() int { return len(r.Members()) }

// ChatEntry is one chat line.
type ChatEntry struct {
	Time    time.Time `json:"time"`
	Room    string    `json:"room"`
	RoomID  uint32    `json:"room_id,omitempty"`
	From    string    `json:"from"`
	GC      uint32    `json:"guild_card"`
	Message string    `json:"message"`
}

// GuildCardRecord is a guild card known to the server.
type GuildCardRecord struct {
	GuildCard   uint32    `json:"guild_card"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	SectionID   string    `json:"section_id"`
	Class       string    `json:"class"`
	SentTo      []string  `json:"sent_to"`
	LastSeen    time.Time `json:"last_seen"`
}

// GuildCardExchange records one 6x06 send.
type GuildCardExchange struct {
	Time time.Time `json:"time"`
	From string    `json:"from"`
	To   string    `json:"to"`
	GC   uint32    `json:"guild_card"`
}

// CombatEvent is one telemetry item.
type CombatEvent struct {
	Time   time.Time `json:"time"`
	Kind   string    `json:"kind"` // damage, kill, hit, death, revive, pickup
	Player string    `json:"player"`
	Room   string    `json:"room"`
	RoomID uint32    `json:"room_id,omitempty"`
	Amount int       `json:"amount"`
	Enemy  int       `json:"enemy"`
	// EnemyName is the enemy's kind from the disc's enemy lists ("" unknown).
	EnemyName string `json:"enemy_name,omitempty"`
	Item      string `json:"item,omitempty"` // pickups: what was picked up
	Floor     string `json:"floor"`
	Details   string `json:"details"`
}

// World is the shared state.
type World struct {
	mu          sync.RWMutex
	Broker      *Broker
	Packets     *PacketLog
	GuildCards  *GuildCardRegistry // in memory by default; main loads data/guild_cards.json
	nextSession int
	nextRoomID  uint32
	players     map[int]*Player
	rooms       map[uint32]*Room
	lobbies     map[[3]int]*Room
	chat        []ChatEntry
	combat      []CombatEvent
	exchanges   []GuildCardExchange
	cards       map[uint32]*GuildCardRecord
	retired     map[string]Combat // combat totals of disconnected characters, by name
	dropLog     []*DropRecord     // recent drops server-wide, oldest first (items.go)
	dropSeq     int
	tally       map[tallyKey]*DropTally // kills and enemy drops per table (dropstats.go)
	started     time.Time

	// Stats keeps persistent per-character statistics; nil keeps none.
	// It is called with w.mu held (it never calls back into the world).
	Stats *stats.Store
	// Recorder saves every packet to data/sessions; nil saves nothing.
	Recorder *recording.Recorder
	enemies  atomic.Pointer[gamedata.Bestiary] // enemy names by index; nil without disc data

	enemyStats atomic.Pointer[gamedata.EnemyStatsFile] // enemy HP for checks.go; nil without disc data
	flags      []Flag                                  // checks.go
	items      atomic.Pointer[gamedata.Catalog]        // item names; nil without disc data
}

// SetBestiary supplies the enemy lists extracted from the disc, which name
// the enemies players hit. Safe to call while serving.
func (w *World) SetBestiary(b *gamedata.Bestiary) { w.enemies.Store(b) }

const (
	maxChat     = 300
	maxCombat   = 500
	maxExchange = 200
	LobbySlots  = 12
	GameSlots   = 4
)

// New creates an empty world.
func New(packetLogSize int) *World {
	b := NewBroker()
	return &World{
		Broker:      b,
		Packets:     NewPacketLog(packetLogSize, b),
		nextSession: 1,
		nextRoomID:  1,
		GuildCards:  NewGuildCardRegistry(),
		players:     map[int]*Player{},
		rooms:       map[uint32]*Room{},
		lobbies:     map[[3]int]*Room{},
		cards:       map[uint32]*GuildCardRecord{},
		started:     time.Now(),
	}
}

// ---------------------------------------------------------------------------
// Sessions

// AddPlayer registers a new connection and returns its Player.
func (w *World) AddPlayer(addr string, s Sender) *Player {
	w.mu.Lock()
	p := &Player{SessionID: w.nextSession, Addr: addr, ConnectedAt: time.Now(), Stage: "login", Ship: -1, sender: s, Floor: 15}
	w.nextSession++
	w.players[p.SessionID] = p
	w.mu.Unlock()
	w.Broker.Publish(EvSession, map[string]any{"action": "connect", "session": p.SessionID, "addr": addr})
	return p
}

// AssignGuildCard gives the player the guild card number for their identity
// (see guildcards.go). It is the same for the same character on every login.
// The number the client sent is not trusted: a fresh client sends "unset",
// and a client within a session sends back what we assigned anyway.
func (w *World) AssignGuildCard(p *Player, id GuildCardIdentity) (uint32, error) {
	gc, err := w.GuildCards.Assign(id) // file I/O: outside w.mu
	w.mu.Lock()
	p.Serial = id.Serial
	p.GuildCard = gc
	p.span.Set("player.guild_card", gc)
	w.mu.Unlock()
	return gc, err
}

// UnsetGuildCard reports whether a guild card number sent by a client means
// "none yet". A fresh PSO Ver.2 save sends 0x0000FFFF; other versions use 0 or
// 0xFFFFFFFF.
func UnsetGuildCard(gc uint32) bool {
	return gc == 0 || gc == 0xFFFF || gc == 0xFFFFFFFF
}

// SetStage updates the coarse connection stage shown on the dashboard.
func (w *World) SetStage(p *Player, stage string, ship, block int) {
	w.mu.Lock()
	p.Stage = stage
	w.phaseLocked(p, stage, 0)
	if ship >= 0 {
		p.Ship = ship
	}
	if block > 0 {
		p.Block = block
	}
	w.mu.Unlock()
	w.Broker.Publish(EvSession, map[string]any{"action": "stage", "session": p.SessionID, "stage": stage})
}

// SetCharacter stores parsed 61 data.
func (w *World) SetCharacter(p *Player, c protocol.Character) {
	w.mu.Lock()
	p.Char = c
	p.HasChar = true
	p.Bot = p.NPC || (len(c.Name) >= 3 && c.Name[:3] == "Bot")
	gc := p.GuildCard
	p.span.Set("player.name", c.Name)
	p.span.Set("player.class", c.ClassName())
	p.span.Set("player.level", int(c.Level))
	w.mu.Unlock()
	if w.Stats != nil && !p.Bot {
		w.Stats.Character(gc, c)
	}
	w.Broker.Publish(EvCharacter, w.PlayerView(p))
}

// RemovePlayer drops a disconnected client and returns its leave notification.
func (w *World) RemovePlayer(p *Player) LeaveResult {
	res := w.LeaveRoom(p)
	if w.Stats != nil {
		w.Stats.Logout(p.GuildCard)
	}
	w.mu.Lock()
	delete(w.players, p.SessionID)
	p.phase.End()
	p.span.End()
	obs.SessionSeconds.Observe(time.Since(p.ConnectedAt).Seconds())
	if p.HasChar && p.Combat != (Combat{}) {
		if w.retired == nil {
			w.retired = map[string]Combat{}
		}
		w.retired[p.Name()] = addCombat(w.retired[p.Name()], p.Combat)
	}
	w.mu.Unlock()
	w.Broker.Publish(EvSession, map[string]any{"action": "disconnect", "session": p.SessionID, "name": p.Name()})
	return res
}

func addCombat(a, b Combat) Combat {
	return Combat{DamageDealt: a.DamageDealt + b.DamageDealt, Hits: a.Hits + b.Hits, Kills: a.Kills + b.Kills,
		DamageTaken: a.DamageTaken + b.DamageTaken, TimesHit: a.TimesHit + b.TimesHit, Deaths: a.Deaths + b.Deaths}
}

// ---------------------------------------------------------------------------
// Rooms

// LeaveResult tells the server whom to notify when a player leaves a room.
type LeaveResult struct {
	Room      *Room
	ClientID  int
	Leader    int
	Remaining []*Player
}

// LeaveRoom removes p from its current room (if any).
func (w *World) LeaveRoom(p *Player) LeaveResult {
	w.mu.Lock()
	r := p.room
	if r == nil {
		w.mu.Unlock()
		return LeaveResult{}
	}
	res := LeaveResult{Room: r, ClientID: p.ClientID}
	r.Slots[p.ClientID] = nil
	p.room = nil
	p.posKnown = false
	if w.Stats != nil {
		w.Stats.Left(p.GuildCard)
	}
	if r.Kind == KindGame {
		w.Recorder.Event(r.ID, "leave", recPlayer(p, res.ClientID), "")
	}
	members := r.Members()
	if r.Leader == p.ClientID && len(members) > 0 {
		r.Leader = members[0].ClientID
	}
	res.Leader = r.Leader
	res.Remaining = members
	if r.Kind == KindGame && len(members) == 0 {
		delete(w.rooms, r.ID)
		w.Recorder.CloseRoom(r.ID)
	}
	w.mu.Unlock()
	w.Broker.Publish(EvRoom, map[string]any{"action": "leave", "session": p.SessionID, "room": r.Label()})
	return res
}

// Label is a human-readable room name.
func (r *Room) Label() string {
	if r == nil {
		return ""
	}
	if r.Kind == KindLobby {
		return fmt.Sprintf("Block %d / Lobby %d", r.Block, r.Number)
	}
	return fmt.Sprintf("Game \"%s\"", r.Name)
}

// JoinResult tells the server what to send after a successful join.
type JoinResult struct {
	Room     *Room
	ClientID int
	Leader   int
	Members  []*Player // everyone in the room, including the joiner
	Others   []*Player // everyone except the joiner
}

func (w *World) lobbyLocked(ship, block, num int) *Room {
	key := [3]int{ship, block, num}
	r, ok := w.lobbies[key]
	if !ok {
		r = &Room{ID: w.nextRoomID, Kind: KindLobby, Ship: ship, Block: block, Number: num,
			Name: fmt.Sprintf("LOBBY%02d", num), Slots: make([]*Player, LobbySlots), Created: time.Now()}
		w.nextRoomID++
		w.lobbies[key] = r
		w.rooms[r.ID] = r
	}
	return r
}

// JoinLobby moves p into lobby num of (ship, block). If num is 0 the first
// lobby with space is chosen. The caller must have called LeaveRoom first.
func (w *World) JoinLobby(p *Player, ship, block, num int) (JoinResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if num == 0 {
		for n := 1; n <= 15; n++ {
			if w.lobbyLocked(ship, block, n).count() < LobbySlots {
				num = n
				break
			}
		}
	}
	if num == 0 {
		return JoinResult{}, errors.New("all lobbies are full")
	}
	r := w.lobbyLocked(ship, block, num)
	return w.joinLocked(p, r, "lobby")
}

func (w *World) joinLocked(p *Player, r *Room, stage string) (JoinResult, error) {
	slot := -1
	for i, s := range r.Slots {
		if s == nil {
			slot = i
			break
		}
	}
	if slot < 0 {
		return JoinResult{}, errors.New("room is full")
	}
	r.Slots[slot] = p
	p.room = r
	p.ClientID = slot
	p.Stage = stage
	p.Ship, p.Block = r.Ship, r.Block
	if r.Kind == KindGame {
		w.phaseLocked(p, stage, r.ID, obs.A("room.name", r.Name), obs.A("room.id", int(r.ID)), obs.A("room.difficulty", difficultyName(r.Difficulty)), obs.A("room.slot", slot))
	} else {
		w.phaseLocked(p, stage, r.ID, obs.A("room.name", r.Label()), obs.A("room.slot", slot))
	}
	members := r.Members()
	if len(members) == 1 {
		r.Leader = slot
	}
	if r.Kind == KindLobby {
		p.Floor = 15
	} else {
		p.Floor = 0
	}
	p.posKnown = false
	if r.Kind == KindGame {
		w.Recorder.Event(r.ID, "join", recPlayer(p, slot), "")
	}
	if w.Stats != nil {
		w.Stats.Joined(p.GuildCard, r.Label(), r.Kind == KindGame, len(members) == 1 && r.Kind == KindGame, protocol.FloorName(p.Floor))
	}
	var others []*Player
	for _, m := range members {
		if m != p {
			others = append(others, m)
		}
	}
	res := JoinResult{Room: r, ClientID: slot, Leader: r.Leader, Members: members, Others: others}
	// Broker.Publish never blocks and uses its own lock, so it is safe here.
	w.Broker.Publish(EvRoom, map[string]any{"action": "join", "session": p.SessionID, "room": r.Label(), "client_id": slot})
	return res, nil
}

// CreateGame creates a game room in (ship, block) and joins p as leader.
func (w *World) CreateGame(p *Player, name, password string, difficulty byte, seed uint32) (JoinResult, error) {
	obs.Games.Inc()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, r := range w.rooms {
		if r.Kind == KindGame && r.Ship == p.Ship && r.Block == p.Block && r.Name == name {
			return JoinResult{}, fmt.Errorf("a game named %q already exists", name)
		}
	}
	sec := byte(0)
	if p.HasChar {
		sec = p.Char.SectionID
	}
	r := &Room{ID: w.nextRoomID, Kind: KindGame, Ship: p.Ship, Block: p.Block, Name: name, Password: password,
		Difficulty: difficulty, SectionID: sec, Seed: seed, Variations: RandomVariations(seed), Slots: make([]*Player, GameSlots), Created: time.Now(),
		enemyDamage: map[uint16]int{}, enemyDead: map[uint16]bool{}}
	w.nextRoomID++
	w.rooms[r.ID] = r
	w.Recorder.OpenRoom(recording.Room{ID: r.ID, Name: name, Ship: r.Ship, Block: r.Block, Difficulty: difficulty,
		SectionID: sec, Seed: seed, Variations: r.Variations, Created: r.Created})
	return w.joinLocked(p, r, "game")
}

// JoinGame joins an existing game by ID.
func (w *World) JoinGame(p *Player, id uint32, password string) (JoinResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	r, ok := w.rooms[id]
	if !ok || r.Kind != KindGame {
		return JoinResult{}, errors.New("that game no longer exists")
	}
	if r.Password != "" && r.Password != password {
		return JoinResult{}, errors.New("incorrect password")
	}
	if r.QuestID != "" {
		return JoinResult{}, errors.New("a quest is already in progress")
	}
	return w.joinLocked(p, r, "game")
}

// Games lists games in a block. It returns copies (with their own Slots
// slice) so callers can read them without holding the lock.
func (w *World) Games(ship, block int) []*Room {
	w.mu.RLock()
	defer w.mu.RUnlock()
	var out []*Room
	for _, r := range w.rooms {
		if r.Kind == KindGame && r.Ship == ship && r.Block == block {
			cp := *r
			cp.Slots = append([]*Player(nil), r.Slots...)
			cp.enemyDamage, cp.enemyDead, cp.tracks, cp.names = nil, nil, nil, nil
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// RoomMembers returns a copy of the members of p's room (excluding p if
// excludeSelf) — the recipients for broadcasts.
func (w *World) RoomMembers(p *Player, excludeSelf bool) []*Player {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if p.room == nil {
		return nil
	}
	var out []*Player
	for _, m := range p.room.Slots {
		if m != nil && (!excludeSelf || m != p) {
			out = append(out, m)
		}
	}
	return out
}

// MemberByClientID returns the player in slot id of p's room.
func (w *World) MemberByClientID(p *Player, id int) *Player {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if p.room == nil || id < 0 || id >= len(p.room.Slots) {
		return nil
	}
	return p.room.Slots[id]
}

// SetQuest marks the player's game as running a quest.
func (w *World) SetQuest(p *Player, questID string) {
	w.mu.Lock()
	if p.room != nil {
		p.room.QuestID = questID
		w.eventLocked(p, "quest", obs.A("quest.id", questID))
		w.Recorder.Event(p.room.ID, "quest", recPlayer(p, p.ClientID), questID)
	}
	w.mu.Unlock()
	w.Broker.Publish(EvQuest, map[string]any{"action": "start", "quest": questID, "player": p.Name()})
}

// ---------------------------------------------------------------------------
// Chat and guild cards

// RecordChat logs a chat line.
func (w *World) RecordChat(p *Player, msg string) ChatEntry {
	obs.Chat.Inc()
	w.mu.Lock()
	e := ChatEntry{Time: time.Now(), Room: p.room.Label(), RoomID: p.room.ID, From: p.Name(), GC: p.GuildCard, Message: msg}
	w.chat = append(w.chat, e)
	if len(w.chat) > maxChat {
		w.chat = w.chat[len(w.chat)-maxChat:]
	}
	w.mu.Unlock()
	w.Broker.Publish(EvChat, e)
	return e
}

// RecordGuildCard stores a guild card that p sent to target.
func (w *World) RecordGuildCard(p *Player, target *Player, gc protocol.GuildCard) {
	w.mu.Lock()
	rec, ok := w.cards[gc.GuildCard]
	if !ok {
		rec = &GuildCardRecord{GuildCard: gc.GuildCard}
		w.cards[gc.GuildCard] = rec
	}
	rec.Name = gc.Name
	rec.Description = gc.Description
	rec.SectionID = sectionName(gc.SectionID)
	rec.Class = className(gc.Class)
	rec.LastSeen = time.Now()
	to := "?"
	if target != nil {
		to = target.Name()
		rec.SentTo = appendUnique(rec.SentTo, to)
	}
	ex := GuildCardExchange{Time: time.Now(), From: p.Name(), To: to, GC: gc.GuildCard}
	w.exchanges = append(w.exchanges, ex)
	if len(w.exchanges) > maxExchange {
		w.exchanges = w.exchanges[len(w.exchanges)-maxExchange:]
	}
	w.mu.Unlock()
	w.Broker.Publish(EvGuildCard, ex)
}

// RegisterOwnCard makes sure every logged-in character appears in the
// guild card directory even before sending a card.
func (w *World) RegisterOwnCard(p *Player) {
	w.mu.Lock()
	if p.GuildCard != 0 && p.HasChar {
		rec, ok := w.cards[p.GuildCard]
		if !ok {
			rec = &GuildCardRecord{GuildCard: p.GuildCard}
			w.cards[p.GuildCard] = rec
		}
		rec.Name = p.Char.Name
		rec.SectionID = p.Char.SectionIDName()
		rec.Class = p.Char.ClassName()
		rec.LastSeen = time.Now()
	}
	w.mu.Unlock()
}

func appendUnique(s []string, v string) []string {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}

func sectionName(id byte) string {
	if int(id) < len(protocol.SectionIDNames) {
		return protocol.SectionIDNames[id]
	}
	return "?"
}

func className(id byte) string {
	if int(id) < len(protocol.ClassNames) {
		return protocol.ClassNames[id]
	}
	return "?"
}

// GameSlot returns the player's client ID and floor if they are in a game
// (not a lobby).
func (w *World) GameSlot(p *Player) (clientID, floor int, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if p.room == nil || p.room.Kind != KindGame {
		return 0, 0, false
	}
	return p.ClientID, p.Floor, true
}

// recPlayer describes p for a recording. The caller holds w.mu.
func recPlayer(p *Player, slot int) *recording.Player {
	rp := &recording.Player{Session: p.SessionID, Slot: slot, GuildCard: p.GuildCard, Name: p.Name(), Bot: p.Bot}
	if p.HasChar {
		rp.Class, rp.SectionID, rp.Level = p.Char.ClassName(), p.Char.SectionIDName(), int(p.Char.Level)
	}
	return rp
}

// Started is when the world (the server) started.
func (w *World) Started() time.Time { return w.started }
