package mapgeo

import (
	"encoding/binary"
	"math"
	"os"
	"strings"
	"testing"

	"bogoma/internal/disc"
)

type buf struct{ b []byte }

func (w *buf) u32(v uint32) { w.b = binary.LittleEndian.AppendUint32(w.b, v) }
func (w *buf) f(v float32)  { w.u32(math.Float32bits(v)) }

// footer appends a REL footer whose root is at root.
func (w *buf) footer(root uint32) {
	w.u32(0) // relocations offset
	w.u32(0) // relocation count
	w.u32(0)
	w.u32(0)
	w.u32(root)
	w.u32(0)
	w.u32(0)
	w.u32(0)
}

func face(w *buf, v [3][3]float32, n [3]float32, flags uint32) {
	for _, p := range v {
		w.f(p[0])
		w.f(p[1])
		w.f(p[2])
	}
	w.f(n[0])
	w.f(n[1])
	w.f(n[2])
	w.f(0)
	w.f(0)
	w.f(0)
	w.f(1)
	w.u32(flags)
}

// collisionREL: two floor triangles (one at y=0, one wall-top at y=150),
// one wall, one invisible barrier, laid out like the real files.
func collisionREL() []byte {
	w := &buf{}
	face(w, [3][3]float32{{0, 0, 0}, {100, 0, 0}, {0, 0, 100}}, [3]float32{0, 1, 0}, 0x101)
	face(w, [3][3]float32{{0, 0, 0}, {0, 50, 0}, {100, 0, 0}}, [3]float32{0, 0, 1}, 0x120)
	face(w, [3][3]float32{{0, 150, 0}, {50, 150, 0}, {0, 150, 50}}, [3]float32{0, 1, 0}, 0x120)
	face(w, [3][3]float32{{0, 0, 0}, {0, 10, 0}, {10, 0, 0}}, [3]float32{0, 0, 1}, FlagInvisible)
	mesh := uint32(len(w.b))
	w.u32(4) // face count
	w.u32(0) // faces at 0
	table := uint32(len(w.b))
	w.u32(mesh)
	for i := 0; i < 5; i++ {
		w.u32(0)
	}
	root := uint32(len(w.b))
	w.u32(table)
	w.footer(root)
	return w.b
}

func TestParseCollisionAndRender(t *testing.T) {
	fs, err := ParseCollision(collisionREL())
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 4 || fs[0].Flags != 0x101 || fs[0].V[1][0] != 100 || fs[0].Normal[1] != 1 {
		t.Fatalf("faces %+v", fs)
	}
	svg, b, err := RenderSVG(fs, "test <map>")
	if err != nil {
		t.Fatal(err)
	}
	s := string(svg)
	// One floor band (the wall top isn't floor), one wall path.
	if strings.Count(s, "<path") != 2 || !strings.Contains(s, "test &lt;map&gt;") {
		t.Fatalf("svg:\n%s", s)
	}
	if b.X0 != -10 || b.Z0 != -10 || b.X1 != 110 || b.Z1 != 110 {
		t.Fatalf("bounds %+v", b)
	}
	if !strings.Contains(s, `width="120" height="120"`) {
		t.Fatalf("svg size: %s", s[:120])
	}
}

func TestParseSections(t *testing.T) {
	w := &buf{}
	arr := uint32(len(w.b))
	for i := 0; i < 2; i++ {
		w.u32(uint32(i + 1))
		w.f(float32(-480 + 320*i))
		w.f(0)
		w.f(-480)
		w.u32(0)
		w.u32(uint32(0x8000 * i))
		w.u32(0)
		for k := 0; k < 8; k++ { // radius, model pointers, ...
			w.u32(0)
		}
	}
	root := uint32(len(w.b))
	w.u32(2)
	w.f(800)
	w.u32(arr)
	w.u32(0)
	w.footer(root)
	ss, err := ParseSections(w.b)
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 2 || ss[1].ID != 2 || ss[1].Pos[0] != -160 || ss[1].Angle[1] != 0x8000 {
		t.Fatalf("%+v", ss)
	}
}

func TestParseRejectsBadPointers(t *testing.T) {
	for _, d := range [][]byte{nil, make([]byte, 0x1F), make([]byte, 0x40)} {
		if _, err := ParseCollision(d); err == nil {
			t.Errorf("collision accepted %d bytes", len(d))
		}
	}
	d := collisionREL()
	binary.LittleEndian.PutUint32(d[4*0x44:], 1<<30) // absurd face count
	if _, err := ParseCollision(d); err == nil {
		t.Error("absurd face count accepted")
	}
}

func FuzzParse(f *testing.F) {
	f.Add(collisionREL())
	f.Fuzz(func(t *testing.T, d []byte) {
		if fs, err := ParseCollision(d); err == nil {
			RenderSVG(fs, "x")
		}
		ParseSections(d)
	})
}

func TestAreaNames(t *testing.T) {
	if Areas[3].Scene(2) != "MAP_CAVE01_02" || Areas[1].Scene(0) != "MAP_FOREST01" || Key(10, 2) != "0A-02" {
		t.Fatal(Areas[3].Scene(2), Areas[1].Scene(0), Key(10, 2))
	}
}

// With BOGOMA_DISC set, every online layout must parse and render.
func TestRealDiscMaps(t *testing.T) {
	path := os.Getenv("BOGOMA_DISC")
	if path == "" {
		t.Skip("set BOGOMA_DISC to a disc image to run")
	}
	img, err := disc.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer img.Close()
	for _, a := range Areas {
		for l := 0; l < a.Layouts; l++ {
			d, err := img.ReadFile("PSO/SCENE/" + a.Scene(l) + "C.REL")
			if err != nil {
				t.Fatal(err)
			}
			fs, err := ParseCollision(d)
			if err != nil {
				t.Fatalf("%s: %v", a.Scene(l), err)
			}
			if _, _, err := RenderSVG(fs, a.Name); err != nil {
				t.Fatalf("%s: %v", a.Scene(l), err)
			}
			n, _ := img.ReadFile("PSO/SCENE/" + a.Scene(l) + "N.REL")
			if ss, err := ParseSections(n); err != nil || len(ss) == 0 {
				t.Fatalf("%s sections: %d %v", a.Scene(l), len(ss), err)
			}
		}
	}
}

func TestSectionToWorld(t *testing.T) {
	s := Section{Pos: [3]float32{100, 5, -200}}
	if got := s.ToWorld([3]float32{10, 1, 20}); got != [3]float32{110, 6, -180} {
		t.Errorf("no rotation: %v", got)
	}
	s.Angle[1] = 0x4000 // a quarter turn
	got := s.ToWorld([3]float32{10, 0, 0})
	if d := float64(got[0]-100) * float64(got[0]-100); d > 1e-6 || got[2] > -209.99 || got[2] < -210.01 {
		t.Errorf("quarter turn: %v", got)
	}
}
