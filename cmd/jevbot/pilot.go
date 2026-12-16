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
	steerEvery  = 150 * time.Millisecond // how often the pilot re-aims the stick
	senseEvery  = 500 * time.Millisecond // how often it reads the screen (a grab takes about 0.45 s)
	waypointHit = 25.0                   // units: close enough to a route point to aim at the next
	stallAfter  = 8 * time.Second        // no 10-unit progress for this long is a stall
)

// resetCamera presses the Dreamcast's L trigger (RetroArch L2, bound to c
// in scripts/retroarch-bogoma.cfg), which swings the camera behind the
// character. The character faces the way it last moved, so the camera's
// direction is then known exactly rather than estimated.
func (b *bot) resetCamera() {
	if *noPad || !b.moved {
		return
	}
	key("c", 90*time.Millisecond)
	time.Sleep(450 * time.Millisecond) // the swing takes a moment
	b.cam, b.known = b.lastMove, true
}

// walkTo drives straight at one point.
func (b *bot) walkTo(ctx context.Context, tx, tz, radius float64, limit time.Duration) string {
	return b.drive(ctx, [][2]float64{{tx, tz}}, radius, limit)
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

// drive follows a route to within radius of its last point. The stick key
// that goes nearest the aim point is held down, and changed only when a
// different key goes nearer; what the held key actually did is learned on
// the way (the stick is camera-relative and the camera drifts). It
// returns "arrived", "enemy close", "hurt" (HP fell with no enemy on the
// radar), "stalled", "lost position" or "gave up walking".
func (b *bot) drive(ctx context.Context, path [][2]float64, radius float64, limit time.Duration) string {
	if len(path) == 0 {
		return "arrived"
	}
	deadline := time.Now().Add(limit)
	b.calibrate()
	if !b.fighting { // in a fight the half-second swing costs too much
		b.resetCamera()
	}
	var se *sensor
	if !b.inTown && !b.fighting {
		se = startSensor()
		defer close(se.stop)
	}
	held := ""
	release := func() {
		if held != "" {
			keyUp(held)
			held = ""
		}
	}
	defer release()
	px, pz, _ := b.pos()
	idx := 0
	bestD, bestAt := math.Inf(1), time.Now()
	hp0 := -1.0
	tick := time.NewTicker(steerEvery)
	defer tick.Stop()
	for time.Now().Before(deadline) && ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return "stopped"
		case <-tick.C:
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
		// What the held key did since the last tick.
		if held != "" && math.Hypot(x-px, z-pz) > 3 {
			b.learn(held, math.Atan2(z-pz, x-px))
		}
		px, pz = x, z
		// Skip route points already reached; aim at the next.
		for idx < len(path)-1 && math.Hypot(path[idx][0]-x, path[idx][1]-z) < waypointHit {
			idx++
		}
		end := path[len(path)-1]
		left := math.Hypot(end[0]-x, end[1]-z)
		if left <= radius {
			return "arrived"
		}
		// Progress is measured along the route: distance left to the end
		// through the remaining points.
		togo := math.Hypot(path[idx][0]-x, path[idx][1]-z)
		for k := idx; k < len(path)-1; k++ {
			togo += math.Hypot(path[k+1][0]-path[k][0], path[k+1][1]-path[k][1])
		}
		if togo < bestD-10 {
			bestD, bestAt = togo, time.Now()
		} else if time.Since(bestAt) > stallAfter {
			release()
			if b.known && b.side != 0 {
				ks := b.best(math.Atan2(path[idx][1]-z, path[idx][0]-x))
				b.press(ks[3], 800*time.Millisecond)
				b.press(ks[1+rand.Intn(2)], 800*time.Millisecond)
				b.resetCamera()
			}
			return "stalled"
		}
		if !b.known || b.side == 0 {
			release()
			b.calibrate()
			continue
		}
		k := b.best(math.Atan2(path[idx][1]-z, path[idx][0]-x))[0]
		if k != held {
			release()
			keyDown(k)
			held = k
		}
		// Blocked for a moment (no movement while held): a console or a
		// low wall. A outside town, then the stall check takes over.
		if time.Since(bestAt) > 2*time.Second && time.Since(bestAt) < 2*time.Second+steerEvery && !b.inTown {
			release()
			key("z", 90*time.Millisecond)
		}
	}
	if ctx.Err() != nil {
		return "stopped"
	}
	log.Printf("drive: out of time with %d of %d route points left", len(path)-idx, len(path))
	return "gave up walking"
}

func keyDown(k string) {
	if *noPad {
		return
	}
	c := exec.Command("xdotool", "keydown", k)
	c.Env = append(os.Environ(), "DISPLAY="+*display)
	c.Run()
}

func keyUp(k string) {
	if *noPad {
		return
	}
	c := exec.Command("xdotool", "keyup", k)
	c.Env = append(os.Environ(), "DISPLAY="+*display)
	c.Run()
}
