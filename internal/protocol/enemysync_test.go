package protocol

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"
)

// sub builds one subcommand from little-endian words after the 4-byte header.
func sub(num byte, hdr uint16, words ...any) []byte {
	b := []byte{num, 0, 0, 0}
	binary.LittleEndian.PutUint16(b[2:], hdr)
	for _, w := range words {
		switch v := w.(type) {
		case uint16:
			b = binary.LittleEndian.AppendUint16(b, v)
		case uint32:
			b = binary.LittleEndian.AppendUint32(b, v)
		case float32:
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
		}
	}
	b[1] = byte(len(b) / 4)
	return b
}

func TestDescribeEnemySync(t *testing.T) {
	for _, c := range []struct {
		payload []byte
		want    string
	}{
		{sub(SubDragonActions12, 0x1000, uint16(2), uint16(5), uint32(1), float32(10), float32(-3)), "Dragon: phase 2, attack 5 at client 1"},
		{sub(SubDeRolLeTarget, 0x1001, uint16(0), uint16(3), uint32(0xFFFF)), "De Rol Le: phase 0, attack 3 at no target"},
		{sub(SubVolOptActions, 0x1002, uint16(3), uint16(2), uint16(0), uint16(0)), "Vol Opt: missiles at client 2"},
		{sub(SubAttackTargets, 1, uint32(2), uint16(0x1022), uint16(0), uint16(0x4005), uint16(1)), "Client 1's strike hit enemy #34, object #5"},
		{sub(SubSetEntitySetFlags, 0x1003, uint16(1), uint16(0x10)), "Set flags 0x0010 on enemy #3"},
		{sub(SubEnemyStatusUlt, 0x1004, uint32(0x20)), "enemy #4: frozen (Ultimate)"},
		{sub(SubEnemyState, 0x1022, uint16(34), uint16(55), uint32(0x200|0x800)), "Enemy #34 hit, total damage 55: DEAD (hit)"},
	} {
		d := Describe(ClientToServer, Packet{Command: CmdGameCommand, Payload: c.payload})
		if !strings.Contains(d.Summary, c.want) {
			t.Errorf("%02X: summary %q, want %q", c.payload[0], d.Summary, c.want)
		}
		for _, f := range d.Fields {
			if f.Off+f.Len > HeaderSize+len(c.payload) {
				t.Errorf("%02X: field %s outside the packet", c.payload[0], f.Name)
			}
		}
	}
	// A target count beyond the data must not read past the subcommand.
	d := Describe(ClientToServer, Packet{Command: CmdGameCommand, Payload: sub(SubAttackTargets, 0, uint32(9))})
	if !strings.Contains(d.Summary, "hit nothing") {
		t.Errorf("summary %q", d.Summary)
	}
}
