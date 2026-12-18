package server

import (
	"bytes"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"bogoma/internal/config"
	"bogoma/internal/mockclient"
	"bogoma/internal/obs"
	"bogoma/internal/protocol"
	"bogoma/internal/quest"
	"bogoma/internal/world"
)

func freePort(t *testing.T, n int) int {
	t.Helper()
	// Find n consecutive free ports.
	for base := 20000 + int(time.Now().UnixNano()%20000); base < 60000; base += 7 {
		ok := true
		var ls []net.Listener
		for i := 0; i < n; i++ {
			l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", base+i))
			if err != nil {
				ok = false
				break
			}
			ls = append(ls, l)
		}
		for _, l := range ls {
			l.Close()
		}
		if ok {
			return base
		}
	}
	t.Fatal("no free ports")
	return 0
}

func startServer(t *testing.T) (*Server, string) {
	t.Helper()
	cfg := config.Default()
	base := freePort(t, 6)
	cfg.Network.BindAddress = "127.0.0.1"
	cfg.Network.LoginPorts = []int{base}
	cfg.Network.ShipPort = base + 1
	cfg.Ships = []config.Ship{{Name: "TestShip", Blocks: []string{"BLOCK01", "BLOCK02"}}}
	cfg.Welcome.Banner = "$C6Hello from the test"
	store := config.NewMemory(cfg)
	cat, _ := quest.NewCatalog("")
	srv := New(store, world.New(100), cat)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Shutdown)
	return srv, fmt.Sprintf("127.0.0.1:%d", base)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// TestFullLifecycle drives two mock Dreamcasts through every milestone:
// handshake, login, ship/block menus, lobby, chat, guild cards, game
// creation/joining, quest download, and combat telemetry.
func TestFullLifecycle(t *testing.T) {
	srv, loginAddr := startServer(t)

	a := mockclient.New("Alice")
	b := mockclient.New("BotBob")
	// Same serial, access key and hardware ID (like a shared community
	// license): only the character name tells them apart.
	b.Serial, b.AccessKey = a.Serial, a.AccessKey
	for _, c := range []*mockclient.Client{a, b} {
		c.Logf = t.Logf
		ship, err := c.LoginGate(loginAddr, 0)
		if err != nil {
			t.Fatalf("%s login gate: %v", c.Name, err)
		}
		if err := c.EnterShip(ship, 1); err != nil {
			t.Fatalf("%s enter ship: %v", c.Name, err)
		}
	}
	defer a.Close()
	defer b.Close()
	if a.GuildCard == b.GuildCard || world.UnsetGuildCard(a.GuildCard) {
		t.Fatalf("guild cards: Alice %d, Bob %d", a.GuildCard, b.GuildCard)
	}
	if !strings.Contains(a.Banner, "Hello from the test") {
		t.Errorf("banner not received: %q", a.Banner)
	}
	if a.ShipName != "TestShip" {
		t.Errorf("ship name %q", a.ShipName)
	}
	if len(b.Lobby) != 2 || b.ClientID == a.ClientID {
		t.Fatalf("expected Bob to see 2 players in lobby, got %+v", b.Lobby)
	}
	// Alice must have been told about Bob (68).
	if _, err := a.Expect(protocol.CmdAddToLobby); err != nil {
		t.Fatal(err)
	}

	// Chat is echoed to everyone, including the sender.
	a.Chat("Hello Ragol!")
	for _, c := range []*mockclient.Client{a, b} {
		p, err := c.Expect(protocol.CmdChat)
		if err != nil {
			t.Fatal(err)
		}
		gc, text := protocol.ParseHeaderText(p.Payload)
		if gc != a.GuildCard || !strings.HasSuffix(text, "Hello Ragol!") || !strings.HasPrefix(text, "Alice\t") {
			t.Fatalf("bad chat relay: %d %q", gc, text)
		}
	}

	// The packet log knows where each copy of the chat came from: the
	// copy the server sent Bob is tagged with Alice's session.
	checkChatRelayLogged(t, srv.World)

	// Guild card: Alice -> Bob via 62/6x06.
	a.SendGuildCard(b.ClientID, "Ranger for hire")
	p, err := b.Expect(protocol.CmdTargetCommand)
	if err != nil {
		t.Fatal(err)
	}
	if gc, ok := protocol.ParseGuildCard(p.Payload); !ok || gc.Name != "Alice" {
		t.Fatalf("bad guild card forward: %+v", gc)
	}

	// Movement is relayed to others (not echoed).
	a.Move(15, 10, 0, 20)
	if p, err := b.Expect(protocol.CmdGameCommand); err != nil || p.Payload[0] != protocol.SubSetPosition {
		t.Fatalf("movement not relayed: %v", err)
	}

	// Game: Alice creates, Bob joins by name.
	if err := a.CreateGame("Forest Run", 0); err != nil {
		t.Fatal(err)
	}
	if err := b.JoinGameByName("Forest Run"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Expect(protocol.CmdAddToGame); err != nil {
		t.Fatal(err)
	}

	// Quest counter lists both built-in quests.
	quests, err := a.ListQuests()
	if err != nil {
		t.Fatal(err)
	}
	if len(quests["Retrieval"]) != 1 || len(quests["Extermination"]) != 1 {
		t.Fatalf("unexpected quest list: %v", quests)
	}
	// Disable one quest live; it disappears without a restart.
	srv.Config.Update(func(c *config.Config) error {
		for i := range c.Quests {
			if c.Quests[i].ID == "bogoma-booma-hunt" {
				c.Quests[i].Enabled = false
			}
		}
		return nil
	})
	quests, _ = a.ListQuests()
	if _, ok := quests["Extermination"]; ok {
		t.Fatal("disabled quest still offered")
	}

	// Start the patrol quest: both players receive and can decode it.
	dl, err := a.StartQuest("Forest 1 Patrol")
	if err != nil {
		t.Fatal(err)
	}
	if dl.Quest.Name != "Forest 1 Patrol" || dl.Quest.EnemyCount() == 0 {
		t.Fatalf("bad quest download: %+v", dl.Quest)
	}
	if dl2, err := b.ReceiveQuest(); err != nil || dl2.Quest.Name != dl.Quest.Name {
		t.Fatalf("Bob did not get the quest: %v", err)
	}

	// Combat telemetry.
	// Both players' first target is enemy 0 and only the killing blow counts
	// as a kill, so let Alice finish before Bob attacks (no race for the kill).
	a.SimulateCombat(3, false)
	waitFor(t, "Alice's kills", func() bool {
		for _, p := range srv.World.Snapshot().Players {
			if p.Name == "Alice" {
				return p.Combat.Kills == 3
			}
		}
		return false
	})
	b.SimulateCombat(1, true)
	waitFor(t, "combat telemetry", func() bool {
		snap := srv.World.Snapshot()
		var alice, bob world.PlayerView
		for _, p := range snap.Players {
			switch p.Name {
			case "Alice":
				alice = p
			case "BotBob":
				bob = p
			}
		}
		return alice.Combat.Kills == 3 && bob.Combat.Deaths == 1 && alice.Combat.DamageDealt > 0 && bob.Combat.DamageTaken > 0
	})
	// Each fight ended with a drop that the fighter picked up.
	for _, name := range []string{"Alice", "BotBob"} {
		var sess int
		for _, p := range srv.World.Snapshot().Players {
			if p.Name == name {
				sess = p.SessionID
			}
		}
		if d, ok := srv.World.PlayerDetail(sess); !ok || len(d.PickedUp) != 1 || d.PickedUp[0].Source != "enemy" {
			t.Fatalf("%s picked up %+v", name, d.PickedUp)
		}
	}

	// Dashboard-facing snapshot is coherent.
	snap := srv.World.Snapshot()
	if len(snap.Chat) != 1 || len(snap.Exchanges) != 1 || len(snap.GuildCards) < 2 {
		t.Fatalf("snapshot: chat=%d exchanges=%d cards=%d", len(snap.Chat), len(snap.Exchanges), len(snap.GuildCards))
	}
	var game *world.RoomView
	for i := range snap.Rooms {
		if snap.Rooms[i].Kind == world.KindGame {
			game = &snap.Rooms[i]
		}
	}
	if game == nil || len(game.Members) != 2 || game.Quest != "bogoma-forest-patrol" {
		t.Fatalf("game room not tracked: %+v", snap.Rooms)
	}

	// Leaving the game puts Bob back in a lobby and Alice is notified.
	if err := b.LeaveGame(); err != nil {
		t.Fatal(err)
	}
	if p, err := a.Expect(protocol.CmdLeaveGame); err != nil || int(p.Flag) != b.ClientID && p.Flag > 3 {
		t.Fatalf("leave not notified: %v", err)
	}

	// Disconnects are cleaned up.
	a.Close()
	b.Close()
	waitFor(t, "disconnect cleanup", func() bool { return len(srv.World.Snapshot().Players) == 0 })
}

// TestLiveConfigReachesClients checks that ship names edited at runtime show
// up for the next login without restarting.
func TestLiveConfigReachesClients(t *testing.T) {
	srv, loginAddr := startServer(t)
	srv.Config.Update(func(c *config.Config) error {
		c.Ships[0].Name = "Renamed"
		c.Welcome.Banner = "$C2New MOTD"
		return nil
	})
	c := mockclient.New("Carol")
	if _, err := c.LoginGate(loginAddr, 0); err != nil {
		t.Fatal(err)
	}
	if c.ShipName != "Renamed" || !strings.Contains(c.Banner, "New MOTD") {
		t.Fatalf("live config not applied: ship=%q banner=%q", c.ShipName, c.Banner)
	}
}

func TestCheatChatCommands(t *testing.T) {
	_, loginAddr := startServer(t)
	c := mockclient.New("Warper")
	c.Logf = t.Logf
	ship, err := c.LoginGate(loginAddr, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.EnterShip(ship, 1); err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	// In a lobby: refused with a ticker message, nothing relayed.
	c.Chat("\tE$$warp 1") // "$$" = literal "$" in the mock's encoder, as a real client sends it
	for {
		p, err := c.Expect(protocol.CmdTextMessage) // skips the lobby ticker first
		if err != nil {
			t.Fatalf("lobby $warp: no reply: %v", err)
		}
		if strings.Contains(string(p.Payload), "only works in a game") {
			break
		}
	}

	if err := c.CreateGame("WarpTest", 0); err != nil {
		t.Fatal(err)
	}
	c.Chat("\tE$$warp 1") // "$$" = literal "$" in the mock's encoder, as a real client sends it
	p, err := c.Expect(protocol.CmdTargetCommand)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{protocol.SubWarp, 0x02, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00}
	if int(p.Flag) != c.ClientID || !bytes.Equal(p.Payload, want) {
		t.Fatalf("warp packet flag=%d payload=% x, want flag=%d % x", p.Flag, p.Payload, c.ClientID, want)
	}

	c.Chat("\tE$$unlock")
	p, err = c.Expect(protocol.CmdLargeBcast)
	if err != nil {
		t.Fatal(err)
	}
	// 256 entries of {05 03 FFFF, client 0, unused 0, flag n, floor, flags}.
	first := []byte{protocol.SubWriteSwitchFlag, 0x03, 0xFF, 0xFF, 0, 0, 0, 0, 0x00, 0x00, 0x00, 0x03}
	if len(p.Payload) != 256*12 || !bytes.Equal(p.Payload[:12], first) || p.Payload[12+8] != 1 {
		t.Fatalf("unlock packet: %d bytes, starts % x", len(p.Payload), p.Payload[:24])
	}
}

func checkChatRelayLogged(t *testing.T, w *world.World) {
	t.Helper()
	sessions := map[string]int{}
	for _, p := range w.Snapshot().Players {
		sessions[p.Name] = p.SessionID
	}
	var recv, relay *world.PacketRecord
	waitFor(t, "chat packets in the log", func() bool {
		recv, relay = nil, nil
		for _, r := range w.Packets.Recent(0) {
			r := r
			switch {
			case r.Command == protocol.CmdChat && r.Dir == "C->S" && r.Session == sessions["Alice"]:
				recv = &r
			case r.Command == protocol.CmdChat && r.Dir == "S->C" && r.Session == sessions["BotBob"]:
				relay = &r
			}
		}
		return recv != nil && relay != nil
	})
	if recv.From != 0 || recv.Player != "Alice" || recv.RoomID == 0 || recv.Ship != 0 {
		t.Errorf("received chat context: %+v", recv.PacketContext)
	}
	if relay.From != sessions["Alice"] || relay.FromName != "Alice" || relay.Player != "BotBob" || relay.RoomID != recv.RoomID {
		t.Errorf("relayed chat context: %+v", relay.PacketContext)
	}
	if !strings.Contains(relay.Summary, "Chat from Alice") || len(relay.Fields) == 0 {
		t.Errorf("relayed chat description: %q, %d fields", relay.Summary, len(relay.Fields))
	}
	// A ship connection is placed on its ship from its first packet (02).
	welcomes := 0
	for _, r := range w.Packets.Recent(0) {
		if r.Command == protocol.CmdStartCrypt {
			welcomes++
			if r.Ship != 0 || r.Stage != "ship" {
				t.Errorf("ship welcome logged with ship %d stage %q", r.Ship, r.Stage)
			}
		}
	}
	if welcomes == 0 {
		t.Error("no ship welcome (02) in the packet log")
	}
}

// TestProbeTraceAndPing runs the synthetic probe against a real server and
// checks the trace it leaves and the ping round trip.
func TestProbeTraceAndPing(t *testing.T) {
	srv, addr := startServer(t)
	before := obs.Logins.Value("ok")
	p := &obs.Prober{LoginAddr: func() string { return addr }}
	r := p.Probe()
	if !r.OK || len(r.Steps) != 2 {
		t.Fatalf("probe: %+v", r)
	}
	if obs.Logins.Value("ok") != before+1 {
		t.Error("login not counted")
	}
	var found bool
	waitFor(t, "the probe's trace", func() bool {
		for _, tv := range obs.Tracing.Recent(50) {
			names := map[string]bool{}
			for _, s := range tv.Spans {
				names[s.Name] = true
			}
			if tv.Name == "login gate connection" && tv.Player == obs.ProbeName && names["ship 1 connection"] && names["lobby"] {
				found = true
			}
		}
		return found
	})

	// A client in a lobby answers a ping; the round trip is measured.
	c := mockclient.New("Pinger")
	ship, err := c.LoginGate(addr, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.EnterShip(ship, 1); err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var sess *Session
	srv.mu.Lock()
	for s := range srv.sessions {
		if s.player.Name() == "Pinger" {
			sess = s
		}
	}
	srv.mu.Unlock()
	if sess == nil {
		t.Fatal("no session for Pinger")
	}
	srv.World.PingSent(sess.player)
	sess.Send(protocol.CmdPing, 0, nil)
	waitFor(t, "the ping reply", func() bool {
		n := srv.World.PlayerView(sess.player).Net
		return n != nil && n.Answered == 1 && n.Sent == 1 && n.LossPct == 0
	})
}
