package main

import (
	"bytes"
	"context"
	"image"
	"log"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"bogoma/internal/jev"
)

// The pilot is the middle tier: deterministic, no model, real time. It
// carries out a goal the strategist chose by holding the stick down and
// steering along the map's route several times a second, while a second
// goroutine reads the screen for danger. It hands off when something is
// beyond it: an enemy close (to Jev, a move at a time), or no progress
// (back to the strategist, who sees "stalled" and picks again).

const (
	senseEvery  = 500 * time.Millisecond // how often it reads the screen (a grab takes about 0.45 s)
	waypointHit = 25.0                   // units: close enough to a route point to aim at the next
	stallAfter  = 8 * time.Second        // no 10-unit progress for this long is a stall
)

// cameraBehind presses the Dreamcast's L trigger (RetroArch L2, bound to
// c in scripts/retroarch-bogoma.cfg), which swings the camera behind the
// character. Called after a press long enough that the character faces
// the way it went (facing, a world direction), so the camera then looks
// exactly that way and "up" on the stick goes there.
func (b *bot) cameraBehind(facing float64) {
	if *noPad {
		return
	}
	key("c", 90*time.Millisecond)
	time.Sleep(400 * time.Millisecond) // the swing takes a moment
	b.cam, b.known = facing, true
	if *verbose {
		log.Printf("camera behind, facing %.0f°", facing*180/math.Pi)
	}
}

// walkTo drives straight at one point.
func (b *bot) walkTo(ctx context.Context, tx, tz, radius float64, limit time.Duration) string {
	return b.follow(ctx, [][2]float64{{tx, tz}}, radius, limit)
}

// grab reads the screen without the fight bookkeeping (safe to call from
// the sensing goroutine).
func grab() (jev.Sight, bool) {
	c := exec.Command("import", "-window", "root", "-resize", "50%", "png:-")
	c.Env = append(os.Environ(), "DISPLAY="+*display)
	out, err := c.Output()
	if err != nil {
		return jev.Sight{HP: -1}, false
	}
	img, _, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		return jev.Sight{HP: -1}, false
	}
	return jev.Read(img), true
}

// closeText pages through an open text box (a message capsule, a
// console) with A: while one is up the character can't move, and every
// walk would end "blocked". It says whether there was one.
func (b *bot) closeText() bool {
	opened := false
	if *noPad {
		return false
	}
	for i := 0; i < 25; i++ {
		s, ok := grab()
		if !ok || !s.Text {
			break
		}
		if !opened {
			b.event("pilot", "a text box is open: paging through it")
			opened = true
		}
		key("z", 200*time.Millisecond)
		time.Sleep(800 * time.Millisecond)
	}
	return opened
}

// sensor reads the screen in the background and keeps the latest sight.
type sensor struct {
	mu   sync.Mutex
	s    jev.Sight
	at   time.Time
	stop chan struct{}
}

func startSensor() *sensor {
	se := &sensor{stop: make(chan struct{})}
	if *noShots {
		return se
	}
	go func() {
		t := time.NewTicker(senseEvery)
		defer t.Stop()
		for {
			if s, ok := grab(); ok {
				se.mu.Lock()
				se.s, se.at = s, time.Now()
				se.mu.Unlock()
			}
			select {
			case <-se.stop:
				return
			case <-t.C:
			}
		}
	}()
	return se
}

func (se *sensor) latest() (jev.Sight, time.Time) {
	se.mu.Lock()
	defer se.mu.Unlock()
	return se.s, se.at
}

// drive follows a route to within radius of its last point with measured
// stick presses: hold the key that goes nearest the next route point, see
// where the character went (the client reports its position when it
// stops), and learn from it, since the stick is camera-relative and the
// camera drifts. After a long sideways press the character faces where it
// went, so the camera-reset trigger puts the camera exactly behind it and
// the next presses are forward ones. A goroutine reads the screen
// meanwhile. It returns "arrived", "enemy close", "hurt" (HP fell with no
// enemy on the radar), "stalled", "lost position", "stopped" or "gave up
// walking".
func (b *bot) drive(ctx context.Context, path [][2]float64, radius float64, limit time.Duration) string {
	if len(path) == 0 {
		return "arrived"
	}
	deadline := time.Now().Add(limit)
	b.calibrate()
	var se *sensor
	if !b.inTown && !b.fighting {
		se = startSensor()
		defer close(se.stop)
	}
	idx := 0
	bestD, bestAt := math.Inf(1), time.Now()
	hp0 := -1.0
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return "stopped"
		}
		// Danger, from the latest screen read.
		if se != nil {
			if s, at := se.latest(); time.Since(at) < time.Second {
				if s.Radar && nearBlip(s) < engageAt && time.Now().After(b.noEngageUntil) {
					return "enemy close"
				}
				if s.HP >= 0 {
					if hp0 >= 0 && hp0-s.HP > 0.1 {
						return "hurt"
					}
					hp0 = math.Max(hp0, s.HP)
				}
			}
		}
		x, z, ok := b.pos()
		if !ok {
			return "lost position"
		}
		// Skip route points already reached; aim at the next.
		for idx < len(path)-1 && math.Hypot(path[idx][0]-x, path[idx][1]-z) < waypointHit {
			idx++
		}
		end := path[len(path)-1]
		if math.Hypot(end[0]-x, end[1]-z) <= radius {
			return "arrived"
		}
		// Progress is measured along the route: the distance left to the
		// end through the remaining points.
		togo := math.Hypot(path[idx][0]-x, path[idx][1]-z)
		for k := idx; k < len(path)-1; k++ {
			togo += math.Hypot(path[k+1][0]-path[k][0], path[k+1][1]-path[k][1])
		}
		want := math.Atan2(path[idx][1]-z, path[idx][0]-x)
		if togo < bestD-10 {
			bestD, bestAt = togo, time.Now()
		} else if time.Since(bestAt) > stallAfter {
			if b.known && b.side != 0 {
				ks := b.best(want)
				b.press(ks[3], 800*time.Millisecond)
				b.press(ks[1+rand.Intn(2)], 800*time.Millisecond)
			}
			return "stalled"
		}
		if !b.known || b.side == 0 {
			b.calibrate()
			continue
		}
		ks := b.best(want)
		// Forward goes straight (the camera follows behind), so it may run
		// up to the next route point; a sideways key curves as the camera
		// swings, so it gets short presses.
		next := math.Hypot(path[idx][0]-x, path[idx][1]-z)
		long := 500.0
		if ks[0] == "KP_8" && math.Abs(angleTo(b.dir("KP_8"), want)) < math.Pi/8 {
			long = 1500
		}
		hold := time.Duration(min(150+next/RunPerMs*0.9, long)) * time.Millisecond
		if dir, _, _, moved := b.press(ks[0], hold); moved {
			b.learn(ks[0], dir)
			if ks[0] != "KP_8" && hold >= 300*time.Millisecond {
				b.cameraBehind(dir)
			}
			continue
		}
		// Blocked: A outside town (a console is often what's in the way;
		// in town A talks to whoever it is), back off, go round.
		if !b.inTown {
			key("z", 90*time.Millisecond)
			time.Sleep(300 * time.Millisecond)
			b.closeText() // A may have opened a capsule
		}
		b.press(ks[2], 300*time.Millisecond)
		if dir, _, _, moved := b.press(ks[1], 500*time.Millisecond); moved {
			b.learn(ks[1], dir)
		}
	}
	if ctx.Err() != nil {
		return "stopped"
	}
	if !b.fighting { // a fight's step is short on purpose
		log.Printf("drive: out of time with %d of %d route points left", len(path)-idx, len(path))
	}
	return "gave up walking"
}

func keyDown(k string) {
	if *noPad {
		return
	}
	c := exec.Command("xdotool", append([]string{"keydown"}, strings.Fields(k)...)...)
	c.Env = append(os.Environ(), "DISPLAY="+*display)
	c.Run()
}

func keyUp(k string) {
	if *noPad {
		return
	}
	c := exec.Command("xdotool", append([]string{"keyup"}, strings.Fields(k)...)...)
	c.Env = append(os.Environ(), "DISPLAY="+*display)
	c.Run()
}
