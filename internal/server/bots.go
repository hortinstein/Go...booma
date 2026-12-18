package server

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"bogoma/internal/bots"
	"bogoma/internal/gamedata"
	"bogoma/internal/protocol"
	"bogoma/internal/world"
)

// Bots runs the server-side bots defined in a bots.Store.
//
// A running bot is a world.Player with no connection: its Sender is the
// bot itself, so whatever the server sends it (chat, a newcomer's 6x1F)
// arrives in its inbox instead of on a socket. Everything it does goes to
// the other players as if relayed from a client: 68 when it enters a lobby,
// 06 chat, 6x42/6x3E movement, 6x20 when a newcomer asks where it stands,
// and 6x5D for the items it drops.
type Bots struct {
	srv     *Server
	Store   *bots.Store
	Catalog func() *gamedata.Catalog // item names; nil or nil result: built-in list

	mu       sync.Mutex
	running  map[string]*botRun
	pending  []pendingDrop
	activity []BotActivity
	started  bool
}

// BotActivity is a line in a bot's activity feed.
type BotActivity struct {
	Time time.Time `json:"time"`
	Bot  string    `json:"bot"`
	Kind string    `json:"kind"` // say, heard, drop, queued, move, error, start, stop
	Text string    `json:"text"`
}

const maxActivity = 300

type pendingDrop struct {
	Bot       string    `json:"bot"` // bot ID
	BotName   string    `json:"bot_name"`
	GuildCard uint32    `json:"guild_card"`
	Player    string    `json:"player"`
	Item      bots.Item `json:"-"`
	ItemName  string    `json:"item"`
	Queued    time.Time `json:"queued"`
}

// pendingLifetime is how long a drop waits for its player to enter a game.
const pendingLifetime = 2 * time.Hour

// NewBots attaches a bot runner to the server.
func (s *Server) NewBots(store *bots.Store) *Bots {
	b := &Bots{srv: s, Store: store, running: map[string]*botRun{}}
	s.Bots = b
	return b
}

func (b *Bots) catalog() *gamedata.Catalog {
	if b.Catalog == nil {
		return nil
	}
	return b.Catalog()
}

// Run starts the autostart bots and then delivers queued drops and watches
// rooms until the server shuts down. Call it once, after Start.
func (b *Bots) Run() {
	b.mu.Lock()
	if b.started {
		b.mu.Unlock()
		return
	}
	b.started = true
	b.mu.Unlock()
	for _, d := range b.Store.List() {
		if d.Autostart {
			if err := b.Start(d.ID); err != nil {
				b.note(d.Name, "error", "autostart: "+err.Error())
			}
		}
	}
	events, unsub := b.srv.World.Broker.Subscribe(256)
	defer unsub()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return
			}
			if ev.Type == world.EvRoom {
				b.roomEvent(ev.Data)
			}
		case <-tick.C:
			if b.srv.isClosing() {
				return
			}
			b.deliverPending()
			b.leaveEmptyGames()
		}
	}
}

func (s *Server) isClosing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing
}

func (b *Bots) note(bot, kind, text string) {
	b.mu.Lock()
	b.activity = append(b.activity, BotActivity{Time: time.Now(), Bot: bot, Kind: kind, Text: text})
	if len(b.activity) > maxActivity {
		b.activity = b.activity[len(b.activity)-maxActivity:]
	}
	b.mu.Unlock()
	if kind != "heard" {
		b.srv.logf("bot %s: %s", bot, text)
	}
}

func (b *Bots) get(id string) (*botRun, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.running[id]
	if r == nil {
		return nil, fmt.Errorf("bot %s is not running", id)
	}
	return r, nil
}

// ---------------------------------------------------------------------------
// A running bot

type botRun struct {
	b     *Bots
	def   bots.Def
	p     *world.Player
	steps []bots.Step
	inbox chan inbound
	stop  chan struct{}
	since time.Time

	mu    sync.Mutex
	line  int                  // script line running now (0: none)
	angle uint16               // facing
	cool  map[string]time.Time // rule/speaker -> when it may fire again
}

type inbound struct {
	from    int // session ID of the player it came from (0: the server)
	cmd     byte
	flag    byte
	payload []byte
}

// Send implements world.Sender: packets for the bot go to its inbox.
func (r *botRun) Send(cmd, flag byte, payload []byte) error { return r.SendFrom(0, cmd, flag, payload) }

// SendFrom implements world.RelaySender.
func (r *botRun) SendFrom(from int, cmd, flag byte, payload []byte) error {
	switch cmd {
	case protocol.CmdChat, protocol.CmdGameCommand, protocol.CmdLargeBcast, protocol.CmdTargetCommand, protocol.CmdLargeTarget:
	default:
		return nil // menus, pings, join lists: nothing a bot reacts to
	}
	select {
	case r.inbox <- inbound{from: from, cmd: cmd, flag: flag, payload: append([]byte(nil), payload...)}:
	default: // a busy bot misses a line rather than stalling the sender
	}
	return nil
}

func (r *botRun) name() string { return r.def.Name }

func (r *botRun) stopped() bool {
	select {
	case <-r.stop:
		return true
	default:
		return false
	}
}

// sleep waits d, returning false if the bot was stopped meanwhile.
func (r *botRun) sleep(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-r.stop:
		return false
	case <-t.C:
		return true
	}
}

// Start puts a bot in its lobby.
func (b *Bots) Start(id string) error {
	def, ok := b.Store.Get(id)
	if !ok {
		return fmt.Errorf("no bot %q", id)
	}
	steps, err := bots.ParseScript(def.Script)
	if err != nil {
		return err
	}
	cfg := b.srv.Config.Get()
	if def.Ship >= len(cfg.Ships) {
		return fmt.Errorf("ship %d doesn't exist", def.Ship+1)
	}
	if def.Block > len(cfg.Ships[def.Ship].Blocks) {
		return fmt.Errorf("ship %s has no block %d", cfg.Ships[def.Ship].Name, def.Block)
	}
	b.mu.Lock()
	if b.running[id] != nil {
		b.mu.Unlock()
		return fmt.Errorf("%s is already running", def.Name)
	}
	for _, p := range b.srv.World.Players() {
		if p.HasChar && strings.EqualFold(p.Name(), def.Name) {
			b.mu.Unlock()
			return fmt.Errorf("a player called %s is online", def.Name)
		}
	}
	r := &botRun{b: b, def: def, steps: steps, inbox: make(chan inbound, 64), stop: make(chan struct{}), cool: map[string]time.Time{}, since: time.Now()}
	b.running[id] = r
	b.mu.Unlock()

	w := b.srv.World
	r.p = w.AddNPC(def.Name, r)
	// A stable guild card number per bot name, from the same registry as
	// real players (so it never collides with one).
	if _, err := w.AssignGuildCard(r.p, world.GuildCardIdentity{Serial: "bogoma-bot", Name: def.Name}); err != nil {
		b.note(def.Name, "error", "guild card: "+err.Error())
	}
	raw := protocol.NewCharacterRaw(def.Name, byte(def.Class), byte(def.SectionID), uint32(def.Level), 0)
	if def.Look != nil {
		protocol.SetLook(raw, *def.Look)
	}
	c, _ := protocol.ParseCharacter(raw)
	w.SetCharacter(r.p, c)
	w.RegisterOwnCard(r.p)
	w.SetStage(r.p, "lobby", def.Ship, def.Block)
	if err := b.enterLobby(r); err != nil {
		b.mu.Lock()
		delete(b.running, id)
		b.mu.Unlock()
		w.RemovePlayer(r.p)
		return err
	}
	go r.listen()
	go r.script()
	return nil
}

// Stop takes a bot out of the world.
func (b *Bots) Stop(id string) error {
	b.mu.Lock()
	r := b.running[id]
	delete(b.running, id)
	b.mu.Unlock()
	if r == nil {
		return fmt.Errorf("bot %s is not running", id)
	}
	close(r.stop)
	res := b.srv.World.RemovePlayer(r.p)
	b.srv.notifyLeave(r.p, res)
	b.note(r.name(), "stop", "left")
	return nil
}

// Restart reloads a running bot's definition (after an edit).
func (b *Bots) Restart(id string) error {
	if _, err := b.get(id); err != nil {
		return nil // not running: nothing to reload
	}
	if err := b.Stop(id); err != nil {
		return err
	}
	return b.Start(id)
}

// enterLobby moves the bot into its home lobby and announces it (68) to
// everyone there.
func (b *Bots) enterLobby(r *botRun) error {
	w := b.srv.World
	res := w.LeaveRoom(r.p)
	b.srv.notifyLeave(r.p, res)
	jr, err := w.JoinLobby(r.p, r.def.Ship, r.def.Block, r.def.Lobby)
	if err != nil {
		return err
	}
	lobbyIdx := byte(jr.Room.Number - 1)
	me := []protocol.LobbyPlayer{r.p.LobbyPlayer()}
	for _, o := range jr.Others {
		flag, payload := protocol.JoinLobby(byte(o.ClientID), byte(jr.Leader), lobbyIdx, byte(r.def.Block), 0, me)
		o.Relay(r.p, protocol.CmdAddToLobby, flag, payload)
	}
	b.note(r.name(), "start", fmt.Sprintf("entered %s as client %d (%d players)", jr.Room.Label(), jr.ClientID, len(jr.Members)))
	return nil
}

// visitGame moves the bot into the game target is in (65 to its members),
// then places it next to target. The bot never leads a game: it leaves
// when the last real player does (leaveEmptyGames).
func (b *Bots) visitGame(r *botRun, target *world.Player) error {
	w := b.srv.World
	at := w.WhereIs(target)
	if !at.InGame {
		return fmt.Errorf("%s is not in a game", target.Name())
	}
	if here := w.WhereIs(r.p); here.Room != nil && here.Room.ID == at.Room.ID {
		return nil
	}
	res := w.LeaveRoom(r.p)
	b.srv.notifyLeave(r.p, res)
	jr, err := w.JoinGame(r.p, at.Room.ID, at.Room.Password)
	if err != nil {
		b.enterLobby(r)
		return err
	}
	me := []protocol.LobbyPlayer{r.p.LobbyPlayer()}
	for _, o := range jr.Others {
		f, pl := protocol.JoinLobby(byte(o.ClientID), byte(jr.Leader), 0, 0, 0, me)
		o.Relay(r.p, protocol.CmdAddToGame, f, pl)
	}
	w.SetStage(r.p, "game", -1, 0)
	b.note(r.name(), "move", fmt.Sprintf("joined %s as client %d", jr.Room.Label(), jr.ClientID))
	if at.Known {
		r.place(at.Floor, at.X+20, at.Y, at.Z+20)
		// A real client may still be handling the join (the leader sends
		// the newcomer the game's state first) and miss that 6x3F: the
		// bot then stays invisible until it next moves. Say it again.
		room := at.Room.ID
		go func() {
			if !r.sleep(4 * time.Second) {
				return
			}
			if now := w.WhereIs(r.p); now.InGame && now.Room.ID == room && now.Known {
				r.place(now.Floor, now.X, now.Y, now.Z)
			}
		}()
	}
	return nil
}

// leaveEmptyGames sends bots home from games no real player is in any more.
func (b *Bots) leaveEmptyGames() {
	b.mu.Lock()
	var list []*botRun
	for _, r := range b.running {
		list = append(list, r)
	}
	b.mu.Unlock()
	for _, r := range list {
		at := b.srv.World.WhereIs(r.p)
		if !at.InGame {
			continue
		}
		humans := 0
		for _, m := range at.Room.Members() {
			if !m.NPC {
				humans++
			}
		}
		if humans == 0 {
			b.note(r.name(), "move", "the game emptied: back to the lobby")
			b.enterLobby(r)
		}
	}
}

// roomEvent greets players entering a bot's room.
func (b *Bots) roomEvent(data any) {
	m, ok := data.(map[string]any)
	if !ok || m["action"] != "join" {
		return
	}
	session, _ := m["session"].(int)
	room, _ := m["room"].(string)
	p := b.srv.World.Player(session)
	if p == nil || p.NPC {
		return
	}
	b.mu.Lock()
	var list []*botRun
	for _, r := range b.running {
		list = append(list, r)
	}
	b.mu.Unlock()
	for _, r := range list {
		if r.def.Greeting == "" || b.srv.World.PlayerView(r.p).Room != room {
			continue
		}
		go func(r *botRun) {
			// Let the client finish loading the room first.
			if r.sleep(3 * time.Second) {
				r.say(bots.Fill(r.def.Greeting, p.Name(), r.name(), ""))
			}
		}(r)
	}
}

// ---------------------------------------------------------------------------
// Actions

// say chats to the bot's room (not to itself) and logs the line.
func (r *botRun) say(text string) {
	w := r.b.srv.World
	if r.p.Room() == nil {
		return
	}
	w.RecordChat(r.p, protocol.StripColor(protocol.AddColor(text)))
	// Real clients start their text with a language marker (\tE).
	payload := protocol.HeaderText(r.p.GuildCard, r.p.Name()+"\t\tE"+text)
	for _, m := range w.RoomMembers(r.p, true) {
		m.Relay(r.p, protocol.CmdChat, 0, payload)
	}
	r.b.note(r.name(), "say", text)
}

// broadcast sends subcommands from the bot to the rest of its room, and
// lets the world track them as it would a client's.
func (r *botRun) broadcast(payload []byte) {
	w := r.b.srv.World
	for _, m := range w.RoomMembers(r.p, true) {
		m.Relay(r.p, protocol.CmdGameCommand, 0, payload)
	}
}

// place puts the bot at a spot (6x3F) and remembers it.
func (r *botRun) place(floor int, x, y, z float32) {
	r.b.srv.World.PlaceNPC(r.p, floor, x, y, z)
	r.broadcast(protocol.BuildSetPosition(r.p.ClientID, int16(floor), x, y, z))
}

// runSpeed is how far the bot runs per 6x42 (sent every runTick); about a
// hunter's running pace.
const (
	runTick  = 100 * time.Millisecond
	runSpeed = 20
)

// moveTo runs the bot to x, z on its floor.
func (r *botRun) moveTo(x, z float32) bool {
	w := r.b.srv.World
	at := w.WhereIs(r.p)
	if !at.Known {
		r.place(at.Floor, x, at.Y, z)
		return true
	}
	cx, cz := at.X, at.Z
	dx, dz := x-cx, z-cz
	dist := float32(math.Hypot(float64(dx), float64(dz)))
	if dist < 1 {
		return true
	}
	r.mu.Lock()
	r.angle = angleOf(dx, dz)
	angle := r.angle
	r.mu.Unlock()
	steps := int(dist / runSpeed)
	for i := 1; i <= steps; i++ {
		f := float32(i) * runSpeed / dist
		px, pz := cx+dx*f, cz+dz*f
		r.broadcast(protocol.BuildRun(r.p.ClientID, px, pz))
		w.PlaceNPC(r.p, at.Floor, px, at.Y, pz)
		if !r.sleep(runTick) {
			return false
		}
	}
	r.broadcast(protocol.BuildStopAt(r.p.ClientID, int16(at.Floor), x, at.Y, z, angle))
	w.PlaceNPC(r.p, at.Floor, x, at.Y, z)
	return true
}

// angleOf turns a direction into PSO's angle units (0x10000 = a full turn,
// 0 facing +Z).
func angleOf(dx, dz float32) uint16 {
	a := math.Atan2(float64(dx), float64(dz))
	return uint16(int(a / (2 * math.Pi) * 0x10000))
}

// face turns the bot on the spot.
func (r *botRun) face(deg float64) {
	at := r.b.srv.World.WhereIs(r.p)
	a := uint16(int(deg / 360 * 0x10000))
	r.mu.Lock()
	r.angle = a
	r.mu.Unlock()
	r.broadcast(protocol.BuildStopAt(r.p.ClientID, int16(at.Floor), at.X, at.Y, at.Z, a))
}

// humans lists the real players in the bot's room.
func (r *botRun) humans() []*world.Player {
	var out []*world.Player
	for _, m := range r.b.srv.World.RoomMembers(r.p, true) {
		if !m.NPC {
			out = append(out, m)
		}
	}
	return out
}

// findPlayer resolves "nearest" (in the bot's room) or a name (anywhere).
func (r *botRun) findPlayer(who string) (*world.Player, error) {
	w := r.b.srv.World
	if strings.EqualFold(who, "nearest") {
		me := w.WhereIs(r.p)
		var best *world.Player
		bestD := math.MaxFloat64
		for _, m := range r.humans() {
			at := w.WhereIs(m)
			d := math.MaxFloat64 / 2
			if at.Known && me.Known && at.Floor == me.Floor {
				d = math.Hypot(float64(at.X-me.X), float64(at.Z-me.Z))
			}
			if d < bestD {
				best, bestD = m, d
			}
		}
		if best == nil {
			return nil, errors.New("nobody is here")
		}
		return best, nil
	}
	for _, p := range w.Players() {
		if !p.NPC && p.HasChar && strings.EqualFold(p.Name(), who) {
			return p, nil
		}
	}
	return nil, fmt.Errorf("%s is not online", who)
}

// gotoPlayer runs to stand next to a player in the bot's room.
func (r *botRun) gotoPlayer(who string) error {
	p, err := r.findPlayer(who)
	if err != nil {
		return err
	}
	w := r.b.srv.World
	at, me := w.WhereIs(p), w.WhereIs(r.p)
	if at.Room == nil || me.Room == nil || at.Room.ID != me.Room.ID {
		return fmt.Errorf("%s is not in my room", p.Name())
	}
	if !at.Known {
		return fmt.Errorf("%s's position isn't known yet", p.Name())
	}
	if !me.Known || me.Floor != at.Floor {
		r.place(at.Floor, at.X+20, at.Y, at.Z)
		return nil
	}
	// Stop a little short, facing them.
	dx, dz := at.X-me.X, at.Z-me.Z
	d := float32(math.Hypot(float64(dx), float64(dz)))
	if d > 25 {
		f := (d - 20) / d
		r.moveTo(me.X+dx*f, me.Z+dz*f)
	}
	return nil
}

// drop drops item spec for target ("nearest", "everyone" or a name).
// Players not in a game get it when they next are. It returns the item's
// name.
func (r *botRun) drop(spec, target string) (string, error) {
	it, err := r.b.Store.Resolve(spec, r.b.catalog())
	if err != nil {
		return "", err
	}
	var targets []*world.Player
	if strings.EqualFold(target, "everyone") {
		targets = r.humans()
		if len(targets) == 0 {
			return it.Name, errors.New("nobody is here")
		}
	} else {
		p, err := r.findPlayer(target)
		if err != nil {
			return it.Name, err
		}
		targets = []*world.Player{p}
	}
	for _, p := range targets {
		r.b.dropFor(r.def, r.p, p, it)
	}
	return it.Name, nil
}

// dropFor drops it next to p now if p is in a game, else queues it.
func (b *Bots) dropFor(def bots.Def, from, p *world.Player, it bots.Item) {
	if err := b.deliver(def, from, p, it); err != nil {
		b.mu.Lock()
		b.pending = append(b.pending, pendingDrop{Bot: def.ID, BotName: def.Name, GuildCard: p.GuildCard, Player: p.Name(),
			Item: it, ItemName: it.Name, Queued: time.Now()})
		b.mu.Unlock()
		b.note(def.Name, "queued", fmt.Sprintf("%s for %s, when they're in a game (%v)", it.Name, p.Name(), err))
	}
}

// deliver sends a 6x5D for it to p's game. from may be nil (a stopped bot's
// queued drop); the packet is then the server's own.
func (b *Bots) deliver(def bots.Def, from, p *world.Player, it bots.Item) error {
	if at := b.srv.World.WhereIs(p); !at.InGame {
		return fmt.Errorf("%s is not in a game", p.Name())
	} else if !at.Known {
		return fmt.Errorf("%s's position isn't known yet", p.Name())
	}
	fi := protocol.FloorItem{Data1: it.Data1, Data2: it.Data2, Amount: it.Meseta}
	tagged := ""
	if bots.SetTag(&fi.Data1, def.Tag) {
		tagged = fmt.Sprintf(", tagged %02X in byte 11", def.Tag)
	}
	payload, to, dropped, err := b.srv.World.ServerDrop(p, fi, def.Name)
	if err != nil {
		return err
	}
	for _, m := range to {
		m.Relay(from, protocol.CmdGameCommand, 0, payload)
	}
	at := b.srv.World.WhereIs(p)
	b.note(def.Name, "drop", fmt.Sprintf("dropped %s for %s on %s at (%.0f, %.0f), item %08X%s",
		it.Name, p.Name(), protocol.FloorName(at.Floor), at.X, at.Z, dropped.ID, tagged))
	return nil
}

// deliverPending hands out queued drops to players now in a game.
func (b *Bots) deliverPending() {
	b.mu.Lock()
	list := b.pending
	b.pending = nil
	b.mu.Unlock()
	if len(list) == 0 {
		return
	}
	byGC := map[uint32]*world.Player{}
	for _, p := range b.srv.World.Players() {
		if !p.NPC && p.GuildCard != 0 {
			byGC[p.GuildCard] = p
		}
	}
	var keep []pendingDrop
	for _, pd := range list {
		if time.Since(pd.Queued) > pendingLifetime {
			b.note(pd.BotName, "error", fmt.Sprintf("gave up on %s for %s", pd.ItemName, pd.Player))
			continue
		}
		p := byGC[pd.GuildCard]
		if p == nil {
			keep = append(keep, pd)
			continue
		}
		at := b.srv.World.WhereIs(p)
		if !at.InGame || !at.Known {
			keep = append(keep, pd)
			continue
		}
		def, _ := b.Store.Get(pd.Bot)
		if def.ID == "" {
			def = bots.Def{ID: pd.Bot, Name: pd.BotName}
		}
		var from *world.Player
		b.mu.Lock()
		if r := b.running[pd.Bot]; r != nil {
			from = r.p
		}
		b.mu.Unlock()
		if err := b.deliver(def, from, p, pd.Item); err != nil {
			keep = append(keep, pd)
		}
	}
	b.mu.Lock()
	b.pending = append(keep, b.pending...)
	b.mu.Unlock()
}

// ---------------------------------------------------------------------------
// The bot's two loops: what it hears, and its script

func (r *botRun) listen() {
	for {
		select {
		case <-r.stop:
			return
		case m := <-r.inbox:
			switch m.cmd {
			case protocol.CmdChat:
				r.heard(m)
			default:
				r.subcommands(m)
			}
		}
	}
}

// heard answers a chat line with the first matching rule.
func (r *botRun) heard(m inbound) {
	speaker := r.b.srv.World.Player(m.from)
	if speaker == nil || speaker.NPC {
		return
	}
	_, text := protocol.ParseHeaderText(m.payload)
	if _, msg, ok := strings.Cut(text, "\t"); ok {
		text = msg
	}
	text = strings.TrimSpace(protocol.StripColor(text))
	r.b.note(r.name(), "heard", speaker.Name()+": "+text)
	for i, rule := range r.def.Rules {
		if !rule.Matches(text) {
			continue
		}
		key := fmt.Sprintf("%d/%d", i, speaker.GuildCard)
		r.mu.Lock()
		if until, ok := r.cool[key]; ok && time.Now().Before(until) {
			r.mu.Unlock()
			return
		}
		if rule.Cooldown > 0 {
			r.cool[key] = time.Now().Add(time.Duration(rule.Cooldown) * time.Second)
		}
		r.mu.Unlock()
		item := ""
		var dropErr error
		var it bots.Item
		if rule.Drop != "" {
			it, dropErr = r.b.Store.Resolve(rule.Drop, r.b.catalog())
			item = it.Name
		}
		if rule.Reply != "" {
			r.say(bots.Fill(rule.Reply, speaker.Name(), r.name(), item))
		}
		if rule.Drop != "" {
			if dropErr != nil {
				r.b.note(r.name(), "error", dropErr.Error())
				return
			}
			if !r.b.srv.World.WhereIs(speaker).InGame {
				r.say("I'll have it waiting for you in your next game, " + speaker.Name() + ".")
			}
			r.b.dropFor(r.def, r.p, speaker, it)
		}
		return
	}
}

// subcommands answers a newcomer's 6x1F ("where is everyone?") with the
// bot's position, as a client already in the room would.
func (r *botRun) subcommands(m inbound) {
	from := r.b.srv.World.Player(m.from)
	if from == nil || from.NPC {
		return
	}
	for _, sub := range protocol.SplitSubcommands(m.payload) {
		if sub.Num != protocol.SubSetFloor {
			continue
		}
		at := r.b.srv.World.WhereIs(r.p)
		if !at.Known {
			continue
		}
		r.mu.Lock()
		angle := uint32(r.angle)
		r.mu.Unlock()
		from.Relay(r.p, protocol.CmdTargetCommand, byte(from.ClientID),
			protocol.BuildPlacePlayer(r.p.ClientID, int32(at.Floor), at.X, at.Y, at.Z, angle))
	}
}

func (r *botRun) setLine(n int) {
	r.mu.Lock()
	r.line = n
	r.mu.Unlock()
}

// script runs the behaviour script in a loop.
func (r *botRun) script() {
	defer r.setLine(0)
	for !r.stopped() {
		if len(r.steps) == 0 {
			<-r.stop
			return
		}
		waited := false
		for _, st := range r.steps {
			if r.stopped() {
				return
			}
			r.setLine(st.Line)
			var err error
			switch st.Op {
			case "say":
				r.say(bots.Fill(st.Text, "", r.name(), ""))
			case "wait":
				waited = true
				if !r.sleep(time.Duration(st.Num[0] * float64(time.Second))) {
					return
				}
			case "move":
				waited = true
				r.moveTo(float32(st.Num[0]), float32(st.Num[1]))
			case "face":
				r.face(st.Num[0])
			case "goto":
				waited = true
				err = r.gotoPlayer(st.Text)
			case "follow":
				var p *world.Player
				if p, err = r.findPlayer(st.Text); err == nil {
					err = r.b.visitGame(r, p)
				}
			case "home":
				if r.b.srv.World.WhereIs(r.p).InGame {
					err = r.b.enterLobby(r)
				}
			case "drop":
				_, err = r.drop(st.Item, st.Text)
			case "stop":
				r.setLine(0)
				<-r.stop
				return
			}
			if err != nil {
				r.b.note(r.name(), "error", fmt.Sprintf("line %d (%s): %v", st.Line, st.Op, err))
			}
		}
		if !waited && !r.sleep(time.Second) {
			// A script with no waits would spin; give it a second a lap.
			return
		}
	}
}

// ---------------------------------------------------------------------------
// Dashboard API

// BotStatus is a bot as the dashboard shows it.
type BotStatus struct {
	bots.Def
	Running  bool       `json:"running"`
	Session  int        `json:"session,omitempty"`
	Room     string     `json:"room,omitempty"`
	Floor    string     `json:"floor,omitempty"`
	Position [2]float32 `json:"position"`
	Line     int        `json:"line,omitempty"` // script line running now
	Since    time.Time  `json:"since,omitzero"` // when it was started
	With     []string   `json:"with,omitempty"` // players in its room
}

// HeldTagged is a bot-tagged item in a connected player's inventory.
type HeldTagged struct {
	Player string `json:"player"`
	Bot    string `json:"bot"`
	Tag    int    `json:"tag"`
	Item   string `json:"item"`
	Data   string `json:"data"` // data1, hex
}

// BotsView is GET /api/bots.
type BotsView struct {
	Bots     []BotStatus   `json:"bots"`
	Activity []BotActivity `json:"activity"`
	Pending  []pendingDrop `json:"pending"`
	Held     []HeldTagged  `json:"held"`
	Help     string        `json:"help"`
}

// View summarises every bot for the dashboard.
func (b *Bots) View() BotsView {
	v := BotsView{Help: bots.ScriptHelp}
	w := b.srv.World
	everyone := w.Players()
	for _, d := range b.Store.List() {
		st := BotStatus{Def: d}
		if st.Look == nil {
			// Older bots have no saved look: show the one picked from the name.
			c, _ := protocol.ParseCharacter(protocol.NewCharacterRaw(d.Name, byte(d.Class), byte(d.SectionID), 1, 0))
			st.Look = &c.Look
		}
		b.mu.Lock()
		r := b.running[d.ID]
		b.mu.Unlock()
		if r != nil {
			pv := w.PlayerView(r.p)
			st.Running, st.Session, st.Room, st.Floor = true, pv.SessionID, pv.Room, pv.Floor
			st.Position = [2]float32{pv.Position[0], pv.Position[2]}
			st.Since = r.since
			for _, p := range everyone {
				if p != r.p && !p.NPC {
					if o := w.PlayerView(p); o.Room == pv.Room && o.Room != "" {
						st.With = append(st.With, o.Name)
					}
				}
			}
			r.mu.Lock()
			st.Line = r.line
			r.mu.Unlock()
		}
		v.Bots = append(v.Bots, st)
	}
	b.mu.Lock()
	v.Activity = append([]BotActivity(nil), b.activity...)
	v.Pending = append([]pendingDrop(nil), b.pending...)
	b.mu.Unlock()
	cat := b.catalog()
	for _, h := range w.Inventories() {
		tag, ok := bots.ReadTag(h.Item.Data1)
		if !ok {
			continue
		}
		name := fmt.Sprintf("unknown bot (tag %d)", tag)
		if d, ok := b.Store.ByTag(tag); ok {
			name = d.Name
		}
		desc := cat.Describe(h.Item.Data1)
		item := desc.Name
		if desc.Detail != "" {
			item += " " + desc.Detail
		}
		v.Held = append(v.Held, HeldTagged{Player: h.Player, Bot: name, Tag: int(tag), Item: item,
			Data: fmt.Sprintf("% X", h.Item.Data1[:])})
	}
	return v
}

// Put saves a definition and reloads the bot if it's running.
func (b *Bots) Put(d bots.Def) (bots.Def, error) {
	d, err := b.Store.Put(d)
	if err != nil {
		return d, err
	}
	return d, b.Restart(d.ID)
}

// Delete stops and removes a bot.
func (b *Bots) Delete(id string) error {
	b.Stop(id)
	return b.Store.Delete(id)
}

// Say makes a running bot chat.
func (b *Bots) Say(id, text string) error {
	r, err := b.get(id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return errors.New("say what?")
	}
	r.say(text)
	return nil
}

// Drop makes a running bot drop an item for target.
func (b *Bots) Drop(id, item, target string) (string, error) {
	r, err := b.get(id)
	if err != nil {
		return "", err
	}
	if target == "" {
		target = "nearest"
	}
	return r.drop(item, target)
}

// Goto runs a bot to a player in its room.
func (b *Bots) Goto(id, target string) error {
	r, err := b.get(id)
	if err != nil {
		return err
	}
	return r.gotoPlayer(target)
}

// Follow takes a bot into the game a player is in.
func (b *Bots) Follow(id, target string) error {
	r, err := b.get(id)
	if err != nil {
		return err
	}
	p, err := r.findPlayer(target)
	if err != nil {
		return err
	}
	return b.visitGame(r, p)
}

// Home sends a bot back to its lobby.
func (b *Bots) Home(id string) error {
	r, err := b.get(id)
	if err != nil {
		return err
	}
	return b.enterLobby(r)
}
