package protocol

import (
	"net"
	"strings"
	"testing"
)

func field(t *testing.T, d Description, name string) Field {
	t.Helper()
	for _, f := range d.Fields {
		if f.Name == name {
			return f
		}
	}
	t.Fatalf("no field %q in %+v", name, d.Fields)
	return Field{}
}

func TestDescribeHeader(t *testing.T) {
	d := Describe(ServerToClient, Packet{Command: CmdRedirect, Payload: Redirect(net.IPv4(192, 168, 1, 20), 5110)})
	if f := field(t, d, "command"); f.Off != 0 || f.Len != 1 || !strings.Contains(f.Value, "Redirect") {
		t.Errorf("command field %+v", f)
	}
	if f := field(t, d, "size"); f.Off != 2 || f.Len != 2 || !strings.HasPrefix(f.Value, "12 ") {
		t.Errorf("size field %+v", f)
	}
	// Payload offsets are shifted past the 4-byte header.
	if f := field(t, d, "ip"); f.Off != 4 || f.Value != "192.168.1.20" {
		t.Errorf("ip field %+v", f)
	}
	if f := field(t, d, "port"); f.Off != 8 || !strings.HasPrefix(f.Value, "5110 ") {
		t.Errorf("port field %+v", f)
	}
	if !strings.Contains(d.Summary, "192.168.1.20:5110") {
		t.Errorf("summary %q", d.Summary)
	}
}

func TestDescribeLoginMasksCredentials(t *testing.T) {
	p := Packet{Command: CmdLogin, Payload: BuildLogin(Login{GuildCard: 0xFFFF, HardwareID: 0xDEADBEEF,
		Serial: "12345678", AccessKey: "ABCDEFGHIJKL", CharacterName: "Bogo"})}
	d := Describe(ClientToServer, p)
	if f := field(t, d, "serial"); f.Off != HeaderSize+0x38 || f.Value != `"12345678"` {
		t.Errorf("serial %+v", f)
	}
	ak := field(t, d, "access_key")
	if ak.Off != HeaderSize+0x48 || strings.Contains(ak.Value, "CDEFGHIJ") {
		t.Errorf("access key not masked: %+v", ak)
	}
	if f := field(t, d, "character_name"); f.Value != `"Bogo"` {
		t.Errorf("name %+v", f)
	}
	// Every credential range is reported for redaction, including both
	// copies of the access key.
	raw := RawPacket(p)
	for _, s := range d.Secret {
		for i := s.Off; i < s.Off+s.Len; i++ {
			raw[i] = '*'
		}
	}
	if strings.Contains(string(raw), "ABCDEFGHIJKL") {
		t.Errorf("access key survives redaction")
	}
	if !strings.Contains(d.Summary, "Bogo") {
		t.Errorf("summary %q", d.Summary)
	}
}

func TestDescribeSubcommands(t *testing.T) {
	d := Describe(ClientToServer, Packet{Command: CmdGameCommand, Payload: BuildEnemyHit(7, 120, true)})
	if f := field(t, d, "total_damage"); f.Off != HeaderSize+6 || !strings.HasPrefix(f.Value, "120 ") || f.Group != "6x0A EnemyHit" {
		t.Errorf("total_damage %+v", f)
	}
	if !strings.Contains(d.Summary, "Enemy #7") || !strings.Contains(d.Summary, "DEAD") {
		t.Errorf("summary %q", d.Summary)
	}

	d = Describe(ClientToServer, Packet{Command: CmdGameCommand, Payload: BuildSetPosition(2, 1, 10, 0, -5)})
	if f := field(t, d, "x"); f.Value != "10.00" {
		t.Errorf("x %+v", f)
	}
	if !strings.Contains(d.Summary, "Forest 1") {
		t.Errorf("summary %q", d.Summary)
	}

	// 256 switch flags in one 6C: summarised, and the field list is capped.
	d = Describe(ServerToClient, Packet{Command: CmdLargeBcast, Payload: BuildUnlockFloor(1)})
	if !d.More || len(d.Fields) > maxFields {
		t.Errorf("unlock burst: %d fields, more=%v", len(d.Fields), d.More)
	}
	if !strings.Contains(d.Summary, "256 x 6x05 WriteSwitchFlag") {
		t.Errorf("summary %q", d.Summary)
	}
}

func TestDescribeChatAndCharacter(t *testing.T) {
	d := Describe(ServerToClient, Packet{Command: CmdChat, Payload: HeaderText(42, "Bogo\tHello")})
	if d.Summary != `Chat from Bogo (GC 42): "Hello"` {
		t.Errorf("chat summary %q", d.Summary)
	}
	raw := NewCharacterRaw("Hunter", 2, 3, 5, 77)
	d = Describe(ClientToServer, Packet{Command: CmdPlayerData, Payload: raw})
	if f := field(t, d, "class"); f.Value != "2 HUcast" || f.Off != HeaderSize+offClass {
		t.Errorf("class %+v", f)
	}
	if !strings.Contains(d.Summary, "Hunter Lv5 HUcast / Bluefull, 77 meseta") {
		t.Errorf("summary %q", d.Summary)
	}
}

// Every field must lie inside the packet, whatever the bytes.
func FuzzDescribe(f *testing.F) {
	f.Add(byte(CmdLogin), byte(0), BuildLogin(Login{Serial: "1", AccessKey: "2"}))
	f.Add(byte(CmdJoinLobby), byte(1), func() []byte { _, p := JoinLobby(0, 0, 0, 1, 0, []LobbyPlayer{{Name: "A"}}); return p }())
	f.Add(byte(CmdGameCommand), byte(0), BuildUnlockFloor(2))
	f.Add(byte(CmdTargetCommand), byte(1), []byte{0x06, 0x00, 0x00, 0x00, 0xFF, 0xFF, 0xFF, 0x7F})
	f.Add(byte(CmdShipSelect), byte(3), []byte{1, 2, 3})
	f.Fuzz(func(t *testing.T, cmd, flag byte, payload []byte) {
		for _, dir := range []Direction{ClientToServer, ServerToClient} {
			d := Describe(dir, Packet{Command: cmd, Flag: flag, Payload: payload})
			size := HeaderSize + len(payload)
			for _, fl := range d.Fields {
				if fl.Off < 0 || fl.Len < 0 || fl.Off+fl.Len > size {
					t.Fatalf("cmd %02X field %+v outside %d-byte packet", cmd, fl, size)
				}
			}
			for _, s := range d.Secret {
				if s.Off < 0 || s.Off+s.Len > size {
					t.Fatalf("secret %+v outside packet", s)
				}
			}
		}
	})
}

func TestJoinGameVariations(t *testing.T) {
	var v Variations
	v[3] = [2]uint32{2, 1}
	_, p := JoinGame(0, 0, 0, 0, 0, v, [4]*LobbyPlayer{})
	if U32At(p, 3*8) != 2 || U32At(p, 3*8+4) != 1 || len(p) != 0x10C {
		t.Fatalf("variations not encoded: %x", p[:0x20])
	}
	d := Describe(ServerToClient, Packet{Command: CmdJoinGame, Payload: p})
	found := false
	for _, f := range d.Fields {
		if f.Name == "variations" && strings.Contains(f.Note, "Caves 1 2/1") {
			found = true
		}
	}
	if !found {
		t.Fatalf("variations note missing: %+v", d.Fields)
	}
}
