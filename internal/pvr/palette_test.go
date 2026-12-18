package pvr

import (
	"encoding/binary"
	"errors"
	"image/color"
	"testing"
)

func pvpl(format byte, entries ...uint16) []byte {
	b := append([]byte("PVPL"), 0, 0, 0, 0, format, 0, 0, 0, 0, 0)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(entries)))
	return append(b, u16s(entries...)...)
}

func TestPalette(t *testing.T) {
	pal, err := Palette(pvpl(RGB565, 0xF800, 0x07E0))
	if err != nil {
		t.Fatal(err)
	}
	if len(pal) != 2 || pal[0] != (color.NRGBA{255, 0, 0, 255}) || pal[1] != (color.NRGBA{0, 255, 0, 255}) {
		t.Errorf("palette %v", pal)
	}
	if _, err := Palette([]byte("PVPLshort")); err == nil {
		t.Error("short palette accepted")
	}
	if _, err := Palette(pvpl(RGB565, 1, 2)[:17]); err == nil {
		t.Error("truncated palette accepted")
	}
}

// 4bpp and 8bpp indices are twiddled like 16-bit pixels; 4bpp packs the
// first pixel in the low nibble.
func TestDecodePalette(t *testing.T) {
	pal := []color.NRGBA{{0, 0, 0, 255}, {255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}}
	// Twiddled order (0,0) (0,1) (1,0) (1,1) gets indices 0 1 2 3.
	for _, c := range []struct {
		name string
		fmt  byte
		body []byte
	}{
		{"4bpp", Palette4, []byte{0x10, 0x32}},
		{"8bpp", Palette8, []byte{0, 1, 2, 3}},
	} {
		d := header(RGB565, c.fmt, 2, 2, c.body, false)
		if _, err := Decode(d); !errors.Is(err, ErrNeedsPalette) {
			t.Errorf("%s without palette: %v", c.name, err)
		}
		tex, err := DecodePalette(d, pal)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		im := tex.Image
		if im.NRGBAAt(0, 0) != pal[0] || im.NRGBAAt(0, 1) != pal[1] || im.NRGBAAt(1, 0) != pal[2] || im.NRGBAAt(1, 1) != pal[3] {
			t.Errorf("%s pixels %v %v %v %v", c.name, im.NRGBAAt(0, 0), im.NRGBAAt(0, 1), im.NRGBAAt(1, 0), im.NRGBAAt(1, 1))
		}
	}
}
