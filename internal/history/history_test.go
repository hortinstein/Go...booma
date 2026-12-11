package history

import (
	"encoding/binary"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"bogoma/internal/protocol"
	"bogoma/internal/recording"
)

func walk(cid int, x, z float32) []byte {
	b := &protocol.Builder{}
	b.U8(protocol.SubRun).U8(3).U16(uint16(cid)).F32(x).F32(z)
	return b.B
}

// dropItem builds 6x5F: an enemy drop of a Saber (00 01 00) with item id.
func dropItem(floor byte, x, z float32, id uint32) []byte {
	d := make([]byte, 0x28)
	d[0], d[1] = subDropItem, 0x28/4
	d[4], d[5] = floor, 1
	binary.LittleEndian.PutUint32(d[8:], math.Float32bits(x))
	binary.LittleEndian.PutUint32(d[12:], math.Float32bits(z))
	d[0x14+1] = 0x01
	binary.LittleEndian.PutUint32(d[0x14+12:], id)
	return d
}

func pickUp(cid int, floor uint16, id uint32) []byte {
	b := &protocol.Builder{}
	b.U8(subPickUp).U8(3).U16(uint16(cid)).U16(uint16(cid)).U16(floor).U32(id)
	return b.B
}

// TestRebuild records a short game and checks what comes back.
func TestRebuild(t *testing.T) {
	dir := t.TempDir()
	rec, err := recording.Open(dir, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC)
	rec.SetClock(func() time.Time { return clock })
	tick := func(d time.Duration) { clock = clock.Add(d) }
	send := func(sub []byte) {
		rec.Packet(7, 1, protocol.ClientToServer, protocol.Packet{Command: protocol.CmdGameCommand, Payload: sub})
	}

	rec.OpenRoom(recording.Room{ID: 7, Name: "AA", Created: clock})
	rec.Event(7, "join", &recording.Player{Session: 1, Slot: 0, Name: "Nova", Class: "HUmar", Level: 3}, "")
	tick(time.Second)
	send(protocol.BuildFloorChange(0, 1))
	send(protocol.BuildSetPosition(0, 1, 100, 0, 100))
	for i := 1; i <= 10; i++ {
		tick(300 * time.Millisecond)
		send(walk(0, 100+float32(i)*10, 100)) // 100 units in all
	}
	tick(time.Second)
	send(protocol.BuildSetPosition(0, 1, 900, 0, 900)) // a jump: new path, not distance
	send(protocol.BuildEnemyHit(5, 10, false))
	send(protocol.BuildEnemyHit(5, 30, true))
	send(dropItem(1, 905, 905, 0x00810001))
	tick(time.Second)
	send(pickUp(0, 1, 0x00810001))
	send(protocol.BuildPlayerHit(0, 40))
	send(protocol.BuildPlayerHit(0, 25))
	send([]byte{0x89, 2, 0, 0, 0x05, 0x10, 0, 0}) // killed by enemy 5
	send(protocol.BuildPlayerDied(0))
	rec.Packet(7, 1, protocol.ClientToServer, protocol.Packet{Command: protocol.CmdChat, Payload: protocol.HeaderText(0, "\tEhello")})
	send([]byte{0x99, 1, 0, 0}) // a subcommand nobody decodes
	rec.Packet(7, 1, protocol.ServerToClient, protocol.Packet{Command: protocol.CmdPing})
	tick(2 * time.Second)
	rec.Event(7, "leave", &recording.Player{Session: 1, Slot: 0, Name: "Nova"}, "")
	rec.CloseRoom(7)
	rec.Close()

	files, err := recording.List(dir)
	if err != nil || len(files) != 1 || !files[0].Game {
		t.Fatalf("files %v %v", files, err)
	}
	root, _ := os.OpenRoot(dir)
	defer root.Close()
	h, err := Load(root, files[0].File, Data{})
	if err != nil {
		t.Fatal(err)
	}
	if !h.Closed || h.Room.Name != "AA" || h.Seconds != 8 {
		t.Errorf("closed %v name %q seconds %v", h.Closed, h.Room.Name, h.Seconds)
	}
	if len(h.Players) != 1 {
		t.Fatalf("players %+v", h.Players)
	}
	p := h.Players[0]
	if p.Kills != 1 || p.Damage != 30 || p.Hits != 2 || p.Deaths != 1 || p.DamageTaken != 15 || p.TimesHit != 2 || p.PickedUp != 1 || p.Chat != 1 {
		t.Errorf("player %+v", p)
	}
	if math.Abs(p.Distance-100) > 0.01 {
		t.Errorf("distance %v", p.Distance)
	}
	if p.FloorSeconds["Pioneer 2"] != 1 || p.FloorSeconds["Forest 1"] != 7 || p.Left != 8 {
		t.Errorf("floors %v left %v", p.FloorSeconds, p.Left)
	}
	if len(h.Paths) != 2 || h.Paths[0].Floor != 1 || len(h.Paths[0].Points) < 5 {
		t.Errorf("paths %+v", h.Paths)
	}
	if len(h.Drops) != 1 || h.Drops[0].Source != "enemy" || h.Drops[0].X != 905 || h.Drops[0].PickedBy != 1 || h.Drops[0].Item.Kind != "Weapon" {
		t.Errorf("drops %+v", h.Drops)
	}
	var kinds []string
	for _, e := range h.Events {
		kinds = append(kinds, e.Kind)
	}
	if got := strings.Join(kinds, " "); got != "join floor damage damage kill drop pickup hit hit death chat leave" {
		t.Errorf("events: %s", got)
	}
	if h.Events[9].Text != "Nova died to enemy #5 on Forest 1" {
		t.Errorf("death %q", h.Events[9].Text)
	}
	if h.Events[10].Text != "Nova: hello" {
		t.Errorf("chat %q", h.Events[10].Text)
	}
	unknown, ping := false, false
	for _, c := range h.Traffic {
		unknown = unknown || c.Key == "C 6x99" && !c.Known
		ping = ping || c.Key == "S 1D"
	}
	if !unknown || !ping {
		t.Errorf("traffic %+v", h.Traffic)
	}
}

// TestRedaction: login packets reach the disk without credentials or serials.
func TestRedaction(t *testing.T) {
	dir := t.TempDir()
	rec, _ := recording.Open(dir, time.Hour)
	l := protocol.BuildLogin(protocol.Login{Serial: "SERIAL12", AccessKey: "SECRETKEY1234567", CharacterName: "Nova"})
	rec.Packet(0, 1, protocol.ClientToServer, protocol.Packet{Command: protocol.CmdLogin, Payload: l})
	rec.Close()
	files, _ := recording.List(dir)
	if len(files) != 1 || files[0].Game {
		t.Fatalf("files %v", files)
	}
	b, _ := os.ReadFile(dir + "/" + files[0].File)
	for _, s := range []string{"SERIAL12", "SECRETKEY"} {
		if strings.Contains(string(b), s) || strings.Contains(string(b), strings.ToLower(hexOf(s))) {
			t.Errorf("%s reached the disk", s)
		}
	}
	if !strings.Contains(string(b), hexOf("Nova")) {
		t.Error("the character name should be kept")
	}
}

func hexOf(s string) string {
	const digits = "0123456789abcdef"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		b.WriteByte(digits[s[i]>>4])
		b.WriteByte(digits[s[i]&15])
	}
	return b.String()
}
