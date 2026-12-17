package server

import (
	"strings"
	"testing"

	"bogoma/internal/bots"
	"bogoma/internal/mockclient"
	"bogoma/internal/protocol"
)

// expectChatFrom waits for a chat line from name containing want.
func expectChatFrom(t *testing.T, c *mockclient.Client, name, want string) {
	t.Helper()
	for i := 0; i < 10; i++ {
		p, err := c.Expect(protocol.CmdChat)
		if err != nil {
			t.Fatalf("waiting for %s to say %q: %v", name, want, err)
		}
		_, text := protocol.ParseHeaderText(p.Payload)
		text = protocol.StripColor(text)
		if strings.HasPrefix(text, name+"\t") && strings.Contains(text, want) {
			return
		}
	}
	t.Fatalf("%s never said %q", name, want)
}

// expectDrop waits for a 6x5D and decodes it.
func expectDrop(t *testing.T, c *mockclient.Client) protocol.ItemDrop {
	t.Helper()
	for i := 0; i < 50; i++ {
		p, err := c.Expect(protocol.CmdGameCommand)
		if err != nil {
			t.Fatalf("waiting for a drop: %v", err)
		}
		for _, sub := range protocol.SplitSubcommands(p.Payload) {
			if d, ok := sub.ItemDrop(); ok && sub.Num == protocol.SubDropStacked {
				return d
			}
		}
	}
	t.Fatal("no 6x5D")
	return protocol.ItemDrop{}
}

func TestServerBot(t *testing.T) {
	srv, loginAddr := startServer(t)
	store, _ := bots.Open("")
	b := srv.NewBots(store)
	go b.Run()
	def := bots.Example()
	def.Greeting = ""
	def.Script = "stop"
	def, err := b.Put(def)
	if err != nil {
		t.Fatal(err)
	}

	// Alice is in the lobby first: she is told about the bot with 68.
	a := mockclient.New("Alice")
	a.Logf = t.Logf
	ship, err := a.LoginGate(loginAddr, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.EnterShip(ship, 1); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := b.Start(def.ID); err != nil {
		t.Fatal(err)
	}
	p, err := a.Expect(protocol.CmdAddToLobby)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, joined := protocol.ParseJoinLobby(p.Payload)
	if len(joined) != 1 || joined[0].Name != "Gifty" || joined[0].GuildCard == 0 {
		t.Fatalf("68 lists %+v", joined)
	}
	// The look chosen in the dashboard is what the others see.
	if c, err := protocol.ParseCharacter(joined[0].Raw); err != nil || c.Look.Hair != def.Look.Hair ||
		c.Look.Costume != def.Look.Costume || c.Look.HairRGB != def.Look.HairRGB || c.Look.ClassFlags != 0x45 {
		t.Errorf("68 look %+v, want %+v (%v)", c.Look, *def.Look, err)
	}
	if c, err := protocol.ParseCharacter(joined[0].Raw); err != nil || c.Name != "Gifty" || c.Level != 20 || c.Class != 3 {
		t.Fatalf("bot character %+v %v", c, err)
	}

	// Bob arrives later: the bot is in his 67 member list, and his 6x1F
	// ("where is everyone?") gets a 6x20 from the bot once it has a spot.
	bob := mockclient.New("Bob")
	bob.Logf = t.Logf
	ship, _ = bob.LoginGate(loginAddr, 0)
	if err := bob.EnterShip(ship, 1); err != nil {
		t.Fatal(err)
	}
	defer bob.Close()
	found := false
	for _, m := range bob.Lobby {
		found = found || m.Name == "Gifty"
	}
	if !found {
		t.Fatalf("Bob's lobby: %+v", bob.Lobby)
	}
	a.Move(15, 100, 0, 50)
	waitFor(t, "Alice's position", func() bool { return srv.World.WhereIs(srv.World.Players()[0]).Known })
	if err := b.Goto(def.ID, "Alice"); err != nil {
		t.Fatal(err)
	}
	bob.Send(protocol.CmdGameCommand, 0, protocol.BuildFloorChange(bob.ClientID, 15))
	for i := 0; ; i++ {
		p, err := bob.Expect(protocol.CmdTargetCommand)
		if err != nil {
			t.Fatal("no 6x20 from the bot:", err)
		}
		if p.Payload[0] == protocol.SubSetPosition20 {
			pos, _ := protocol.Subcommand{Num: p.Payload[0], Data: p.Payload}.Position()
			if pos.X < 70 || pos.X > 130 {
				t.Errorf("bot placed at %+v, expected near Alice (100, 50)", pos)
			}
			break
		}
	}

	// Chat rules.
	a.Chat("hello there")
	expectChatFrom(t, a, "Gifty", "Hi Alice!")
	// Cooldown: a second hello within 10 s is ignored, so the next line is
	// the gift answer.
	a.Chat("hello again")
	a.Chat("can I have a gift?")
	expectChatFrom(t, a, "Gifty", "Here you go, Alice: Saber +3!")
	expectChatFrom(t, a, "Gifty", "waiting for you in your next game")
	waitFor(t, "a queued drop for Alice", func() bool {
		v := b.View()
		return len(v.Pending) == 1 && v.Pending[0].Player == "Alice"
	})

	// In a game, once her position is known, the queued Saber drops.
	if err := a.CreateGame("gifts", 0); err != nil {
		t.Fatal(err)
	}
	a.Move(0, 10, 0, 20)
	d := expectDrop(t, a)
	if d.Item.ID != 0xCC000000 || d.Item.Data1 != [12]byte{0, 1, 0, 3, 0, 0, 0, 0, 0, 0, 0, def.Tag} || d.Item.Data2 != [4]byte{} {
		t.Fatalf("drop %+v", d.Item)
	}
	if d.X != 18 || d.Z != 28 || d.Floor != 0 {
		t.Errorf("dropped at floor %d (%v, %v)", d.Floor, d.X, d.Z)
	}

	// The bot joins her game (65), and a drop from the dashboard lands now.
	if err := b.Follow(def.ID, "Alice"); err != nil {
		t.Fatal(err)
	}
	p, err = a.Expect(protocol.CmdAddToGame)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, pl := protocol.ParseJoinLobby(p.Payload); len(pl) != 1 || pl[0].Name != "Gifty" {
		t.Fatalf("65 lists %+v", pl)
	}
	if _, err := b.Drop(def.ID, "Monomate x2", "nearest"); err != nil {
		t.Fatal(err)
	}
	d = expectDrop(t, a)
	if d.Item.ID != 0xCC000001 || d.Item.Data1[5] != 2 || d.Item.Data1[11] != 0 {
		t.Fatalf("second drop %+v", d.Item)
	}
	// Picking it up is attributed to the bot.
	a.Send(protocol.CmdGameCommand, 0, protocol.BuildPickUp(a.ClientID, 0, d.Item.ID))
	waitFor(t, "pickup", func() bool {
		for _, e := range srv.World.Snapshot().Combat {
			if e.Kind == "pickup" && strings.Contains(e.Details, "from Gifty") {
				return true
			}
		}
		return false
	})

	// When Alice leaves, the bot doesn't stay behind as the game's leader.
	a.LeaveGame()
	waitFor(t, "bot back in its lobby", func() bool {
		v := b.View()
		return len(v.Bots) == 1 && strings.HasPrefix(v.Bots[0].Room, "Block 1 / Lobby 1")
	})
	if err := b.Stop(def.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.Expect(protocol.CmdLeaveLobby); err != nil {
		t.Fatal(err)
	}
}

// TestHeldTagged checks that a tagged weapon in a character's 61 is found.
func TestHeldTagged(t *testing.T) {
	srv, loginAddr := startServer(t)
	store, _ := bots.Open("")
	b := srv.NewBots(store)
	def, err := b.Put(bots.Example())
	if err != nil {
		t.Fatal(err)
	}
	a := mockclient.New("Alice")
	ship, _ := a.LoginGate(loginAddr, 0)
	if err := a.EnterShip(ship, 1); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	// The mock's character holds one Saber; mark it as the bot's and
	// send the character again, as a client does with 98.
	raw := protocol.NewCharacterRaw("Alice", 0, 6, 10, 0)
	raw[4+8+11] = def.Tag
	a.Send(protocol.CmdLeaveGameReq, 0, raw)
	waitFor(t, "the tagged Saber", func() bool {
		h := b.View().Held
		return len(h) == 1 && h[0].Player == "Alice" && h[0].Bot == "Gifty"
	})
}
