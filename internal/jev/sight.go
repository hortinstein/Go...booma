package jev

import (
	"image"
	"math"
)

// Sight is what code reads off one emulator frame: the HP bar in the HUD and
// the radar's enemy blips. The server never learns where a monster has
// walked to (the client simulates them), and hits reach it late or not at
// all, so in a fight the screen is the better witness. Reading it is pixel
// counting, not a vision model: a few milliseconds a frame, so a fight can
// be decided a step at a time.
//
// Positions are fractions of the frame, measured on PSO Ver.2 (NTSC) at
// 640x480 and any multiple of it.
type Sight struct {
	// HP is the fraction of max HP the HUD bar shows (green, or yellow when
	// low); -1 when no bar was found (menus, loading).
	HP float64 `json:"hp"`
	// Lost is the fraction shown red: HP lost in the last moment.
	Lost float64 `json:"lost,omitempty"`
	// Radar is true when the field radar is on screen.
	Radar bool `json:"radar"`
	// Blips are the enemies on the radar, relative to the character at its
	// centre: X to the right, Y up, in radar half-widths (about 1 at the
	// frame's edge).
	Blips []Blip `json:"blips,omitempty"`
	// Doors are the door bars on the radar, same units.
	Doors []Blip `json:"doors,omitempty"`
	// Target is true when the game shows its target box (lower left: the
	// locked enemy's name and attribute): an enemy is in front and in
	// reach, and an attack now goes to it.
	Target bool `json:"target,omitempty"`
	// Text is true when a text box is open (a message capsule, a
	// console, someone talking): the character can't move until it is
	// paged through with A.
	Text bool `json:"text,omitempty"`
}

// Blip is one enemy dot on the radar.
type Blip struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Size   int     `json:"size"`             // pixels in the dot
	Locked bool    `json:"locked,omitempty"` // a door shown red
}

// R is the blip's distance from the centre in radar half-widths.
func (b Blip) R() float64 { return math.Hypot(b.X, b.Y) }

// The HUD's HP bar and the radar's frame, as fractions of the frame.
const (
	hpBarX0, hpBarX1, hpBarY = 0.153, 0.333, 0.126
	radarX0, radarX1         = 0.7469, 0.9523
	radarY0, radarY1         = 0.1302, 0.4010
	// The target box's top-left corner (blue border, like the radar's).
	targetX, targetY = 0.0477, 0.7198
	// The text box: white, upper middle. Two rows inside it, clear of the
	// text's lines.
	textX0, textX1     = 0.20, 0.70
	textYTop, textYBot = 0.262, 0.415
)

// Read reads a frame.
func Read(img image.Image) Sight {
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	at := func(fx, fy float64) (int, int) { return b.Min.X + int(fx*w), b.Min.Y + int(fy*h) }
	s := Sight{HP: -1}

	// HP bar: count fill (green or yellow), red and grey along a row, on
	// three rows round the bar's middle, and keep the row that reads as a
	// whole bar.
	x0, _ := at(hpBarX0, 0)
	x1, _ := at(hpBarX1, 0)
	for _, dy := range []float64{0, -0.002, 0.002} {
		_, y := at(0, hpBarY+dy)
		var fill, lost, empty int
		for x := x0; x < x1; x++ {
			r, g, bl := rgb(img, x, y)
			switch {
			case g > 150 && r < 120 && bl < 120, r > 170 && g > 170 && bl < 90: // green, yellow
				fill++
			case r > 150 && g < 80 && bl < 80:
				lost++
			case r > 90 && r < 180 && abs8(r, g) < 20 && abs8(g, bl) < 20: // grey
				empty++
			}
		}
		if n := fill + lost + empty; float64(n) > 0.85*float64(x1-x0) {
			s.HP = float64(fill) / float64(n)
			s.Lost = float64(lost) / float64(n)
			break
		}
	}

	// Target box: a blue top border and left border at its corner, dark inside.
	borderBlue := func(x, y int) bool { r, g, bl := rgb(img, x, y); return bl > 140 && g > 90 && g < 180 && r < 100 }
	tx, ty := at(targetX, targetY)
	top, left := 0, 0
	tx1, _ := at(targetX+0.12, 0)
	_, ty1 := at(0, targetY+0.06)
	for x := tx + 2; x < tx1; x++ {
		if borderBlue(x, ty) || borderBlue(x, ty+1) || borderBlue(x, ty-1) {
			top++
		}
	}
	for y := ty + 2; y < ty1; y++ {
		if borderBlue(tx, y) || borderBlue(tx+1, y) || borderBlue(tx-1, y) {
			left++
		}
	}
	inR, inG, inB := rgb(img, tx+6, ty+6)
	s.Target = float64(top) > 0.8*float64(tx1-tx-2) && float64(left) > 0.8*float64(ty1-ty-2) && inR < 40 && inG < 60 && inB < 140

	// Text box: both rows almost all white.
	whiteRow := func(fy float64) bool {
		x0, y := at(textX0, fy)
		x1, _ := at(textX1, fy)
		n := 0
		for x := x0; x < x1; x++ {
			if r, g, bl := rgb(img, x, y); r > 225 && g > 225 && bl > 225 {
				n++
			}
		}
		return float64(n) > 0.9*float64(x1-x0)
	}
	s.Text = whiteRow(textYTop) && whiteRow(textYBot)

	// Radar: its blue frame says it is up; enemies are small orange dots.
	rx0, ry0 := at(radarX0, radarY0)
	rx1, ry1 := at(radarX1, radarY1)
	blue := 0
	for _, y := range []int{ry0 - 1, ry0, ry0 + 1} {
		n := 0
		for x := rx0; x < rx1; x++ {
			if r, g, bl := rgb(img, x, y); bl > 140 && g > 90 && r < 120 {
				n++
			}
		}
		blue = max(blue, n)
	}
	s.Radar = float64(blue) > 0.5*float64(rx1-rx0)
	if !s.Radar {
		return s
	}
	cx, cy, half := float64(rx0+rx1)/2, float64(ry0+ry1)/2, float64(rx1-rx0)/2
	scale := max(1, b.Dx()*b.Dy()/(640*480))
	dots := func(is func(r, g, b int) bool, minN, maxN int) []Blip {
		var out []Blip
		seen := map[[2]int]bool{}
		in := func(x, y int) bool {
			if x <= rx0+2 || x >= rx1-2 || y <= ry0+2 || y >= ry1-2 {
				return false
			}
			r, g, bl := rgb(img, x, y)
			return is(r, g, bl)
		}
		for y := ry0 + 3; y < ry1-3; y++ {
			for x := rx0 + 3; x < rx1-3; x++ {
				if seen[[2]int{x, y}] || !in(x, y) {
					continue
				}
				var sx, sy, n int
				stack := [][2]int{{x, y}}
				seen[[2]int{x, y}] = true
				for len(stack) > 0 {
					p := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					sx, sy, n = sx+p[0], sy+p[1], n+1
					for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
						q := [2]int{p[0] + d[0], p[1] + d[1]}
						if !seen[q] && in(q[0], q[1]) {
							seen[q] = true
							stack = append(stack, q)
						}
					}
				}
				if n < minN*scale || n > maxN*scale {
					continue
				}
				out = append(out, Blip{X: (float64(sx)/float64(n) - cx) / half, Y: -(float64(sy)/float64(n) - cy) / half, Size: n})
			}
		}
		return out
	}
	// Enemies are orange dots (8-20 pixels at 640x480; fewer is the edge
	// of the character's arrow, more is a patch of scenery).
	s.Blips = dots(func(r, g, b int) bool { return r > 200 && g > 100 && g < 200 && b < 110 && r-g > 45 }, 3, 180)
	// Doors are bars: red while locked, green once open. The character's
	// own arrow is red too (the first player's colour), at the centre.
	for _, d := range dots(func(r, g, b int) bool { return r > 190 && g < 70 && b < 70 }, 6, 200) {
		if d.R() > 0.08 {
			d.Locked = true
			s.Doors = append(s.Doors, d)
		}
	}
	s.Doors = append(s.Doors, dots(func(r, g, b int) bool { return g > 190 && r < 100 && b < 100 }, 6, 200)...)
	return s
}

func rgb(img image.Image, x, y int) (int, int, int) {
	r, g, b, _ := img.At(x, y).RGBA()
	return int(r >> 8), int(g >> 8), int(b >> 8)
}

func abs8(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}
