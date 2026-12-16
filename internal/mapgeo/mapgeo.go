// Package mapgeo turns PSO's area geometry into top-down floor plans for the
// dashboard's match view. It reads two files per area layout from the
// operator's own disc (see internal/disc and cmd/extract):
//
//   - *C.REL, the collision mesh: triangles in world coordinates, flagged as
//     walkable floor, wall and so on. This is what gets drawn.
//   - *N.REL, the render data: among other things the table of map sections
//     ("rooms") with their world position and rotation, which quest and
//     set-data entities are relative to.
//
// Both are REL files: data followed by a list of pointer locations and a
// 0x20-byte footer whose root offset leads to the top-level structure.
// Layouts and naming follow the disc's SetDataTableOn.rel and newserv
// (src/Map.cc): MAP_<AREA>[_<layout>].
package mapgeo

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Area describes one Episode 1 area (= floor number in free play).
type Area struct {
	ID       int
	Name     string
	base     string // scene file name without layout suffix
	layouts  bool   // scene files carry a _LL layout suffix
	Layouts  int    // layouts used online (the 64 command's first value)
	Entities int    // entity sets used online (the second value)
}

// Scene returns the scene file base name for a layout, e.g. MAP_CAVE01_02.
func (a Area) Scene(layout int) string {
	if a.layouts {
		return fmt.Sprintf("%s_%02d", a.base, layout)
	}
	return a.base
}

// Areas are Episode 1's areas. Layout/entity counts are the online free-play
// counts (newserv counts_on, capped by the disc's SetDataTableOn.rel).
var Areas = []Area{
	{0x00, "Pioneer 2", "MAP_CITY00_00", false, 1, 1},
	{0x01, "Forest 1", "MAP_FOREST01", false, 1, 5},
	{0x02, "Forest 2", "MAP_FOREST02", false, 1, 5},
	{0x03, "Cave 1", "MAP_CAVE01", true, 3, 2},
	{0x04, "Cave 2", "MAP_CAVE02", true, 3, 2},
	{0x05, "Cave 3", "MAP_CAVE03", true, 3, 2},
	{0x06, "Mine 1", "MAP_MACHINE01", true, 3, 2},
	{0x07, "Mine 2", "MAP_MACHINE02", true, 3, 2},
	{0x08, "Ruins 1", "MAP_ANCIENT01", true, 3, 2},
	{0x09, "Ruins 2", "MAP_ANCIENT02", true, 3, 2},
	{0x0A, "Ruins 3", "MAP_ANCIENT03", true, 3, 2},
	{0x0B, "Dragon", "MAP_BOSS01", false, 1, 1},
	{0x0C, "De Rol Le", "MAP_BOSS02", false, 1, 1},
	{0x0D, "Vol Opt", "MAP_BOSS03", false, 1, 1},
	{0x0E, "Dark Falz", "MAP_DARKFALZ00", false, 1, 1},
}

// Key names one area layout in data/maps (file AA-LL.svg, maps.json key).
func Key(area, layout int) string { return fmt.Sprintf("%02X-%02X", area, layout) }

// rel is a parsed REL container.
type rel struct {
	d    []byte
	root uint32
}

func parseREL(d []byte) (rel, error) {
	if len(d) < 0x20 {
		return rel{}, errors.New("REL too short")
	}
	root := binary.LittleEndian.Uint32(d[len(d)-0x10:])
	if uint64(root)+4 > uint64(len(d)-0x20) {
		return rel{}, fmt.Errorf("REL root %#x outside data", root)
	}
	return rel{d: d, root: root}, nil
}

func (r rel) u32(off uint32) (uint32, error) {
	if uint64(off)+4 > uint64(len(r.d)) {
		return 0, fmt.Errorf("read at %#x outside file", off)
	}
	return binary.LittleEndian.Uint32(r.d[off:]), nil
}

func (r rel) f32(off uint32) float32 {
	return math.Float32frombits(binary.LittleEndian.Uint32(r.d[off:]))
}

// Face is one collision triangle.
type Face struct {
	V      [3][3]float32 // vertices (x, y, z)
	Normal [3]float32
	Flags  uint32
}

// Collision face flags, as observed on the DC v2 disc: floors carry 0x101,
// 0x1 or 0x140, walls and block tops 0x120, invisible barriers 0x40000000.
const (
	FlagFloor     = 0x00000001
	FlagWall      = 0x00000020
	FlagFloorAlt  = 0x00000040
	FlagInvisible = 0x40000000
)

const faceSize = 0x44 // 9 vertex floats, normal, sphere centre, radius, flags

// ParseCollision reads every triangle of a *C.REL file. The root points at
// a table of 0x18-byte entries {mesh pointer, bounding sphere, flags}
// ending at the root; each mesh is {face count, face array pointer}.
func ParseCollision(d []byte) ([]Face, error) {
	r, err := parseREL(d)
	if err != nil {
		return nil, err
	}
	table, err := r.u32(r.root)
	if err != nil {
		return nil, err
	}
	if table >= r.root {
		return nil, fmt.Errorf("collision table %#x not before root %#x", table, r.root)
	}
	var faces []Face
	for off := table; off+0x18 <= r.root; off += 0x18 {
		mesh, _ := r.u32(off)
		if mesh == 0 {
			break
		}
		count, err := r.u32(mesh)
		if err != nil {
			return nil, err
		}
		arr, err := r.u32(mesh + 4)
		if err != nil {
			return nil, err
		}
		if uint64(arr)+uint64(count)*faceSize > uint64(len(d)) || count > 1<<20 {
			return nil, fmt.Errorf("face array %#x x %d outside file", arr, count)
		}
		for k := uint32(0); k < count; k++ {
			o := arr + k*faceSize
			var f Face
			for v := 0; v < 3; v++ {
				for c := 0; c < 3; c++ {
					f.V[v][c] = r.f32(o + uint32(v*12+c*4))
				}
			}
			for c := 0; c < 3; c++ {
				f.Normal[c] = r.f32(o + 0x24 + uint32(c*4))
			}
			f.Flags = binary.LittleEndian.Uint32(d[o+0x40:])
			faces = append(faces, f)
		}
		if len(faces) > 1<<21 {
			return nil, errors.New("too many faces")
		}
	}
	return faces, nil
}

// Section is one map section ("room") from *N.REL. Set-data positions are
// relative to it: rotate by Angle (Y matters on these maps), then add Pos.
type Section struct {
	ID    uint32     `json:"id"`
	Pos   [3]float32 `json:"pos"`
	Angle [3]uint32  `json:"angle"` // 0x10000 = full turn
}

// ToWorld turns a set-data position relative to s into world coordinates:
// rotate about Y by Angle[1], then add Pos. The rotation's direction is
// newserv's (VectorXYZF::rotate_y); check it against a real client (an
// enemy's kill position is where the player stood) before relying on
// facing for anything finer than "which way to walk".
func (s Section) ToWorld(p [3]float32) [3]float32 {
	a := float64(s.Angle[1]&0xFFFF) / 0x10000 * 2 * math.Pi
	c, sn := math.Cos(a), math.Sin(a)
	x, z := float64(p[0]), float64(p[2])
	return [3]float32{s.Pos[0] + float32(x*c+z*sn), s.Pos[1] + p[1], s.Pos[2] + float32(-x*sn+z*c)}
}

const sectionSize = 0x3C

// ParseSections reads the section table of a *N.REL file. Root:
// {u32 count, f32 draw distance, ptr sections, ...}.
func ParseSections(d []byte) ([]Section, error) {
	r, err := parseREL(d)
	if err != nil {
		return nil, err
	}
	count, err := r.u32(r.root)
	if err != nil {
		return nil, err
	}
	arr, err := r.u32(r.root + 8)
	if err != nil {
		return nil, err
	}
	if count > 4096 || uint64(arr)+uint64(count)*sectionSize > uint64(len(d)) {
		return nil, fmt.Errorf("section table %#x x %d outside file", arr, count)
	}
	out := make([]Section, count)
	for i := range out {
		o := arr + uint32(i)*sectionSize
		s := Section{ID: binary.LittleEndian.Uint32(d[o:])}
		for c := 0; c < 3; c++ {
			s.Pos[c] = r.f32(o + 4 + uint32(c*4))
			s.Angle[c] = binary.LittleEndian.Uint32(d[o+0x10+uint32(c*4):])
		}
		out[i] = s
	}
	return out, nil
}

// Bounds is a top-down rectangle in world units (x right, z down).
type Bounds struct{ X0, Z0, X1, Z1 float64 }

func finite(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) && math.Abs(float64(v)) < 1e6
}

// RenderSVG draws a floor plan: walkable floors filled and shaded by height
// (darker is lower), walls as thin outlines. The SVG's user units are world
// units with its top-left at the bounds' corner, so placing it needs no
// calibration: scale 1, offset (X0, Z0).
func RenderSVG(faces []Face, title string) ([]byte, Bounds, error) {
	type tri struct {
		pts [3][2]float64
		y   float64
	}
	var floors, walls []tri
	b := Bounds{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	minY, maxY := math.Inf(1), math.Inf(-1)
	for _, f := range faces {
		ok := true
		for _, v := range f.V {
			ok = ok && finite(v[0]) && finite(v[1]) && finite(v[2])
		}
		if !ok || f.Flags&FlagInvisible != 0 {
			continue
		}
		var t tri
		for i, v := range f.V {
			t.pts[i] = [2]float64{float64(v[0]), float64(v[2])}
			t.y += float64(v[1]) / 3
		}
		// Walkable floor has bit 0x01 (0x101 in caves, 0x1 in the Ruins and
		// Pioneer 2) or 0x40 (Ruins corridors, 0x140). Upward faces flagged
		// only 0x120 are tops of walls and blocks, up to 150 units high:
		// drawing them would cover the rooms below.
		switch {
		case f.Normal[1] > 0.5 && f.Flags&(FlagFloor|FlagFloorAlt) != 0:
			floors = append(floors, t)
		case math.Abs(float64(f.Normal[1])) < 0.5 && f.Flags&FlagWall != 0:
			walls = append(walls, t)
		}
	}
	if len(floors) == 0 {
		return nil, Bounds{}, errors.New("no floor faces")
	}
	// Bounds from the bulk of the floor: a few stray faces far away (boss
	// arenas have some) would otherwise shrink the map to a speck. Faces
	// outside the kept box are dropped.
	var verts [][2]float64
	for _, t := range floors {
		verts = append(verts, t.pts[:]...)
	}
	keep := robustBox(verts, func(p [2]float64) [2]float64 { return p })
	inBox := func(t tri) bool {
		for _, p := range t.pts {
			if p[0] < keep.X0 || p[0] > keep.X1 || p[1] < keep.Z0 || p[1] > keep.Z1 {
				return false
			}
		}
		return true
	}
	floors = filter(floors, inBox)
	walls = filter(walls, inBox)
	if len(floors) == 0 {
		return nil, Bounds{}, errors.New("no floor faces")
	}
	for _, t := range append(append([]tri(nil), floors...), walls...) {
		for _, p := range t.pts {
			b.X0, b.X1 = math.Min(b.X0, p[0]), math.Max(b.X1, p[0])
			b.Z0, b.Z1 = math.Min(b.Z0, p[1]), math.Max(b.Z1, p[1])
		}
	}
	for _, t := range floors {
		minY, maxY = math.Min(minY, t.y), math.Max(maxY, t.y)
	}
	const pad = 10
	b.X0, b.Z0, b.X1, b.Z1 = math.Floor(b.X0-pad), math.Floor(b.Z0-pad), math.Ceil(b.X1+pad), math.Ceil(b.Z1+pad)
	w, h := b.X1-b.X0, b.Z1-b.Z0

	// Floors in height bands, lowest first so upper levels draw on top.
	const bands = 10
	span := math.Max(maxY-minY, 1)
	byBand := make([][]tri, bands)
	for _, t := range floors {
		i := int((t.y - minY) / span * (bands - 1))
		byBand[i] = append(byBand[i], t)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" width="%g" height="%g" viewBox="0 0 %g %g">`+"\n", w, h, w, h)
	fmt.Fprintf(&sb, "<title>%s</title>\n", escape(title))
	path := func(ts []tri) string {
		var p strings.Builder
		for _, t := range ts {
			fmt.Fprintf(&p, "M%.1f %.1fL%.1f %.1fL%.1f %.1fZ",
				t.pts[0][0]-b.X0, t.pts[0][1]-b.Z0, t.pts[1][0]-b.X0, t.pts[1][1]-b.Z0, t.pts[2][0]-b.X0, t.pts[2][1]-b.Z0)
		}
		return p.String()
	}
	for i, ts := range byBand {
		if len(ts) == 0 {
			continue
		}
		l := 30 + 45*float64(i)/float64(bands-1) // lightness %
		c := fmt.Sprintf("hsl(140,22%%,%.0f%%)", l)
		fmt.Fprintf(&sb, `<path fill="%s" stroke="%s" stroke-width="0.6" stroke-linejoin="round" d="%s"/>`+"\n", c, c, path(ts))
	}
	sort.Slice(walls, func(i, j int) bool { return walls[i].y < walls[j].y })
	if len(walls) > 0 {
		fmt.Fprintf(&sb, `<path fill="none" stroke="#c9d4df" stroke-opacity="0.35" stroke-width="0.5" d="%s"/>`+"\n", path(walls))
	}
	sb.WriteString("</svg>\n")
	return []byte(sb.String()), b, nil
}

func escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// Fit places a map image in world coordinates: its top-left pixel sits at
// (X, Z), each pixel spans Scale world units, and it is rotated Rotate
// degrees (a multiple of 90) about that corner, mirrored first if Flip.
// Stored in data/maps/maps.json keyed by Key(area, layout) ("01-00"); older
// files keyed by plain floor number ("1") still load. Source is "disc" for
// fits written by cmd/extract and empty for hand calibrations.
type Fit struct {
	Image   string  `json:"image"`
	X       float64 `json:"x"`
	Z       float64 `json:"z"`
	Scale   float64 `json:"scale"`
	Rotate  int     `json:"rotate"`
	Flip    bool    `json:"flip"`
	Opacity float64 `json:"opacity"`
	Source  string  `json:"source,omitempty"`
}

func filter[T any](in []T, keep func(T) bool) []T {
	out := in[:0:0]
	for _, v := range in {
		if keep(v) {
			out = append(out, v)
		}
	}
	return out
}

// robustBox is the 1st..99th percentile box of the points, grown by half
// its size (at least 200 units) on each side: generous for real geometry,
// tight enough to drop isolated faces thousands of units away.
func robustBox[T any](items []T, at func(T) [2]float64) Bounds {
	xs, zs := make([]float64, len(items)), make([]float64, len(items))
	for i, it := range items {
		p := at(it)
		xs[i], zs[i] = p[0], p[1]
	}
	sort.Float64s(xs)
	sort.Float64s(zs)
	q := func(v []float64, f float64) float64 { return v[int(f*float64(len(v)-1))] }
	x0, x1, z0, z1 := q(xs, 0.01), q(xs, 0.99), q(zs, 0.01), q(zs, 0.99)
	gx, gz := math.Max((x1-x0)*0.5, 200), math.Max((z1-z0)*0.5, 200)
	return Bounds{x0 - gx, z0 - gz, x1 + gx, z1 + gz}
}
