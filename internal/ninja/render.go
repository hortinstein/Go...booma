package ninja

import (
	"image"
	"image/color"
	"math"
)

// Part is a model with the textures its Tex indices refer to.
type Part struct {
	Model *Model
	Tex   []*image.NRGBA
	At    Mat // placement (e.g. a body bone); zero means identity
	Tint  color.NRGBA
}

// View chooses the camera: yaw in degrees around the vertical axis and the
// box of model space to frame (y from Y0 to Y1, centred on CX, CZ).
type View struct {
	Yaw, Pitch     float64
	CX, CZ, Y0, Y1 float32
}

// Render draws parts orthographically into a w x h transparent image with
// nearest-neighbour texturing, alpha test and simple directional light.
func Render(parts []Part, v View, w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	z := make([]float32, w*h)
	for i := range z {
		z[i] = float32(math.Inf(1))
	}
	cy, sy := float32(math.Cos(v.Yaw*math.Pi/180)), float32(math.Sin(v.Yaw*math.Pi/180))
	cp, sp := float32(math.Cos(v.Pitch*math.Pi/180)), float32(math.Sin(v.Pitch*math.Pi/180))
	span := v.Y1 - v.Y0
	s := float32(h) / span
	midY := (v.Y0 + v.Y1) / 2
	proj := func(p [3]float32) [3]float32 {
		x, y, zz := p[0]-v.CX, p[1]-midY, p[2]-v.CZ
		x, zz = x*cy+zz*sy, -x*sy+zz*cy
		y, zz = y*cp-zz*sp, y*sp+zz*cp
		return [3]float32{float32(w)/2 + x*s, float32(h)/2 - y*s, -zz}
	}
	// Pass 0 draws opaque texels and writes depth; pass 1 blends the
	// translucent ones (soft fur, glows) over them, depth-tested.
	for pass := 0; pass < 2; pass++ {
		for _, part := range parts {
			at := part.At
			if at == (Mat{}) {
				at = Identity()
			}
			for _, g := range part.Model.Groups {
				var tex *image.NRGBA
				if g.Tex >= 0 && g.Tex < len(part.Tex) {
					tex = part.Tex[g.Tex]
				}
				for t := 0; t+8 < len(g.Pos); t += 9 {
					var wp, sc [3][3]float32
					for k := 0; k < 3; k++ {
						wp[k] = at.Apply([3]float32{g.Pos[t+k*3], g.Pos[t+k*3+1], g.Pos[t+k*3+2]})
						sc[k] = proj(wp[k])
					}
					// light from the face normal (camera space), two-sided
					ax, ay, az := wp[1][0]-wp[0][0], wp[1][1]-wp[0][1], wp[1][2]-wp[0][2]
					bx, by, bz := wp[2][0]-wp[0][0], wp[2][1]-wp[0][1], wp[2][2]-wp[0][2]
					nx, ny, nz := ay*bz-az*by, az*bx-ax*bz, ax*by-ay*bx
					nl := float32(math.Sqrt(float64(nx*nx + ny*ny + nz*nz)))
					light := float32(1)
					if nl > 0 {
						d := (nx*0.3 + ny*0.6 + nz*0.75) / nl
						light = 0.55 + 0.45*float32(math.Abs(float64(d)))
					}
					uv := [3][2]float32{}
					for k := 0; k < 3; k++ {
						uv[k] = [2]float32{g.UV[t/3*2+k*2], g.UV[t/3*2+k*2+1]}
					}
					raster(img, z, sc, uv, tex, light, part.Tint, pass == 1)
				}
			}
		}
	}
	return img
}

// raster fills one triangle. The opaque pass draws texels with alpha >= 248
// and writes depth; the blend pass composites texels with alpha between 8
// and 247 over what is there, without writing depth.
func raster(img *image.NRGBA, zb []float32, p [3][3]float32, uv [3][2]float32, tex *image.NRGBA, light float32, tint color.NRGBA, blend bool) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	minX := int(math.Max(0, math.Floor(float64(min(p[0][0], p[1][0], p[2][0])))))
	maxX := int(math.Min(float64(w-1), math.Ceil(float64(max(p[0][0], p[1][0], p[2][0])))))
	minY := int(math.Max(0, math.Floor(float64(min(p[0][1], p[1][1], p[2][1])))))
	maxY := int(math.Min(float64(h-1), math.Ceil(float64(max(p[0][1], p[1][1], p[2][1])))))
	area := (p[1][0]-p[0][0])*(p[2][1]-p[0][1]) - (p[2][0]-p[0][0])*(p[1][1]-p[0][1])
	if area == 0 {
		return
	}
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			px, py := float32(x)+0.5, float32(y)+0.5
			w0 := ((p[1][0]-px)*(p[2][1]-py) - (p[2][0]-px)*(p[1][1]-py)) / area
			w1 := ((p[2][0]-px)*(p[0][1]-py) - (p[0][0]-px)*(p[2][1]-py)) / area
			w2 := 1 - w0 - w1
			if w0 < 0 || w1 < 0 || w2 < 0 {
				continue
			}
			zz := w0*p[0][2] + w1*p[1][2] + w2*p[2][2]
			i := y*w + x
			if zz >= zb[i] {
				continue
			}
			c := color.NRGBA{200, 200, 200, 255}
			if tex == nil && blend {
				continue // untextured is opaque: drawn in the first pass
			}
			if tex != nil {
				u := w0*uv[0][0] + w1*uv[1][0] + w2*uv[2][0]
				v := w0*uv[0][1] + w1*uv[1][1] + w2*uv[2][1]
				tw, th := tex.Rect.Dx(), tex.Rect.Dy()
				tx := int(math.Floor(float64(u)*float64(tw))) % tw
				ty := int(math.Floor(float64(1-v)*float64(th))) % th
				if tx < 0 {
					tx += tw
				}
				if ty < 0 {
					ty += th
				}
				c = tex.NRGBAAt(tx, ty)
				if opaque := c.A >= 248; opaque == blend || c.A < 8 {
					continue
				}
			}
			if tint.A != 0 {
				c.R, c.G, c.B = mul(c.R, tint.R), mul(c.G, tint.G), mul(c.B, tint.B)
			}
			out := color.NRGBA{shade(c.R, light), shade(c.G, light), shade(c.B, light), 255}
			if blend {
				img.SetNRGBA(x, y, over(img.NRGBAAt(x, y), out, c.A))
				continue
			}
			img.SetNRGBA(x, y, out)
			zb[i] = zz
		}
	}
}

func mul(a, b uint8) uint8 { return uint8(int(a) * int(b) / 255) }
func shade(c uint8, l float32) uint8 {
	v := float32(c) * l
	if v > 255 {
		v = 255
	}
	return uint8(v)
}

// over composites src with alpha a onto dst (which may be transparent).
func over(dst, src color.NRGBA, a uint8) color.NRGBA {
	sa, da := float32(a)/255, float32(dst.A)/255
	oa := sa + da*(1-sa)
	if oa == 0 {
		return color.NRGBA{}
	}
	mix := func(s, d uint8) uint8 { return uint8((float32(s)*sa + float32(d)*da*(1-sa)) / oa) }
	return color.NRGBA{mix(src.R, dst.R), mix(src.G, dst.G), mix(src.B, dst.B), uint8(oa * 255)}
}
