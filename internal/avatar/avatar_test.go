package avatar

import (
	"bytes"
	"image/png"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"bogoma/internal/disc"
	"bogoma/internal/ninja"
	"bogoma/internal/protocol"
)

func TestOpenNeedsModels(t *testing.T) {
	if _, err := Open(fstest.MapFS{}); err == nil {
		t.Error("empty directory accepted")
	}
}

func TestClassesCoverProtocol(t *testing.T) {
	for _, n := range protocol.ClassNames {
		if classByName(n) == nil {
			t.Errorf("no parts for class %s", n)
		}
	}
	if emblem(97, 0) != 86 {
		t.Errorf("emblem(97, 0) = %d, want 86 (HUmar Viridia)", emblem(97, 0))
	}
}

func TestBrokenFilesError(t *testing.T) {
	s, err := Open(fstest.MapFS{"PLABDY00.NJ": {Data: []byte("NJCM junk")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PNG("HUmar", 0, nil, Face, 64); err == nil {
		t.Error("render from broken files succeeded")
	}
	if _, err := s.PNG("Nobody", 0, nil, Face, 64); err == nil {
		t.Error("unknown class rendered")
	}
}

// TestRealDisc renders every class from a real disc (set BOGOMA_DISC).
func TestRealDisc(t *testing.T) {
	path := os.Getenv("BOGOMA_DISC")
	if path == "" {
		t.Skip("BOGOMA_DISC not set")
	}
	img, err := disc.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer img.Close()
	m := fstest.MapFS{}
	for _, f := range Files() {
		if b, err := img.ReadFile("PSO/" + f); err == nil {
			m[f] = &fstest.MapFile{Data: b}
		}
	}
	for name, f := range m {
		if strings.HasSuffix(name, ".NJ") {
			if _, err := ninja.Parse(f.Data); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	s, err := Open(m)
	if err != nil {
		t.Fatal(err)
	}
	for i, cn := range protocol.ClassNames {
		look := &protocol.Appearance{Hair: uint16(i % 4), Head: uint16(i % 3), HairRGB: [3]uint16{200, 50, 50}}
		for _, kind := range []string{Face, Body} {
			b, err := s.PNG(cn, i, look, kind, 128)
			if err != nil {
				t.Errorf("%s %s: %v", cn, kind, err)
				continue
			}
			p, err := png.Decode(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			// Enough of the frame is covered by the model.
			opaque, r := 0, p.Bounds()
			for y := r.Min.Y; y < r.Max.Y; y++ {
				for x := r.Min.X; x < r.Max.X; x++ {
					if _, _, _, a := p.At(x, y).RGBA(); a != 0 {
						opaque++
					}
				}
			}
			if frac := float64(opaque) / float64(r.Dx()*r.Dy()); frac < 0.15 {
				t.Errorf("%s %s: only %.0f%% covered", cn, kind, frac*100)
			}
		}
	}
}
