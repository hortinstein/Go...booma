// Package ninja reads Sega Ninja chunk models (NJCM, the .nj files on the PSO
// disc) into triangle meshes in their bind pose, for the dashboard's
// character renders. The format is the Dreamcast Ninja SDK's; community
// tools (e.g. gitlab.com/dashgl/psov2) were read for reference only.
//
// A file is "NJCM" + u32 size + data; pointers inside are relative to the
// data. The data is a tree of objects (bones):
//
//	u32 flags, u32 model, f32 pos[3], i32 angle[3] (0x10000 = full turn),
//	f32 scale[3], u32 child, u32 sibling                     (0x34 bytes)
//
// A model is {u32 vertex chunks, u32 polygon chunks, f32 centre[3], f32 r}.
// Vertex chunks fill a shared vertex cache in the bone's space; weighted
// vertices (skinning) accumulate several bones' contributions. Polygon
// chunks set texture and material state and draw triangle strips that index
// the cache. A "cache polygon list" bits chunk defers the rest of a list
// until a later bone draws it, after its own vertices are in the cache.
package ninja

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// Mat is a column-major 4x4 matrix.
type Mat [16]float32

func ident() Mat { return Mat{0: 1, 5: 1, 10: 1, 15: 1} }

func (a Mat) Mul(b Mat) Mat {
	var r Mat
	for c := 0; c < 4; c++ {
		for rr := 0; rr < 4; rr++ {
			var s float32
			for k := 0; k < 4; k++ {
				s += a[k*4+rr] * b[c*4+k]
			}
			r[c*4+rr] = s
		}
	}
	return r
}

func (a Mat) Apply(v [3]float32) [3]float32 {
	return [3]float32{
		a[0]*v[0] + a[4]*v[1] + a[8]*v[2] + a[12],
		a[1]*v[0] + a[5]*v[1] + a[9]*v[2] + a[13],
		a[2]*v[0] + a[6]*v[1] + a[10]*v[2] + a[14],
	}
}

func translate(x, y, z float32) Mat { m := ident(); m[12], m[13], m[14] = x, y, z; return m }
func scale(x, y, z float32) Mat     { m := ident(); m[0], m[5], m[10] = x, y, z; return m }
func rot(axis int, bams int32) Mat {
	a := float64(bams) * 2 * math.Pi / 65536
	c, s := float32(math.Cos(a)), float32(math.Sin(a))
	m := ident()
	switch axis {
	case 0:
		m[5], m[6], m[9], m[10] = c, s, -s, c
	case 1:
		m[0], m[2], m[8], m[10] = c, -s, s, c
	case 2:
		m[0], m[1], m[4], m[5] = c, s, -s, c
	}
	return m
}

// Group is a run of triangles sharing a texture and material.
type Group struct {
	Tex         int       // index into the model's texture list, -1 for none
	DoubleSided bool      `json:"double_sided,omitempty"`
	Blend       bool      `json:"blend,omitempty"` // alpha blending
	Pos         []float32 // x, y, z per vertex, 3 vertices per triangle
	UV          []float32 // u, v per vertex
}

// Model is a parsed file: triangles in bind pose and each bone's world
// matrix (in traversal order) for attaching other models.
type Model struct {
	Groups []*Group
	Bones  []Mat
}

type parser struct {
	d      []byte
	cache  map[int][3]float32
	saved  map[int]int // polygon list cache: index -> chunk offset
	groups map[[3]int]*Group
	model  *Model
	bone   Mat
	depth  int
	steps  int
}

// Parse reads an NJCM file (a leading NJTL texture list chunk is skipped).
func Parse(file []byte) (*Model, error) {
	d := file
	for len(d) >= 8 && !bytes.HasPrefix(d, []byte("NJCM")) {
		n := int(binary.LittleEndian.Uint32(d[4:]))
		if n < 0 || 8+n > len(d) {
			return nil, errors.New("no NJCM chunk")
		}
		d = d[8+n:]
	}
	if len(d) < 8 {
		return nil, errors.New("no NJCM chunk")
	}
	n := int(binary.LittleEndian.Uint32(d[4:]))
	if n < 0x34 || 8+n > len(d) {
		return nil, errors.New("bad NJCM size")
	}
	p := &parser{d: d[8 : 8+n], cache: map[int][3]float32{}, saved: map[int]int{}, groups: map[[3]int]*Group{}, model: &Model{}}
	if err := p.object(0, ident()); err != nil {
		return nil, err
	}
	return p.model, nil
}

func (p *parser) u16(o int) (int, error) {
	if o < 0 || o+2 > len(p.d) {
		return 0, fmt.Errorf("read at %#x outside model", o)
	}
	return int(binary.LittleEndian.Uint16(p.d[o:])), nil
}

func (p *parser) u32(o int) (int, error) {
	if o < 0 || o+4 > len(p.d) {
		return 0, fmt.Errorf("read at %#x outside model", o)
	}
	return int(binary.LittleEndian.Uint32(p.d[o:])), nil
}

func (p *parser) f32(o int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(p.d[o:])) }

func (p *parser) object(o int, parent Mat) error {
	for o >= 0 {
		p.depth++
		if p.depth > 256 || len(p.model.Bones) > 4096 {
			return errors.New("object tree too deep or too large")
		}
		if o+0x34 > len(p.d) {
			return fmt.Errorf("object at %#x outside model", o)
		}
		flags, _ := p.u32(o)
		model, _ := p.u32(o + 4)
		local := ident()
		if flags&0x01 == 0 {
			local = local.Mul(translate(p.f32(o+8), p.f32(o+12), p.f32(o+16)))
		}
		if flags&0x02 == 0 {
			ax, ay, az := int32(binary.LittleEndian.Uint32(p.d[o+20:])), int32(binary.LittleEndian.Uint32(p.d[o+24:])), int32(binary.LittleEndian.Uint32(p.d[o+28:]))
			if flags&0x20 != 0 { // ZXY order
				local = local.Mul(rot(1, ay)).Mul(rot(0, ax)).Mul(rot(2, az))
			} else {
				local = local.Mul(rot(2, az)).Mul(rot(1, ay)).Mul(rot(0, ax))
			}
		}
		if flags&0x04 == 0 {
			local = local.Mul(scale(p.f32(o+32), p.f32(o+36), p.f32(o+40)))
		}
		world := parent.Mul(local)
		p.bone = world
		p.model.Bones = append(p.model.Bones, world)
		if model != 0 {
			vl, err := p.u32(model)
			if err != nil {
				return err
			}
			pl, err := p.u32(model + 4)
			if err != nil {
				return err
			}
			if vl != 0 {
				if err := p.chunks(vl); err != nil {
					return fmt.Errorf("vertex chunks at %#x: %w", vl, err)
				}
			}
			if pl != 0 {
				if err := p.chunks(pl); err != nil {
					return fmt.Errorf("polygon chunks at %#x: %w", pl, err)
				}
			}
		}
		child, _ := p.u32(o + 44)
		sibling, _ := p.u32(o + 48)
		if child != 0 && flags&0x10 == 0 {
			if err := p.object(child, world); err != nil {
				return err
			}
		}
		p.depth--
		if sibling == 0 {
			return nil
		}
		o = sibling
	}
	return nil
}

// state is the material state while walking a polygon chunk list.
type state struct {
	tex         int
	doubleSided bool
	blend       bool
}

func (p *parser) chunks(o int) error {
	st := state{tex: -1}
	for {
		if p.steps++; p.steps > 1<<20 {
			return errors.New("too many chunks")
		}
		if o+2 > len(p.d) {
			return fmt.Errorf("chunk at %#x outside model", o)
		}
		typ, flag := int(p.d[o]), int(p.d[o+1])
		switch {
		case typ == 0xFF: // end
			return nil
		case typ == 0x00: // null
			o += 2
		case typ <= 0x07: // bits
			switch typ {
			case 0x01: // blend alpha: src/dst factors
				st.blend = blends(flag)
			case 0x04: // cache this polygon list for a later bone
				p.saved[flag] = o + 2
				return nil
			case 0x05: // draw a cached polygon list
				if c, ok := p.saved[flag]; ok {
					delete(p.saved, flag)
					if err := p.chunks(c); err != nil {
						return err
					}
				}
			}
			o += 2
		case typ <= 0x0F: // tiny: texture id
			v, err := p.u16(o + 2)
			if err != nil {
				return err
			}
			st.tex = v & 0x1FFF
			o += 4
		case typ <= 0x1F: // material: u16 size in 16-bit units, colours
			n, err := p.u16(o + 2)
			if err != nil {
				return err
			}
			st.blend = blends(flag)
			o += 4 + n*2
		case typ <= 0x37: // vertex
			n, err := p.vertices(o, typ, flag)
			if err != nil {
				return err
			}
			o += n
		case typ <= 0x3F: // volume: skip
			n, err := p.u16(o + 2)
			if err != nil {
				return err
			}
			o += 4 + n*2
		case typ <= 0x4B: // strip
			n, err := p.strips(o, typ, flag, st)
			if err != nil {
				return err
			}
			o += n
		default:
			return fmt.Errorf("unknown chunk type %#x at %#x", typ, o)
		}
	}
}

// vertices reads one vertex chunk into the cache; it returns its length.
func (p *parser) vertices(o, typ, flag int) (int, error) {
	words, err := p.u16(o + 2)
	if err != nil {
		return 0, err
	}
	size := 4 + words*4
	if o+size > len(p.d) || words < 1 {
		return 0, fmt.Errorf("vertex chunk at %#x outside model", o)
	}
	base, _ := p.u16(o + 4)
	count, _ := p.u16(o + 6)
	if count == 0 {
		return size, nil
	}
	stride := (words*4 - 4) / count
	nfAt := -1 // offset of the ninja-flags word (weights)
	switch typ {
	case 0x25:
		nfAt = 12
	case 0x2C:
		nfAt = 24
	}
	if stride < 12 || (nfAt >= 0 && stride < nfAt+4) {
		return 0, fmt.Errorf("vertex chunk %#x stride %d too small", typ, stride)
	}
	weighted := nfAt >= 0 && flag&0x80 != 0
	for i := 0; i < count; i++ {
		v := o + 8 + i*stride
		pos := p.bone.Apply([3]float32{p.f32(v), p.f32(v + 4), p.f32(v + 8)})
		idx := base + i
		if nfAt >= 0 {
			nf, _ := p.u32(v + nfAt)
			idx = base + nf&0xFFFF
			if weighted {
				w := float32(nf>>16&0xFF) / 255
				prev := p.cache[idx]
				if flag&3 == 0 { // first bone for this vertex
					prev = [3]float32{}
				}
				pos = [3]float32{prev[0] + pos[0]*w, prev[1] + pos[1]*w, prev[2] + pos[2]*w}
			}
		}
		if idx > 0xFFFF {
			return 0, fmt.Errorf("vertex index %d too large", idx)
		}
		p.cache[idx] = pos
	}
	return size, nil
}

// strips reads one strip chunk and appends triangles; returns its length.
func (p *parser) strips(o, typ, flag int, st state) (int, error) {
	half, err := p.u16(o + 2)
	if err != nil {
		return 0, err
	}
	size := 4 + half*2
	end := o + size
	if end > len(p.d) {
		return 0, fmt.Errorf("strip chunk at %#x outside model", o)
	}
	hdr, _ := p.u16(o + 4)
	nStrips, user := hdr&0x3FFF, hdr>>14
	// Per-vertex payload after the u16 index, in u16s.
	extra := map[int]int{0x40: 0, 0x41: 2, 0x42: 2, 0x43: 3, 0x44: 5, 0x45: 5, 0x46: 2, 0x47: 4, 0x48: 4, 0x49: 0, 0x4A: 2, 0x4B: 2}[typ]
	uvScale := float32(0)
	switch typ {
	case 0x41, 0x44, 0x47, 0x4A:
		uvScale = 256
	case 0x42, 0x45, 0x48, 0x4B:
		uvScale = 1024
	}
	g := p.group(st, flag&0x10 != 0)
	c := o + 6
	type sv struct {
		pos  [3]float32
		u, v float32
	}
	for s := 0; s < nStrips; s++ {
		ln, err := p.u16(c)
		if err != nil || c >= end {
			return 0, fmt.Errorf("strip %d at %#x outside chunk", s, c)
		}
		c += 2
		n := int(int16(ln))
		flip := n < 0
		if flip {
			n = -n
		}
		strip := make([]sv, 0, n)
		for k := 0; k < n; k++ {
			if c+2+extra*2 > end {
				return 0, fmt.Errorf("strip vertex at %#x outside chunk", c)
			}
			idx, _ := p.u16(c)
			v := sv{pos: p.cache[idx]}
			if uvScale != 0 {
				u, _ := p.u16(c + 2)
				vv, _ := p.u16(c + 4)
				v.u, v.v = float32(int16(u))/uvScale, 1-float32(int16(vv))/uvScale
			}
			c += 2 + extra*2
			if user > 0 && k >= 2 {
				c += user * 2
			}
			strip = append(strip, v)
		}
		for k := 0; k+2 < len(strip); k++ {
			a, b, cc := strip[k], strip[k+1], strip[k+2]
			if (k%2 == 1) != flip {
				b, cc = cc, b
			}
			for _, x := range []sv{a, b, cc} {
				g.Pos = append(g.Pos, x.pos[0], x.pos[1], x.pos[2])
				g.UV = append(g.UV, x.u, x.v)
			}
		}
	}
	return size, nil
}

func (p *parser) group(st state, double bool) *Group {
	k := [3]int{st.tex, b2i(double), b2i(st.blend)}
	g := p.groups[k]
	if g == nil {
		g = &Group{Tex: st.tex, DoubleSided: double, Blend: st.blend}
		p.groups[k] = g
		p.model.Groups = append(p.model.Groups, g)
	}
	return g
}

// blends: source factor in bits 3-5, destination in 0-2 (4 = source alpha,
// 5 = inverse source alpha, 1 = one). SA/ISA is ordinary transparency, SA/ONE
// additive glow; anything else is drawn opaque (alpha-tested).
func blends(flag int) bool {
	src, dst := flag>>3&7, flag&7
	return src == 4 && (dst == 5 || dst == 1)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Identity is the identity matrix.
func Identity() Mat { return ident() }
