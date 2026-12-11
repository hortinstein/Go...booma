package ninja

import (
	"encoding/binary"
	"math"
	"testing"
)

type buf []byte

func (b *buf) u8(v ...byte) { *b = append(*b, v...) }
func (b *buf) u16(v ...int) {
	for _, x := range v {
		*b = binary.LittleEndian.AppendUint16(*b, uint16(x))
	}
}
func (b *buf) u32(v ...int) {
	for _, x := range v {
		*b = binary.LittleEndian.AppendUint32(*b, uint32(x))
	}
}
func (b *buf) f32(v ...float32) {
	for _, x := range v {
		*b = binary.LittleEndian.AppendUint32(*b, math.Float32bits(x))
	}
}

// triangle builds an NJCM file: one object at (1,2,3) with a model of one
// textured strip (3 vertices, texture 1, UVs in 1/256 units).
func triangle() []byte {
	var d buf
	// object (0x34 bytes): flags rotate+scale off, model at 0x34
	d.u32(0x06, 0x34)
	d.f32(1, 2, 3)
	d.u32(0, 0, 0)
	d.f32(1, 1, 1)
	d.u32(0, 0)
	// model at 0x34: vertex list at 0x4C, polygon list at 0x4C+44+4
	d.u32(0x4C, 0x4C+44+4)
	d.f32(0, 0, 0, 1)
	// vertex chunk 0x22 (position only): 3 vertices = 36 bytes, words 10
	d.u8(0x22, 0)
	d.u16(10, 0, 3)
	d.f32(0, 0, 0, 1, 0, 0, 0, 1, 0)
	d.u8(0xFF, 0, 0, 0)
	// polygon list: tiny chunk texture 1, strip 0x41, end
	d.u8(0x08, 0)
	d.u16(1)
	d.u8(0x41, 0)
	d.u16(11, 1, 3, 0, 0, 0, 1, 256, 0, 2, 0, 256)
	d.u8(0xFF, 0)
	var f buf
	f.u8([]byte("NJCM")...)
	f.u32(len(d))
	return append(f, d...)
}

func TestParseTriangle(t *testing.T) {
	m, err := Parse(triangle())
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Bones) != 1 || len(m.Groups) != 1 {
		t.Fatalf("bones %d groups %d", len(m.Bones), len(m.Groups))
	}
	g := m.Groups[0]
	if g.Tex != 1 || len(g.Pos) != 9 {
		t.Fatalf("tex %d pos %v", g.Tex, g.Pos)
	}
	want := []float32{1, 2, 3, 2, 2, 3, 1, 3, 3}
	for i := range want {
		if g.Pos[i] != want[i] {
			t.Fatalf("pos %v, want %v", g.Pos, want)
		}
	}
	if g.UV[2] != 1 || g.UV[3] != 1 || g.UV[5] != 0 {
		t.Errorf("uv %v", g.UV)
	}
}

func TestStripWinding(t *testing.T) {
	// A negative strip length flips the first triangle's winding.
	d := triangle()
	off := len(d) - 2 - 18 - 2 // the strip length field
	binary.LittleEndian.PutUint16(d[off:], uint16(0xFFFD))
	m, err := Parse(d)
	if err != nil {
		t.Fatal(err)
	}
	if p := m.Groups[0].Pos; p[3] != 1 || p[4] != 3 {
		t.Errorf("flipped strip pos %v", p)
	}
}

func TestParseRejectsBadData(t *testing.T) {
	good := triangle()
	cases := map[string][]byte{
		"empty":   nil,
		"no njcm": []byte("NJTL\x00\x00\x00\x00"),
		"short":   append([]byte("NJCM\x10\x00\x00\x00"), make([]byte, 16)...),
		"bad pointer": func() []byte {
			d := append([]byte(nil), good...)
			binary.LittleEndian.PutUint32(d[8+4:], 0xFFFF)
			return d
		}(),
		"unknown chunk": func() []byte { d := append([]byte(nil), good...); d[len(d)-2] = 0xF6; return d }(),
	}
	for name, d := range cases {
		if _, err := Parse(d); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestCyclicTreeStops(t *testing.T) {
	d := triangle()
	binary.LittleEndian.PutUint32(d[8+48:], 0x100000) // sibling far outside
	if _, err := Parse(d); err == nil {
		t.Error("sibling outside model accepted")
	}
	d = triangle()
	// A second object at the end whose sibling is itself: the walk must
	// stop at the bone limit instead of looping forever.
	n := len(d) - 8
	obj := make([]byte, 0x34)
	copy(obj, d[8:8+0x34])
	binary.LittleEndian.PutUint32(obj[48:], uint32(n)) // sibling -> itself
	binary.LittleEndian.PutUint32(obj[4:], 0)
	d = append(d, obj...)
	binary.LittleEndian.PutUint32(d[4:], uint32(len(d)-8))
	binary.LittleEndian.PutUint32(d[8+48:], uint32(n))
	if _, err := Parse(d); err == nil {
		t.Error("self-referencing sibling accepted")
	}
}

func FuzzParse(f *testing.F) {
	f.Add(triangle())
	f.Fuzz(func(t *testing.T, d []byte) {
		if m, err := Parse(d); err == nil {
			for _, g := range m.Groups {
				if len(g.Pos)%9 != 0 || len(g.UV)*3 != len(g.Pos)*2 {
					t.Fatalf("group sizes pos %d uv %d", len(g.Pos), len(g.UV))
				}
			}
		}
	})
}

func TestRender(t *testing.T) {
	m, err := Parse(triangle())
	if err != nil {
		t.Fatal(err)
	}
	img := Render([]Part{{Model: m}}, View{CX: 1.5, CZ: 3, Y0: 1.9, Y1: 3.1}, 40, 40)
	painted := 0
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0 {
			painted++
		}
	}
	if painted < 100 || painted > 1200 {
		t.Errorf("%d pixels painted", painted)
	}
}
