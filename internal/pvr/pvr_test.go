package pvr

import (
	"encoding/binary"
	"image/color"
	"testing"
)

func header(pix, data byte, w, h int, body []byte, gbix bool) []byte {
	var out []byte
	if gbix {
		out = append(out, "GBIX"...)
		out = binary.LittleEndian.AppendUint32(out, 8)
		out = binary.LittleEndian.AppendUint32(out, 1234)
		out = binary.LittleEndian.AppendUint32(out, 0)
	}
	out = append(out, "PVRT"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(8+len(body)))
	out = append(out, pix, data, 0, 0)
	out = binary.LittleEndian.AppendUint16(out, uint16(w))
	out = binary.LittleEndian.AppendUint16(out, uint16(h))
	return append(out, body...)
}

func u16s(v ...uint16) []byte {
	var b []byte
	for _, x := range v {
		b = binary.LittleEndian.AppendUint16(b, x)
	}
	return b
}

func TestRectangleARGB4444(t *testing.T) {
	tex, err := Decode(header(ARGB4444, Rectangle, 2, 1, u16s(0xF00F, 0x80F0), true))
	if err != nil {
		t.Fatal(err)
	}
	if tex.GlobalIndex != 1234 || !tex.Translucent {
		t.Errorf("gbix %d translucent %v", tex.GlobalIndex, tex.Translucent)
	}
	if c := tex.Image.NRGBAAt(0, 0); c != (color.NRGBA{0, 0, 255, 255}) {
		t.Errorf("pixel 0 = %v", c)
	}
	if c := tex.Image.NRGBAAt(1, 0); c != (color.NRGBA{0, 255, 0, 0x88}) {
		t.Errorf("pixel 1 = %v", c)
	}
}

// Twiddled order for a 4x4: index i holds (x, y) with y in the even bits.
func TestTwiddledRGB565(t *testing.T) {
	px := make([]uint16, 16)
	for i := range px {
		px[i] = uint16(i) // blue channel carries the twiddled index
	}
	tex, err := Decode(header(RGB565, Twiddled, 4, 4, u16s(px...), false))
	if err != nil {
		t.Fatal(err)
	}
	// i=1 -> (0,1); i=2 -> (1,0); i=6 -> (3,0)... check a few.
	for i, xy := range map[int][2]int{1: {0, 1}, 2: {1, 0}, 3: {1, 1}, 4: {0, 2}, 15: {3, 3}} {
		want := uint8(i<<3 | i>>2)
		if c := tex.Image.NRGBAAt(xy[0], xy[1]); c.B != want {
			t.Errorf("index %d at %v: blue %d, want %d", i, xy, c.B, want)
		}
	}
}

func TestTwiddledMipmapSkipsSmallLevels(t *testing.T) {
	// 2x2 with mipmaps: 2 bytes padding + the 1x1 level (2 bytes) first.
	body := u16s(0, 0xFFFF, 0x001F, 0x001F, 0x001F, 0x001F)
	tex, err := Decode(header(RGB565, TwiddledMM, 2, 2, body, false))
	if err != nil {
		t.Fatal(err)
	}
	if c := tex.Image.NRGBAAt(1, 1); c != (color.NRGBA{0, 0, 255, 255}) {
		t.Errorf("pixel = %v", c)
	}
}

func TestVQ(t *testing.T) {
	// 256 codebook entries; entry 1 is red, green, blue, white (twiddled
	// 2x2: (0,0), (0,1), (1,0), (1,1)). A 4x4 texture is 2x2 indices.
	var body []byte
	for i := 0; i < 256; i++ {
		if i == 1 {
			body = append(body, u16s(0xF800, 0x07E0, 0x001F, 0xFFFF)...)
		} else {
			body = append(body, u16s(0, 0, 0, 0)...)
		}
	}
	body = append(body, 0, 0, 0, 1) // block (1,1) uses entry 1
	tex, err := Decode(header(RGB565, VQ, 4, 4, body, false))
	if err != nil {
		t.Fatal(err)
	}
	want := map[[2]int]color.NRGBA{{2, 2}: {255, 0, 0, 255}, {2, 3}: {0, 255, 0, 255}, {3, 2}: {0, 0, 255, 255}, {3, 3}: {255, 255, 255, 255}, {0, 0}: {0, 0, 0, 255}}
	for xy, c := range want {
		if got := tex.Image.NRGBAAt(xy[0], xy[1]); got != c {
			t.Errorf("%v = %v, want %v", xy, got, c)
		}
	}
}

func TestDecodeErrors(t *testing.T) {
	for name, d := range map[string][]byte{
		"empty":       nil,
		"no pvrt":     []byte("hello world, not a texture"),
		"truncated":   header(RGB565, Twiddled, 8, 8, u16s(1, 2, 3), false),
		"bad format":  header(RGB565, 0x7F, 2, 2, u16s(1, 2, 3, 4), false),
		"bad pixel":   header(9, Rectangle, 1, 1, u16s(1), false),
		"zero size":   header(RGB565, Rectangle, 0, 1, nil, false),
		"short vq":    header(RGB565, VQ, 8, 8, u16s(1, 2), false),
		"gbix length": append([]byte("GBIX\xff\xff\xff\x7f"), make([]byte, 16)...),
	} {
		if _, err := Decode(d); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestAFS(t *testing.T) {
	d := []byte("AFS\x00")
	d = binary.LittleEndian.AppendUint32(d, 2)
	d = binary.LittleEndian.AppendUint32(d, 24)
	d = binary.LittleEndian.AppendUint32(d, 3)
	d = binary.LittleEndian.AppendUint32(d, 27)
	d = binary.LittleEndian.AppendUint32(d, 2)
	d = append(d, "abcde"...)
	ents, err := AFS(d)
	if err != nil || len(ents) != 2 || string(ents[0]) != "abc" || string(ents[1]) != "de" {
		t.Fatalf("%q %v", ents, err)
	}
	d[20] = 0xFF // second entry now outside
	if _, err := AFS(d); err == nil {
		t.Error("entry outside archive accepted")
	}
	if _, err := AFS([]byte("AFS\x00\xff\xff\x00\x00")); err == nil {
		t.Error("huge count accepted")
	}
}

// TestTwiddleSize: twiddled data with a width that is not a power of two used
// to index past the image (found by FuzzDecode).
func TestTwiddleSize(t *testing.T) {
	pal := make([]color.NRGBA, 256)
	for _, c := range []struct {
		data byte
		w    int
	}{{Twiddled, 3}, {TwiddledMM, 6}, {VQ, 6}, {SmallVQ, 12}, {Palette8, 3}, {Palette4, 5}} {
		d := header(RGB565, c.data, c.w, c.w, make([]byte, 4096), false)
		if _, err := DecodePalette(d, pal); err == nil {
			t.Errorf("format %#x width %d accepted", c.data, c.w)
		}
	}
	// A 1x1 4-bit palettized texture needs one byte, not zero.
	if _, err := DecodePalette(header(RGB565, Palette4, 1, 1, nil, false), pal); err == nil {
		t.Error("empty 1x1 4-bit texture accepted")
	}
	if _, err := DecodePalette(header(RGB565, Palette4, 1, 1, []byte{1}, false), pal); err != nil {
		t.Errorf("1x1 4-bit texture: %v", err)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(header(RGB565, Twiddled, 3, 3, make([]byte, 18), false))
	f.Add(header(RGB565, Twiddled, 4, 4, make([]byte, 32), false))
	f.Add(header(ARGB1555, SmallVQMM, 16, 16, make([]byte, 200), true))
	f.Add(header(ARGB4444, Rectangle, 3, 2, make([]byte, 12), false))
	f.Fuzz(func(t *testing.T, d []byte) {
		Decode(d)
		AFS(d)
	})
}
