// Package avatar renders player characters from the models on the user's
// own PSO disc (PL?BDY/HED/HAI/CAP .NJ files and PL?TEX.AFS textures), for
// the dashboard's hover card and player detail. The files are read at run
// time from a local copy that cmd/extract writes to the git-ignored data/
// directory; nothing from the disc is part of the source tree.
package avatar

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"math"
	"sync"

	"bogoma/internal/ninja"
	"bogoma/internal/protocol"
	"bogoma/internal/pvr"
)

// Kinds of render.
const (
	Face = "face"
	Body = "body"
)

// Files lists the disc files a Set needs (relative to the disc's PSO
// directory), for cmd/extract to copy.
func Files() []string {
	var out []string
	for _, c := range classes {
		p := "PL" + string(c.Letter)
		out = append(out, p+"TEX.AFS", p+"BDY00.NJ")
		for i := 0; i < 10; i++ {
			out = append(out, fmt.Sprintf("%sHED%02d.NJ", p, i), fmt.Sprintf("%sHAI%02d.NJ", p, i), fmt.Sprintf("%sCAP%02d.NJ", p, i))
		}
	}
	return out
}

type classData struct {
	tex  []*image.NRGBA
	body *ninja.Model
	head []*ninja.Model // by index; nil where the file is missing
	hair []*ninja.Model
	cap  []*ninja.Model
}

// Set renders avatars from a directory of disc files.
type Set struct {
	fsys   fs.FS
	mu     sync.Mutex
	loaded map[string]*classData // nil value: failed to load
	cache  map[string][]byte
}

// Open returns a Set reading from fsys; classes load on first use. It fails
// if fsys holds no class's files at all.
func Open(fsys fs.FS) (*Set, error) {
	s := &Set{fsys: fsys, loaded: map[string]*classData{}, cache: map[string][]byte{}}
	for _, c := range classes {
		if _, err := fs.Stat(fsys, "PL"+string(c.Letter)+"BDY00.NJ"); err == nil {
			return s, nil
		}
	}
	return nil, errors.New("no character models found")
}

func (s *Set) class(c *class) *classData {
	if d, ok := s.loaded[c.Name]; ok {
		return d
	}
	d, err := s.load(c)
	if err != nil {
		d = nil
	}
	s.loaded[c.Name] = d
	return d
}

func (s *Set) load(c *class) (*classData, error) {
	p := "PL" + string(c.Letter)
	raw, err := fs.ReadFile(s.fsys, p+"TEX.AFS")
	if err != nil {
		return nil, err
	}
	ents, err := pvr.AFS(raw)
	if err != nil {
		return nil, err
	}
	d := &classData{tex: make([]*image.NRGBA, len(ents))}
	for i, e := range ents {
		if t, err := pvr.Decode(e); err == nil {
			d.tex[i] = t.Image
		}
	}
	model := func(name string) *ninja.Model {
		b, err := fs.ReadFile(s.fsys, name)
		if err != nil {
			return nil
		}
		m, err := ninja.Parse(b)
		if err != nil {
			return nil
		}
		return m
	}
	if d.body = model(p + "BDY00.NJ"); d.body == nil || len(d.body.Bones) <= headBone {
		return nil, fmt.Errorf("%s body model missing or unusable", c.Name)
	}
	for i := 0; i < 10; i++ {
		d.head = append(d.head, model(fmt.Sprintf("%sHED%02d.NJ", p, i)))
		d.hair = append(d.hair, model(fmt.Sprintf("%sHAI%02d.NJ", p, i)))
		d.cap = append(d.cap, model(fmt.Sprintf("%sCAP%02d.NJ", p, i)))
	}
	return d, nil
}

// pick resolves a part's texture slots for a costume and skin.
func pick(tex []*image.NRGBA, slots []tex, l variant) []*image.NRGBA {
	out := make([]*image.NRGBA, len(slots))
	for i, t := range slots {
		if k := t.index(l); k >= 0 && k < len(tex) {
			out[i] = tex[k]
		}
	}
	return out
}

// choose returns ms[i], or the first present model when that one is missing.
func choose(ms []*ninja.Model, i int) *ninja.Model {
	if i >= 0 && i < len(ms) && ms[i] != nil {
		return ms[i]
	}
	for _, m := range ms {
		if m != nil {
			return m
		}
	}
	return nil
}

// Character says who to draw.
type Character struct {
	Class   string               // protocol.ClassNames, e.g. "HUmar"
	Section int                  // section ID index (emblem); -1 for the default
	Look    *protocol.Appearance // nil for the default look
}

// PNG renders ch as a square face portrait (kind Face) or a 1:2 full-body
// image (Body), size pixels high (32-512).
func (s *Set) PNG(ch Character, kind string, size int) ([]byte, error) {
	c := classByName(ch.Class)
	if c == nil {
		return nil, fmt.Errorf("unknown class %q", ch.Class)
	}
	section, look := ch.Section, ch.Look
	if kind != Face {
		kind = Body
	}
	size = max(32, min(size, 512))
	var lk protocol.Appearance
	if look != nil {
		lk = *look
	}
	// Costume, skin and face only count where the class has them mapped.
	var l variant
	if c.Costumes > 0 {
		l.costume = int(lk.Costume) % c.Costumes
	}
	if c.Skins > 0 {
		l.skin = int(lk.Skin) % c.Skins
	}
	if c.Faces > 0 {
		l.face = int(lk.Face) % c.Faces
	}
	key := fmt.Sprintf("%s/%d/%s/%d/%d/%d/%v/%v", c.Name, section, kind, size, lk.Head, lk.Hair, lk.HairRGB, l)
	s.mu.Lock()
	defer s.mu.Unlock()
	if b, ok := s.cache[key]; ok {
		return b, nil
	}
	d := s.class(c)
	if d == nil {
		return nil, fmt.Errorf("%s models not available", c.Name)
	}
	at := d.body.Bones[headBone]
	bodyTex := append([]tex(nil), c.Body...)
	if section >= 0 && section < 10 && len(d.tex) > 11 {
		bodyTex[0] = tex{Base: emblem(len(d.tex), section)}
	}
	parts := []ninja.Part{{Model: d.body, Tex: pick(d.tex, bodyTex, l)}}
	headIx := 0
	if c.Android {
		headIx = int(lk.Head)
	}
	if m := choose(d.head, headIx); m != nil {
		parts = append(parts, ninja.Part{Model: m, Tex: pick(d.tex, c.Head, l), At: at})
	}
	tint := color.NRGBA{}
	if lk.HairRGB != [3]uint16{} {
		tint = color.NRGBA{clamp8(lk.HairRGB[0]), clamp8(lk.HairRGB[1]), clamp8(lk.HairRGB[2]), 255}
	}
	if c.Hair != nil {
		if m := choose(d.hair, int(lk.Hair)); m != nil {
			parts = append(parts, ninja.Part{Model: m, Tex: pick(d.tex, c.Hair, l), At: at, Tint: tint})
		}
	}
	if c.Cap != nil && int(lk.Hair) < len(d.cap) && d.cap[lk.Hair] != nil {
		parts = append(parts, ninja.Part{Model: d.cap[lk.Hair], Tex: pick(d.tex, c.Cap, l), At: at})
	}
	lo, hi := bounds(parts)
	var img *image.NRGBA
	if kind == Face {
		hp := at.Apply([3]float32{})
		top := hi[1]
		span := (top - hp[1]) * 1.25
		if span <= 0 {
			span = 4
		}
		img = ninja.Render(parts, ninja.View{Yaw: 20, Pitch: -5, CX: hp[0], CZ: hp[2], Y0: top - span, Y1: top + span*0.08}, size, size)
	} else {
		pad := (hi[1] - lo[1]) * 0.03
		img = ninja.Render(parts, ninja.View{Yaw: 25, CX: (lo[0] + hi[0]) / 2, CZ: (lo[2] + hi[2]) / 2, Y0: lo[1] - pad, Y1: hi[1] + pad}, size/2, size)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	if len(s.cache) > 512 {
		clear(s.cache)
	}
	s.cache[key] = buf.Bytes()
	return buf.Bytes(), nil
}

func clamp8(v uint16) uint8 {
	if v > 255 {
		return 255
	}
	return uint8(v)
}

func bounds(parts []ninja.Part) (lo, hi [3]float32) {
	lo = [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
	hi = [3]float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
	for _, p := range parts {
		at := p.At
		if at == (ninja.Mat{}) {
			at = ninja.Identity()
		}
		for _, g := range p.Model.Groups {
			for i := 0; i+2 < len(g.Pos); i += 3 {
				v := at.Apply([3]float32{g.Pos[i], g.Pos[i+1], g.Pos[i+2]})
				for k := 0; k < 3; k++ {
					lo[k], hi[k] = min(lo[k], v[k]), max(hi[k], v[k])
				}
			}
		}
	}
	return
}
