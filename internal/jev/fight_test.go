package jev

import (
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
)

func fightKeys(c Context) string {
	var k []string
	for _, o := range c.Options {
		k = append(k, o.Key)
	}
	return strings.Join(k, ",")
}

func TestBuildFight(t *testing.T) {
	in := FightInputs{Name: "Bogo", HP: 0.5, MaxHP: 40, Monomates: 4, Reach: 45, LastHeal: -1,
		Enemies: []Seen{{Dist: 30, Bearing: "ahead", X: 0, Z: -30}, {Dist: 60, Bearing: "left", X: -60, Z: 0}},
		Record:  map[string]MoveStat{"sidestep": {N: 20, HPLost: 0.43}}, Repeat: 20}
	c := BuildFight(in)
	if c.Mode != "fight" || !c.Playable {
		t.Fatalf("mode %q playable %v", c.Mode, c.Playable)
	}
	if k := fightKeys(c); k != "attack,back_off,sidestep,heal,wait,none_good" {
		t.Errorf("in reach: %s", k)
	}
	if c.State.Health["hp"] != "20 of 40 (50%)" {
		t.Errorf("hp %v", c.State.Health["hp"])
	}
	for _, o := range c.Options {
		if o.Key == "sidestep" && !strings.Contains(o.Description, "taken 20 times; 43% of max HP lost") {
			t.Errorf("sidestep not priced: %s", o.Description)
		}
	}
	if q := c.Question(); !strings.Contains(q.Instructions.(map[string]string)["task"], "fight") {
		t.Errorf("task %v", q.Instructions)
	}
	// Far, full health: close in, no heal.
	in.Enemies, in.HP = []Seen{{Dist: 150, Bearing: "right", X: 150}}, 1
	if k := fightKeys(BuildFight(in)); k != "close_in,back_off,sidestep,wait,none_good" {
		t.Errorf("far: %s", k)
	}
	if BuildFight(FightInputs{}).Playable {
		t.Error("no enemies, still a fight")
	}
}

// A frame drawn like PSO's HUD: an HP bar 23/40 full and the radar with
// one orange dot up and to the right of centre and a red door bar.
func TestRead(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 640, 480))
	for y := 0; y < 480; y++ {
		for x := 0; x < 640; x++ {
			img.Set(x, y, color.RGBA{20, 40, 20, 255})
		}
	}
	x0, x1 := px(hpBarX0, 640), px(hpBarX1, 640)
	split := x0 + int(math.Round(0.575*float64(x1-x0)))
	for y := px(hpBarY, 480) - 2; y <= px(hpBarY, 480)+2; y++ {
		for x := x0; x < x1; x++ {
			c := color.RGBA{30, 200, 30, 255}
			if x >= split {
				c = color.RGBA{130, 130, 130, 255}
			}
			img.Set(x, y, c)
		}
	}
	rx0, rx1, ry0, ry1 := px(radarX0, 640), px(radarX1, 640), px(radarY0, 480), px(radarY1, 480)
	for x := rx0; x <= rx1; x++ {
		img.Set(x, ry0, color.RGBA{50, 135, 180, 255})
		img.Set(x, ry1, color.RGBA{50, 135, 180, 255})
	}
	cx, cy := (rx0+rx1)/2, (ry0+ry1)/2
	for dy := -2; dy <= 1; dy++ {
		for dx := -2; dx <= 1; dx++ {
			img.Set(cx+30+dx, cy-20+dy, color.RGBA{245, 160, 60, 255})
		}
	}
	for dx := -6; dx <= 6; dx++ {
		for dy := 0; dy < 2; dy++ {
			img.Set(cx-40+dx, cy+40+dy, color.RGBA{230, 20, 20, 255})
		}
	}
	if Read(img).Target {
		t.Error("target box seen before one was drawn")
	}
	// The target box: blue top and left borders, dark inside.
	tx, ty := px(targetX, 640), px(targetY, 480)
	blue := color.RGBA{50, 135, 180, 255}
	for x := tx; x < px(targetX+0.13, 640); x++ {
		img.Set(x, ty, blue)
	}
	for y := ty; y < px(targetY+0.07, 480); y++ {
		img.Set(tx, y, blue)
	}
	s := Read(img)
	if !s.Target {
		t.Error("target box missed")
	}
	if math.Abs(s.HP-0.575) > 0.02 {
		t.Errorf("hp %.3f, want 0.575", s.HP)
	}
	if !s.Radar || len(s.Blips) != 1 || s.Blips[0].X < 0.4 || s.Blips[0].Y < 0.25 {
		t.Fatalf("radar %v blips %+v", s.Radar, s.Blips)
	}
	if len(s.Doors) != 1 || !s.Doors[0].Locked || s.Doors[0].X > 0 || s.Doors[0].Y > 0 {
		t.Errorf("doors %+v", s.Doors)
	}
	if Read(image.NewRGBA(image.Rect(0, 0, 640, 480))).HP != -1 {
		t.Error("a black frame has an HP bar")
	}
}

func px(f, n float64) int { return int(f * n) }

func TestReadText(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 640, 480))
	if Read(img).Text {
		t.Fatal("a black frame read as a text box")
	}
	for y := 120; y < 205; y++ {
		for x := 90; x < 465; x++ {
			img.Set(x, y, color.RGBA{250, 250, 250, 255})
		}
	}
	if !Read(img).Text {
		t.Fatal("the text box wasn't seen")
	}
}
