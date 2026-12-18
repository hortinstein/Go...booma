// Package pvr decodes Dreamcast textures (PVR, as stored in PVM and AFS
// archives on the PSO disc) into ordinary images, for the dashboard's
// character renders. Formats are from the PowerVR2 hardware documentation
// as implemented in community tools (e.g. gitlab.com/dashgl/psov2, read for
// reference only).
//
// A texture is an optional "GBIX" global-index chunk followed by "PVRT":
// u32 size, u8 pixel format, u8 data format, u16 pad, u16 width, u16 height,
// then the pixels. Supported data formats: twiddled (with mipmaps), VQ and
// small VQ (with mipmaps) and rectangle; pixel formats ARGB1555, RGB565 and
// ARGB4444.
package pvr

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
)

// Pixel formats.
const (
	ARGB1555 = 0
	RGB565   = 1
	ARGB4444 = 2
)

// Data formats.
const (
	Twiddled      = 0x01
	TwiddledMM    = 0x02
	VQ            = 0x03
	VQMM          = 0x04
	Rectangle     = 0x09
	SmallVQ       = 0x10
	SmallVQMM     = 0x11
	TwiddledMMAlt = 0x12
	Palette4      = 0x05 // 4-bit indices into a palette (.PVP), twiddled
	Palette4MM    = 0x06
	Palette8      = 0x07 // 8-bit indices
	Palette8MM    = 0x08
)

// ErrNeedsPalette is returned by Decode for palettized textures: decode them
// with DecodePalette and the palette from their .PVP file.
var ErrNeedsPalette = errors.New("palettized texture: needs a palette")

// Texture is a decoded texture.
type Texture struct {
	Image       *image.NRGBA
	GlobalIndex uint32
	Translucent bool // some pixel has alpha below 255
}

// Decode reads one texture (GBIX optional, then PVRT).
func Decode(d []byte) (*Texture, error) { return DecodePalette(d, nil) }

// DecodePalette reads a texture that may index a palette (see Palette).
func DecodePalette(d []byte, pal []color.NRGBA) (*Texture, error) {
	t := &Texture{}
	if bytes.HasPrefix(d, []byte("GBIX")) {
		if len(d) < 16 {
			return nil, errors.New("short GBIX")
		}
		n := int(binary.LittleEndian.Uint32(d[4:]))
		if n < 4 || 8+n > len(d) {
			return nil, errors.New("bad GBIX size")
		}
		t.GlobalIndex = binary.LittleEndian.Uint32(d[8:])
		d = d[8+n:]
	}
	if !bytes.HasPrefix(d, []byte("PVRT")) || len(d) < 16 {
		return nil, errors.New("no PVRT header")
	}
	pixFmt, dataFmt := d[8], d[9]
	w, h := int(binary.LittleEndian.Uint16(d[12:])), int(binary.LittleEndian.Uint16(d[14:]))
	if w < 1 || h < 1 || w > 1024 || h > 1024 {
		return nil, fmt.Errorf("bad size %dx%d", w, h)
	}
	r := &reader{d: d[16:]}
	var px []uint16
	var err error
	switch dataFmt {
	case Twiddled, TwiddledMM, TwiddledMMAlt:
		if w != h {
			return nil, fmt.Errorf("non-square twiddled texture %dx%d", w, h)
		}
		if dataFmt != Twiddled {
			r.skip(mipSkip(w, 2, 2)) // smaller mip levels come first
		}
		px, err = r.twiddled16(w)
	case VQ, VQMM, SmallVQ, SmallVQMM:
		if w != h {
			return nil, fmt.Errorf("non-square VQ texture %dx%d", w, h)
		}
		px, err = r.vq(w, dataFmt == VQMM || dataFmt == SmallVQMM, dataFmt == SmallVQ || dataFmt == SmallVQMM)
	case Rectangle:
		px = make([]uint16, w*h)
		for i := range px {
			px[i] = r.u16()
		}
	case Palette4, Palette8, Palette4MM, Palette8MM:
		if pal == nil {
			return nil, ErrNeedsPalette
		}
		if w != h {
			return nil, fmt.Errorf("non-square palettized texture %dx%d", w, h)
		}
		bits := 8
		if dataFmt == Palette4 || dataFmt == Palette4MM {
			bits = 4
		}
		if dataFmt == Palette4MM || dataFmt == Palette8MM {
			r.skip(mipSkipBits(w, bits))
		}
		idx, err := r.twiddledIndex(w, bits)
		if err != nil {
			return nil, err
		}
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for i, v := range idx {
			c := color.NRGBA{}
			if int(v) < len(pal) {
				c = pal[v]
			}
			if c.A < 255 {
				t.Translucent = true
			}
			img.SetNRGBA(i%w, i/w, c)
		}
		t.Image = img
		return t, r.err
	default:
		return nil, fmt.Errorf("unsupported data format %#x", dataFmt)
	}
	if err != nil {
		return nil, err
	}
	if r.err != nil {
		return nil, r.err
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i, v := range px {
		c, ok := toColor(pixFmt, v)
		if !ok {
			return nil, fmt.Errorf("unsupported pixel format %d", pixFmt)
		}
		if c.A < 255 {
			t.Translucent = true
		}
		img.SetNRGBA(i%w, i/w, c)
	}
	t.Image = img
	return t, nil
}

func toColor(f byte, v uint16) (color.NRGBA, bool) {
	ex5 := func(x uint16) uint8 { return uint8(x<<3 | x>>2) }
	ex6 := func(x uint16) uint8 { return uint8(x<<2 | x>>4) }
	ex4 := func(x uint16) uint8 { return uint8(x<<4 | x) }
	switch f {
	case ARGB1555:
		a := uint8(0)
		if v&0x8000 != 0 {
			a = 255
		}
		return color.NRGBA{ex5(v >> 10 & 31), ex5(v >> 5 & 31), ex5(v & 31), a}, true
	case RGB565:
		return color.NRGBA{ex5(v >> 11 & 31), ex6(v >> 5 & 63), ex5(v & 31), 255}, true
	case ARGB4444:
		return color.NRGBA{ex4(v >> 8 & 15), ex4(v >> 4 & 15), ex4(v & 15), ex4(v >> 12 & 15)}, true
	}
	return color.NRGBA{}, false
}

// mipSkip is the size of the mip levels below a w-wide top level, plus the
// format's leading padding (unit bytes per texel or index).
func mipSkip(w, unit, lead int) int {
	n := lead
	for s := 1; s < w; s <<= 1 {
		n += s * s * unit
	}
	return n
}

type reader struct {
	d   []byte
	off int
	err error
}

func (r *reader) skip(n int) {
	r.off += n
	if r.off > len(r.d) {
		r.err = errors.New("texture data truncated")
	}
}

func (r *reader) u16() uint16 {
	if r.off+2 > len(r.d) {
		r.err = errors.New("texture data truncated")
		return 0
	}
	v := binary.LittleEndian.Uint16(r.d[r.off:])
	r.off += 2
	return v
}

func (r *reader) u8() byte {
	if r.off >= len(r.d) {
		r.err = errors.New("texture data truncated")
		return 0
	}
	v := r.d[r.off]
	r.off++
	return v
}

// untwiddle maps a twiddled (Morton order, y in the low bit) index to (x, y).
func untwiddle(i int) (x, y int) {
	for b := 0; i>>(2*b) != 0; b++ {
		y |= (i >> (2 * b) & 1) << b
		x |= (i >> (2*b + 1) & 1) << b
	}
	return
}

// errTwiddleSize: twiddled (Morton order) data only fills a power-of-two
// square; any other width would index past the image.
var errTwiddleSize = errors.New("twiddled texture size is not a power of two")

func pow2(w int) bool { return w > 0 && w&(w-1) == 0 }

func (r *reader) twiddled16(w int) ([]uint16, error) {
	if !pow2(w) {
		return nil, errTwiddleSize
	}
	if r.off+w*w*2 > len(r.d) {
		return nil, errors.New("texture data truncated")
	}
	px := make([]uint16, w*w)
	for i := 0; i < w*w; i++ {
		x, y := untwiddle(i)
		px[y*w+x] = r.u16()
	}
	return px, nil
}

// vq: a codebook of 2x2 blocks (4 x u16 each), then twiddled byte indices
// for a (w/2)x(w/2) grid. Small VQ has a smaller codebook; mipmaps put the
// smaller levels' indices first.
func (r *reader) vq(w int, mm, small bool) ([]uint16, error) {
	if w < 2 {
		return nil, errors.New("VQ texture too small")
	}
	if !pow2(w) {
		return nil, errTwiddleSize
	}
	books := 256
	if small {
		switch {
		case mm && w <= 16:
			books = 16
		case mm && w == 32:
			books = 64
		case !mm && w <= 16:
			books = 16
		case !mm && w == 32:
			books = 32
		case !mm && w == 64:
			books = 128
		}
	}
	code := make([][4]uint16, books)
	for i := range code {
		for k := 0; k < 4; k++ {
			code[i][k] = r.u16()
		}
	}
	if mm {
		r.skip(mipSkip(w/2, 1, 1))
	}
	half := w / 2
	if r.err != nil || r.off+half*half > len(r.d) {
		return nil, errors.New("texture data truncated")
	}
	px := make([]uint16, w*w)
	for i := 0; i < half*half; i++ {
		bx, by := untwiddle(i)
		c := int(r.u8())
		if c >= books {
			return nil, fmt.Errorf("VQ index %d outside codebook of %d", c, books)
		}
		// Codebook entries are twiddled too: (0,0), (0,1), (1,0), (1,1).
		for k := 0; k < 4; k++ {
			px[(by*2+k&1)*w+bx*2+k>>1] = code[c][k]
		}
	}
	return px, nil
}

// AFS is an archive: "AFS\0", u32 count, then count x {u32 offset, u32 size}.
func AFS(d []byte) ([][]byte, error) {
	if len(d) < 8 || !bytes.HasPrefix(d, []byte("AFS\x00")) {
		return nil, errors.New("not an AFS archive")
	}
	n := int(binary.LittleEndian.Uint32(d[4:]))
	if n < 0 || n > 65536 || 8+n*8 > len(d) {
		return nil, fmt.Errorf("bad AFS entry count %d", n)
	}
	out := make([][]byte, n)
	for i := range out {
		off := binary.LittleEndian.Uint32(d[8+i*8:])
		size := binary.LittleEndian.Uint32(d[12+i*8:])
		if uint64(off)+uint64(size) > uint64(len(d)) {
			return nil, fmt.Errorf("AFS entry %d outside archive", i)
		}
		out[i] = d[off : off+size]
	}
	return out, nil
}

// Named is one texture of a PVM set.
type Named struct {
	Name string
	Raw  []byte // the GBIX/PVRT bytes, for DecodePalette when Texture is nil
	*Texture
}

// PVM reads a texture set: a "PVMH" header listing the entries (with names
// when flag 0x8 is set) followed by each texture as GBIX/PVRT chunks. An
// entry that fails to decode is returned with a nil Texture.
func PVM(d []byte) ([]Named, error) {
	if len(d) < 12 || !bytes.HasPrefix(d, []byte("PVMH")) {
		return nil, errors.New("not a PVM texture set")
	}
	hsize := int(binary.LittleEndian.Uint32(d[4:]))
	flags := binary.LittleEndian.Uint16(d[8:])
	n := int(binary.LittleEndian.Uint16(d[10:]))
	if 8+hsize > len(d) {
		return nil, errors.New("bad PVMH size")
	}
	esize := 2
	if flags&0x8 != 0 {
		esize += 28
	}
	if flags&0x4 != 0 {
		esize += 2
	}
	if flags&0x2 != 0 {
		esize += 2
	}
	if flags&0x1 != 0 {
		esize += 4
	}
	if 12+n*esize > 8+hsize {
		return nil, fmt.Errorf("PVMH lists %d entries in %d bytes", n, hsize)
	}
	out := make([]Named, n)
	for i := range out {
		if flags&0x8 != 0 {
			e := d[12+i*esize+2 : 12+i*esize+30]
			if z := bytes.IndexByte(e, 0); z >= 0 {
				e = e[:z]
			}
			out[i].Name = string(e)
		}
	}
	o, i := 8+hsize, 0
	for i < n && o+8 <= len(d) {
		tag := string(d[o : o+4])
		size := int(binary.LittleEndian.Uint32(d[o+4:]))
		if size < 0 || o+8+size > len(d) {
			break
		}
		switch tag {
		case "GBIX":
			// belongs to the PVRT that follows
			next := o + 8 + size
			if next+8 <= len(d) && string(d[next:next+4]) == "PVRT" {
				psize := int(binary.LittleEndian.Uint32(d[next+4:]))
				end := min(next+8+psize, len(d))
				out[i].Raw = d[o:end]
				out[i].Texture, _ = Decode(out[i].Raw)
				o, i = end, i+1
				continue
			}
			o = next
		case "PVRT":
			out[i].Raw = d[o : o+8+size]
			out[i].Texture, _ = Decode(out[i].Raw)
			o, i = o+8+size, i+1
		default:
			o += 8 + size
		}
		// chunks are padded to 4 bytes in some sets
		for o < len(d) && o%4 != 0 {
			o++
		}
	}
	return out, nil
}

// twiddledIndex reads w*w palette indices of bits (4 or 8) each in twiddled
// order; with 4 bits the low nibble comes first.
func (r *reader) twiddledIndex(w, bits int) ([]byte, error) {
	if !pow2(w) {
		return nil, errTwiddleSize
	}
	n := (w*w*bits + 7) / 8 // a 1x1 4-bit texture still takes a byte
	if r.off+n > len(r.d) {
		return nil, errors.New("texture data truncated")
	}
	out := make([]byte, w*w)
	for i := 0; i < w*w; i++ {
		var v byte
		if bits == 8 {
			v = r.d[r.off+i]
		} else {
			v = r.d[r.off+i/2] >> (4 * (i & 1)) & 15
		}
		x, y := untwiddle(i)
		out[y*w+x] = v
	}
	r.off += n
	return out, nil
}

// mipSkipBits is the size of the smaller mip levels of a palettized texture
// (1x1 up to w/2), which come before the top level.
func mipSkipBits(w, bits int) int {
	n := 0
	for s := 1; s < w; s <<= 1 {
		n += max(s*s*bits/8, 1)
	}
	return n
}

// Palette reads a .PVP file: "PVPL", u32 size, u16 pixel format, then at
// 0x0E a u16 entry count and the 16-bit entries from 0x10.
func Palette(d []byte) ([]color.NRGBA, error) {
	if len(d) < 16 || !bytes.HasPrefix(d, []byte("PVPL")) {
		return nil, errors.New("not a PVP palette")
	}
	f := d[8]
	n := int(binary.LittleEndian.Uint16(d[14:]))
	if 16+2*n > len(d) {
		return nil, errors.New("palette truncated")
	}
	out := make([]color.NRGBA, n)
	for i := range out {
		c, ok := toColor(f, binary.LittleEndian.Uint16(d[16+2*i:]))
		if !ok {
			return nil, fmt.Errorf("unsupported palette format %d", f)
		}
		out[i] = c
	}
	return out, nil
}
