package gamedata

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestParseDoorsFences(t *testing.T) {
	ent := func(typ uint16, section uint16, x, z float32, rot uint32, size float32, p4 uint32) []byte {
		e := make([]byte, 0x44)
		binary.LittleEndian.PutUint16(e, typ)
		binary.LittleEndian.PutUint16(e[0x0C:], section)
		binary.LittleEndian.PutUint32(e[0x10:], math.Float32bits(x))
		binary.LittleEndian.PutUint32(e[0x18:], math.Float32bits(z))
		binary.LittleEndian.PutUint32(e[0x20:], rot)
		binary.LittleEndian.PutUint32(e[0x28:], math.Float32bits(size))
		binary.LittleEndian.PutUint32(e[0x34:], p4)
		return e
	}
	// Forest 1's entries: a door (0x0080), a console (0x0081), a fence (0x0082)
	// turned a quarter and long (size 4), and an item box that isn't parsed.
	var d []byte
	d = append(d, ent(0x0080, 2, 13, 116, 0x2a00, 1, 0x602)...)
	d = append(d, ent(0x0081, 7, 41, 142, 0, 1, 0x3c)...)
	d = append(d, ent(0x0082, 5, 81, 582, 0xc000, 4, 0x1e)...)
	d = append(d, ent(0x0088, 5, 0, 0, 0, 1, 0)...)
	got := parseDoors(d)
	if len(got) != 3 {
		t.Fatalf("parsed %d, want 3: %+v", len(got), got)
	}
	if got[0].Fence || got[0].Flag != 2 || got[1].Flag != 0x3c || !got[1].Console {
		t.Errorf("door/console %+v %+v", got[0], got[1])
	}
	f := got[2]
	if !f.Fence || f.Flag != 0x1e || f.Size != 4 || math.Abs(f.Rot-1.5*math.Pi) > 1e-6 || f.Section != 5 {
		t.Errorf("fence %+v", f)
	}
}
