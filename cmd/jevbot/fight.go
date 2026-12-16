package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"log"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

	"bogoma/internal/jev"
)

// The radar is a fixed map: world +x to the right, +z down, about 270 world
// units from its centre to its edge. Measured on Forest 1 (December 2026)
// by moving the character and watching two door bars shift on it; the
// camera barely turns on its own, so a radar that turns with the camera has
// not been ruled out yet (the camera-reset trigger, c, can now test it).
const (
	radarUnits = 270.0 // world units per radar half-width
	engageAt   = 0.45  // a blip this close (in radar half-widths, about 120 units) starts a fight
	fightOver  = 0.75  // no blip this close for a few looks ends it
	reach      = 45.0  // world units a saber combo reaches
)

// look takes a screenshot and reads it: the frame (JPEG, for the record)
// and the sight.
func (b *bot) look() ([]byte, jev.Sight) {
	if *noPad && *noShots {
		return nil, jev.Sight{HP: -1}
	}
	c := exec.Command("import", "-window", "root", "-resize", "50%", "png:-")
	c.Env = append(os.Environ(), "DISPLAY="+*display)
	out, err := c.Output()
	if err != nil {
		log.Printf("look: %v", err)
		return nil, jev.Sight{HP: -1}
	}
	img, _, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		return nil, jev.Sight{HP: -1}
	}
	s := jev.Read(img)
	var j bytes.Buffer
	jpeg.Encode(&j, img, &jpeg.Options{Quality: 70})
	if s.HP >= 0 {
		b.hpSeen = append(b.hpSeen, hpAt{time.Now(), s.HP})
		if len(b.hpSeen) > 50 {
			b.hpSeen = b.hpSeen[len(b.hpSeen)-50:]
		}
	}
	return j.Bytes(), s
}

type hpAt struct {
	t  time.Time
	hp float64
}

// lost3s is the HP fraction lost over the last three seconds of looks.
func (b *bot) lost3s() float64 {
	if len(b.hpSeen) == 0 {
		return 0
	}
	now := b.hpSeen[len(b.hpSeen)-1].hp
	top := now
	for _, h := range b.hpSeen {
		if time.Since(h.t) <= 3*time.Second {
			top = math.Max(top, h.hp)
		}
	}
	return top - now
}

// nearBlip is the nearest enemy blip's distance in radar half-widths (2 when none).
func nearBlip(s jev.Sight) float64 {
	d := 2.0
	for _, bl := range s.Blips {
		d = math.Min(d, bl.R())
	}
	return d
}

// seen turns radar blips into world positions round the character at (x, z).
func (b *bot) seen(s jev.Sight, x, z float64) []jev.Seen {
	var out []jev.Seen
	for _, bl := range s.Blips {
		if bl.R() > fightOver {
			continue
		}
		ex, ez := x+bl.X*radarUnits, z-bl.Y*radarUnits
		out = append(out, jev.Seen{Dist: math.Hypot(ex-x, ez-z), Bearing: b.bearing(math.Atan2(ez-z, ex-x)), X: ex, Z: ez})
	}
	return out
}

// bearing names a world direction relative to the camera, as a player at
// the screen would say it.
func (b *bot) bearing(dir float64) string {
	if !b.known || b.side == 0 {
		return "unknown direction"
	}
	a := angleTo(b.cam, dir) * b.side // >0: to the right
	names := []string{"ahead", "ahead-right", "right", "behind-right", "behind", "behind-left", "left", "ahead-left"}
	i := int(math.Round(a/(math.Pi/4))+8) % 8
	return names[i]
}

// fightLoop hands every move of a fight to Jev until no enemy is near, the
// character dies, or the budget runs out.
func (b *bot) fightLoop(ctx context.Context) string {
	b.fightN++
	start := time.Now()
	before, _ := b.room()
	b.calibrate()
	var history []string
	var kills []string
	combos, landed, dealtLanded, quiet, steps := 0, 0, 0, 0, 0
	lastHeal := -1.0
	record := map[string]jev.MoveStat{}
	pending, pendingHP, repeat, lastKey := "", -1.0, 0, ""
	dead, blocked := 0, 0
	b.fighting = true
	defer func() { b.fighting = false }()
	log.Printf("fight %d: Jev takes every move", b.fightN)
	for ctx.Err() == nil && b.cost < *budget && (*maxTurns == 0 || b.turns < *maxTurns) {
		shot, s := b.look()
		// The HP lost since the last move was decided is that move's price.
		if pending != "" && pendingHP >= 0 && s.HP >= 0 {
			r := record[pending]
			r.HPLost += math.Max(0, pendingHP-s.HP)
			record[pending] = r
			pending = ""
		}
		if s.HP == 0 {
			if dead++; dead >= 2 { // twice: one frame can catch the bar mid-flash
				return b.fightEnd(start, combos, landed, kills, "the character died")
			}
			time.Sleep(300 * time.Millisecond)
			continue
		}
		dead = 0
		x, z, ok := b.pos()
		if !ok {
			return "lost position"
		}
		enemies := b.seen(s, x, z)
		if len(enemies) == 0 {
			if quiet++; quiet >= 3 || !s.Radar && quiet >= 2 {
				return b.fightEnd(start, combos, landed, kills, "no enemy near")
			}
			time.Sleep(400 * time.Millisecond)
			continue
		}
		quiet = 0
		now, _ := b.room()
		perHit := 0.0
		if landed > 0 {
			perHit = float64(dealtLanded) / float64(landed)
		}
		in := jev.FightInputs{Session: b.session, Name: b.name, Class: b.class, Level: b.level, Floor: b.floor,
			Fight: b.fightN, Step: steps, Seconds: time.Since(start).Seconds(),
			HP: s.HP, MaxHP: b.maxHP, HPLost3s: b.lost3s(), Enemies: enemies, Monomates: b.monomates, LastHeal: lastHeal,
			Dealt: now.dealt() - before.dealt(), Kills: kills, Combos: combos, Landed: landed, PerHit: perHit, Reach: reach,
			History: last(history, 4), Record: record, Repeat: repeat, Locked: s.Target}
		c := jev.BuildFight(in)
		dec, taken := b.ask(ctx, c)
		steps++
		dec.Mode, dec.Fight, dec.Sight = "fight", b.fightN, &s
		if taken == nil {
			post(dec, shot)
			continue
		}
		dealtBefore := now.dealt()
		if taken.Key == lastKey {
			repeat++
		} else {
			repeat, lastKey = 1, taken.Key
		}
		outcome := b.move(ctx, taken.Action)
		b.rec.add("jev", fmt.Sprintf("%s (%.0f%%): %s", taken.Key, 100*dec.Probabilities[dec.Choice], outcome))
		after, _ := b.room()
		d := after.dealt() - dealtBefore
		for idx, e := range after.enemies {
			if e.Dead && !now.enemies[idx].Dead {
				kills = append(kills, fmt.Sprintf("%s #%d", e.Name, idx))
				outcome += fmt.Sprintf("; defeated %s", e.Name)
				log.Printf("fight %d: defeated %s #%d", b.fightN, e.Name, idx)
			}
		}
		switch taken.Action.Kind {
		case "swing":
			combos++
			if d > 0 {
				landed++
				dealtLanded += d
			}
		case "item":
			b.monomates = max(0, b.monomates-1)
			_, s2 := b.look()
			if s2.HP >= 0 && s.HP >= 0 {
				lastHeal = math.Max(0, s2.HP-s.HP)
				outcome += fmt.Sprintf("; HP %.0f%% → %.0f%%", s.HP*100, s2.HP*100)
			}
		}
		if d > 0 {
			outcome += fmt.Sprintf("; dealt %d", d)
		}
		r := record[taken.Key]
		r.N++
		r.Dealt += d
		record[taken.Key] = r
		pending, pendingHP = taken.Key, s.HP
		dec.Outcome = outcome
		history = append(history, fmt.Sprintf("%s: %s", taken.Key, outcome))
		// Every move blocked: the enemies are out of reach (behind a wall
		// or a fence, in a room not open yet). That's the strategist's
		// problem, not a fight.
		if strings.HasPrefix(outcome, "blocked") || strings.Contains(outcome, "no target box") {
			if blocked++; blocked >= 5 {
				b.noEngageUntil = time.Now().Add(20 * time.Second)
				return b.fightEnd(start, combos, landed, kills, "stuck: the enemies can't be reached from here")
			}
		} else {
			blocked = 0
		}
		post(dec, shot)
	}
	return b.fightEnd(start, combos, landed, kills, "stopped")
}

func (b *bot) fightEnd(start time.Time, combos, landed int, kills []string, why string) string {
	r := fmt.Sprintf("fight %d over after %.0f s (%s): %d of %d combos landed", b.fightN, time.Since(start).Seconds(), why, landed, combos)
	if len(kills) > 0 {
		r += ", defeated " + strings.Join(kills, ", ")
	}
	log.Print(r)
	return r
}

// move carries out one fight step.
func (b *bot) move(ctx context.Context, a jev.Action) string {
	if *noPad {
		sleep(ctx, time.Second)
		return "not carried out (-no-pad)"
	}
	x, z, _ := b.pos()
	switch a.Kind {
	case "swing":
		// Aim: tap toward the enemy, then by the next-nearest stick keys,
		// until the game shows its target box (an enemy in front and in
		// reach). A combo with no box goes into the air.
		locked := false
		for i, k := range b.best(math.Atan2(a.Z-z, a.X-x)) {
			if i == 0 && (!b.known || b.side == 0) {
				continue
			}
			if _, s := b.look(); s.Target {
				locked = true
				break
			}
			if d, _, _, ok := b.press(k, 90*time.Millisecond); ok {
				b.learn(k, d)
			}
		}
		if !locked {
			_, s := b.look()
			locked = s.Target
		}

		if !locked {
			return "turned, but no target box appeared, so did not swing"
		}
		// A combo's next press has to land near the end of the swing before
		// it (about half a second); quicker presses are dropped.
		for i := 0; i < 3; i++ {
			key("z", 90*time.Millisecond)
			time.Sleep(450 * time.Millisecond)
		}
		time.Sleep(200 * time.Millisecond)
		return "swung a combo at a locked target"
	case "step":
		// Toward an enemy: along the map's route, not straight at it (a
		// straight line runs into the wall between, and the radar sees
		// through walls).
		if a.Target == jev.Toward {
			if path := b.route(a.X, a.Z); len(path) > 0 {
				b.drive(ctx, path, reach*0.8, time.Duration(a.Seconds*float64(time.Second)))
				x2, z2, _ := b.pos()
				if d := math.Hypot(x2-x, z2-z); d >= 2 {
					return fmt.Sprintf("moved %.0f units along the route", d)
				}
				return "blocked"
			}
		}
		dir := math.Atan2(a.Z-z, a.X-x)
		switch a.Target {
		case jev.Away:
			dir += math.Pi
		case jev.Across:
			dir += math.Pi / 2
		}
		k := b.best(dir)[0]
		d, x2, z2, moved := b.press(k, time.Duration(a.Seconds*float64(time.Second)))
		if !moved {
			return "blocked"
		}
		b.learn(k, d)
		return fmt.Sprintf("moved %.0f units", math.Hypot(x2-x, z2-z))
	case "item":
		key("x", 90*time.Millisecond)
		time.Sleep(1200 * time.Millisecond)
		return "used the B palette slot (Monomate)"
	case "hold":
		sleep(ctx, time.Duration(a.Seconds*float64(time.Second)))
		return "waited"
	}
	return "unknown move " + a.Kind
}

// faceDir turns toward a world direction with a tap of the nearest stick key.
func (b *bot) faceDir(dir float64) {
	if !b.known || b.side == 0 {
		return
	}
	k := b.best(dir)[0]
	if d, _, _, ok := b.press(k, 90*time.Millisecond); ok {
		b.learn(k, d)
	}
}

func last(s []string, n int) []string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}
