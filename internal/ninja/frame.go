package ninja

import (
	"bytes"
	"encoding/binary"
	"math"
)

// TextureNames returns the names in a file's NJTL texture list (the order a
// model's texture indices refer to), or nil when it has none.
func TextureNames(file []byte) []string {
	if len(file) < 16 || !bytes.HasPrefix(file, []byte("NJTL")) {
		return nil
	}
	size := int(binary.LittleEndian.Uint32(file[4:]))
	d := file[8:min(len(file), 8+size)]
	if len(d) < 8 {
		return nil
	}
	list := int(binary.LittleEndian.Uint32(d))
	n := int(binary.LittleEndian.Uint32(d[4:]))
	if n < 0 || n > 4096 || list < 0 || list+n*12 > len(d) {
		return nil
	}
	out := make([]string, n)
	for i := range out {
		p := int(binary.LittleEndian.Uint32(d[list+i*12:]))
		if p < 0 || p >= len(d) {
			continue
		}
		s := d[p:]
		if z := bytes.IndexByte(s, 0); z >= 0 {
			s = s[:z]
		}
		out[i] = string(s)
	}
	return out
}

// Frame returns a View at the given angles that fits every vertex of parts
// into a w x h image with a small margin.
func Frame(parts []Part, yaw, pitch float64, w, h int) View {
	cy, sy := math.Cos(yaw*math.Pi/180), math.Sin(yaw*math.Pi/180)
	cp, sp := math.Cos(pitch*math.Pi/180), math.Sin(pitch*math.Pi/180)
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, part := range parts {
		at := part.At
		if at == (Mat{}) {
			at = Identity()
		}
		for _, g := range part.Model.Groups {
			for t := 0; t+2 < len(g.Pos); t += 3 {
				p := at.Apply([3]float32{g.Pos[t], g.Pos[t+1], g.Pos[t+2]})
				x, y, z := float64(p[0]), float64(p[1]), float64(p[2])
				a := x*cy + z*sy
				z1 := -x*sy + z*cy
				b := y*cp - z1*sp
				x0, x1 = math.Min(x0, a), math.Max(x1, a)
				y0, y1 = math.Min(y0, b), math.Max(y1, b)
			}
		}
	}
	if math.IsInf(x0, 0) {
		return View{Yaw: yaw, Pitch: pitch, Y0: -1, Y1: 1}
	}
	a, b := (x0+x1)/2, (y0+y1)/2
	span := math.Max(y1-y0, (x1-x0)*float64(h)/float64(w)) * 1.08
	if span <= 0 {
		span = 1
	}
	// the model-space point that projects to the centre (camera depth 0)
	mx, my, mz := a*cy+b*sp*sy, b*cp, a*sy-b*sp*cy
	return View{Yaw: yaw, Pitch: pitch, CX: float32(mx), CZ: float32(mz),
		Y0: float32(my - span/2), Y1: float32(my + span/2)}
}
