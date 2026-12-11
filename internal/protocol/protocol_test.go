package protocol

import (
	"net"
	"testing"
	"time"
)

// TestStructSizes pins the sizes of the wire structures against the values in
// newserv's CommandFormats.hh. If one of these fails, the Dreamcast client will
// misparse the packet.
func TestStructSizes(t *testing.T) {
	checks := []struct {
		name string
		got  int
		want int
	}{
		{"9A login check", len(BuildLoginCheck(LoginCheck{})), 0xDC},
		{"9D login", len(BuildLogin(Login{})), 0xC8},
		{"04 client config", len(ClientConfig(1)), 0x08},
		{"19 redirect", len(Redirect(net.IPv4(1, 2, 3, 4), 1)), 0x08},
		{"B1 server time", len(ServerTime(time.Time{})), 0x1C},
		{"44 open file", len(OpenFile("x", "q.bin", 1)), 0x38},
		{"13 write file", len(WriteFileChunk("q.bin", []byte{1})), 0x414},
		{"C1 create game", len(BuildCreateGame("g", "", 0)), 0x2C},
		{"6x06 guild card", len(BuildGuildCardSub(GuildCard{})), 0x84},
		{"6x3F set position", len(BuildSetPosition(0, 0, 0, 0, 0)), 0x18},
		{"6x0A enemy hit", len(BuildEnemyHit(0, 0, false)), 0x0C},
		{"6x4B hit", len(BuildPlayerHit(0, 0)), 0x10},
		{"character block", len(NewCharacterRaw("A", 0, 0, 1, 0)), 0x41C},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s: size %#x, want %#x", c.name, c.got, c.want)
		}
	}
	_, menu := Menu("SHIP", 1, []MenuItem{{Name: "a"}, {Name: "b"}})
	if len(menu) != 3*0x1C {
		t.Errorf("menu size %#x", len(menu))
	}
	_, join := JoinLobby(0, 0, 0, 0, 0, []LobbyPlayer{{Raw: NewCharacterRaw("A", 0, 0, 1, 0)}})
	if len(join) != 0x0C+0x43C {
		t.Errorf("join lobby size %#x", len(join))
	}
	_, game := JoinGame(0, 0, 0, 0, 0, Variations{}, [4]*LobbyPlayer{})
	if len(game) != 0x10C {
		t.Errorf("join game size %#x", len(game))
	}
	_, qm := QuestMenu([]QuestMenuEntry{{}})
	if len(qm) != 0x98 {
		t.Errorf("quest menu entry size %#x", len(qm))
	}
}

func TestCharacterRoundTrip(t *testing.T) {
	raw := NewCharacterRaw("Sonic", 2, 6, 12, 345)
	c, err := ParseCharacter(append(raw, make([]byte, 0xD4)...))
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "Sonic" || c.ClassName() != "HUcast" || c.SectionIDName() != "Redria" || c.Level != 12 || c.Meseta != 345 {
		t.Fatalf("bad parse: %+v", c)
	}
	if c.NumItems != 1 || !c.Items[0].Equipped {
		t.Fatalf("bad inventory: %+v", c.Items)
	}
}

func TestLoginRoundTrip(t *testing.T) {
	l := ParseLogin(BuildLogin(Login{GuildCard: 42, Serial: "1A2B3C4D", AccessKey: "ABCDEFGHIJKL", CharacterName: "Tails", HardwareID: 0x123456}))
	if l.GuildCard != 42 || l.Serial != "1A2B3C4D" || l.AccessKey != "ABCDEFGHIJKL" || l.CharacterName != "Tails" || l.HardwareID != 0x123456 {
		t.Fatalf("bad login parse: %+v", l)
	}
	lc := ParseLoginCheck(BuildLoginCheck(LoginCheck{Serial: "1A2B3C4D", AccessKey: "KEY"}))
	if lc.Serial != "1A2B3C4D" || lc.AccessKey != "KEY" {
		t.Fatalf("bad 9A parse: %+v", lc)
	}
}

func TestColor(t *testing.T) {
	if got := AddColor("$C6Hi$$"); got != "\tC6Hi$" {
		t.Fatalf("AddColor: %q", got)
	}
	if got := StripColor("\tE\tC6Hi"); got != "Hi" {
		t.Fatalf("StripColor: %q", got)
	}
}

func TestSubcommands(t *testing.T) {
	p := append(BuildEnemyHit(5, 120, true), BuildPlayerDied(2)...)
	subs := SplitSubcommands(p)
	if len(subs) != 2 {
		t.Fatalf("got %d subcommands", len(subs))
	}
	h, ok := subs[0].EnemyHit()
	if !ok || h.TotalDamage != 120 || !h.Dead() || h.EnemyIndex != 5 {
		t.Fatalf("bad enemy hit: %+v", h)
	}
	if subs[1].Num != SubPlayerDied || subs[1].ClientID() != 2 {
		t.Fatalf("bad died: %+v", subs[1])
	}
	pos, ok := SplitSubcommands(BuildSetPosition(1, 1, 10, 20, 30))[0].Position()
	if !ok || pos.Floor != 1 || pos.X != 10 || pos.Z != 30 {
		t.Fatalf("bad position: %+v", pos)
	}
	gc, ok := ParseGuildCard(BuildGuildCardSub(GuildCard{GuildCard: 77, Name: "Amy", Description: "hi", SectionID: 3, Class: 1}))
	if !ok || gc.GuildCard != 77 || gc.Name != "Amy" || gc.Description != "hi" || gc.SectionID != 3 {
		t.Fatalf("bad guild card: %+v", gc)
	}
}

// TestEncryptedConn runs a full encrypted exchange over an in-memory pipe.
func TestEncryptedConn(t *testing.T) {
	a, b := net.Pipe()
	srv, cli := NewConn(a), NewConn(b)
	cli.IsClient = true
	srv.EnableEncryption(111, 222)
	cli.EnableEncryption(222, 111)
	go func() {
		srv.WritePacket(CmdChat, 0, HeaderText(5, "hello")) // odd length: exercises padding
	}()
	p, err := cli.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	gc, text := ParseHeaderText(p.Payload)
	if p.Command != CmdChat || gc != 5 || text != "hello" {
		t.Fatalf("got %02X %d %q", p.Command, gc, text)
	}
	go func() { cli.WritePacket(CmdPing, 0, nil) }()
	p, err = srv.ReadPacket()
	if err != nil || p.Command != CmdPing {
		t.Fatalf("got %+v %v", p, err)
	}
}

// Captured from PSO Ver.2 (US) in Flycast logging in for the first time.
func TestParseRealDCv2Login(t *testing.T) {
	nineA := make([]byte, 0xDC)
	copy(nineA[0x20:], "1A2B3C4D")
	copy(nineA[0x30:], "AbCd1234")
	copy(nineA[0x40:], []byte{0x00, 0x00, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC, 0x26, 0, 0, 0})
	copy(nineA[0x4C:], "0F1E2D3C")
	lc := ParseLoginCheck(nineA)
	if lc.Serial != "1A2B3C4D" || lc.AccessKey != "AbCd1234" || lc.SubVersion != 0x26 ||
		lc.Hardware != 0x0000123456789ABC || lc.HardwareID != "0F1E2D3C" {
		t.Fatalf("9A: %+v", lc)
	}

	nineD := make([]byte, 0x130)
	copy(nineD, []byte{0x00, 0x00, 0xFF, 0xFF, 0xFF, 0xFF, 0x00, 0x00,
		0x00, 0x00, 0x12, 0x34, 0x56, 0x78, 0x9A, 0xBC, 0x26, 0, 0, 0, 0x00, 0x01})
	copy(nineD[0x38:], "1A2B3C4D")
	copy(nineD[0x48:], "AbCd1234")
	l := ParseLogin(nineD)
	if l.PlayerTag != 0xFFFF0000 || l.GuildCard != 0xFFFF || l.HardwareID != lc.Hardware ||
		l.SubVersion != 0x26 || l.Serial != "1A2B3C4D" {
		t.Fatalf("9D: %+v", l)
	}
}
