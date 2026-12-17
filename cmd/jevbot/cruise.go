package main

import (
	"context"
	"log"
	"math"
	"time"
)

// cruise drives a route without stopping, the way a car is driven: forward
// held down, a diagonal held to turn, nothing released between. With the
// camera behind the character, forward runs straight (the camera follows a
// running character) and forward plus a sideways key turns it steadily
// toward that side, so the stick needn't be modelled against a drifting
// camera at all, only which side turns which way.
//
// The client reports its position about every 0.6 s while running. Each
// report gives the real heading (where it went since the last one) and
// speed; between reports the position is dead-reckoned. The aim is a point
// a little way along the route ahead (pure pursuit), so corners are cut
// smoothly instead of stopping at each one.
//
// What it can't handle it hands back: a wall in the way ("blocked": no new
// position for a while), or a turn bigger than steering can make, which it
// takes with one measured press and then carries on.

const (
	cruiseTick   = 100 * time.Millisecond
	lookahead    = 45.0                // units along the route ahead to aim at
	straightBand = 15 * math.Pi / 180  // heading error held straight
	sharpTurn    = 100 * math.Pi / 180 // beyond this, a measured press turns instead
	staleAfter   = 3 * time.Second     // no position report while moving: blocked
	sharpTries   = 2                   // sharp-turn presses that don't move: blocked
	// No real progress toward the end (sliding along a wall, say): blocked.
	progressWindow = 3 * time.Second
	progressMin    = 8.0
)

// dead keeps the last reported position, the heading and speed between
// reports, and the turn rate a diagonal gives, learned as it goes.
type dead struct {
	x, z, t0      float64 // last report and when (seconds)
	heading       float64
	speed         float64 // units a second
	haveHeading   bool
	turnRate      float64 // radians a second a held diagonal turns
	turning       float64 // -1, 0, +1: the side being turned toward
	turnSince     float64
	headingAtTurn float64
	// Where the heading was last measured from. Reports can come close
	// together (sliding along a wall), so a heading is taken over the
	// distance since this point, not since the last report.
	ax, az, atT float64
	anchored    bool
}

// reset puts the reckoning at a known position, as after a measured press.
func (d *dead) reset(x, z, t float64) {
	d.x, d.z, d.t0 = x, z, t
	d.ax, d.az, d.atT, d.anchored = x, z, t, true
}

// at is the dead-reckoned position at time t.
func (d *dead) at(t float64) (float64, float64) {
	dt := t - d.t0
	h := d.heading + d.turning*d.turnRate*math.Max(0, t-math.Max(d.t0, d.turnSince))
	return d.x + math.Cos(h)*d.speed*dt, d.z + math.Sin(h)*d.speed*dt
}

func (d *dead) headingAt(t float64) float64 {
	return angleTo(0, d.heading+d.turning*d.turnRate*math.Max(0, t-math.Max(d.t0, d.turnSince)))
}

// report takes a new position from the client.
func (d *dead) report(x, z, t float64) {
	if !d.anchored {
		d.reset(x, z, t)
		return
	}
	dist := math.Hypot(x-d.ax, z-d.az)
	dt := t - d.atT
	if dist > 4 && dt > 0.05 {
		h := math.Atan2(z-d.az, x-d.ax)
		// Learn the turn rate from a report made while turning.
		if d.turning != 0 && d.haveHeading && t-d.turnSince > 0.3 {
			if r := math.Abs(angleTo(d.headingAtTurn, h)) / (t - d.turnSince); r > 0.2 && r < 8 {
				d.turnRate = 0.7*d.turnRate + 0.3*r
			}
		}
		// A report covers only 6 to 8 units, so its heading is rough:
		// blend it into the reckoned one rather than take it outright.
		if d.haveHeading {
			pred := d.headingAt(t)
			h = angleTo(0, pred+0.6*angleTo(pred, h))
		}
		d.heading, d.haveHeading = h, true
		if d.turning != 0 {
			d.turnSince, d.headingAtTurn = t, h // the turn goes on from here
		}
		sp := math.Max(RunPerMs*1000/3, math.Min(dist/dt, RunPerMs*1000*1.6))
		d.speed = 0.6*d.speed + 0.4*sp
		d.ax, d.az, d.atT = x, z, t
	}
	d.x, d.z, d.t0 = x, z, t
}

// pursuit is the point lookahead units along path past the point on it
// nearest (x, z), searching from segment idx on; it returns the point and
// the segment it falls on.
func pursuit(path [][2]float64, idx int, x, z, ahead float64) ([2]float64, int) {
	if idx >= len(path)-1 {
		return path[len(path)-1], len(path) - 1
	}
	// The nearest point on the current segment.
	a, b := path[idx], path[idx+1]
	sx, sz := b[0]-a[0], b[1]-a[1]
	l2 := sx*sx + sz*sz
	u := 0.0
	if l2 > 0 {
		u = math.Max(0, math.Min(1, ((x-a[0])*sx+(z-a[1])*sz)/l2))
	}
	left := ahead
	px, pz := a[0]+u*sx, a[1]+u*sz
	for k := idx; k < len(path)-1; k++ {
		nx, nz := path[k+1][0], path[k+1][1]
		seg := math.Hypot(nx-px, nz-pz)
		if seg >= left {
			f := left / seg
			return [2]float64{px + f*(nx-px), pz + f*(nz-pz)}, k
		}
		left -= seg
		px, pz = nx, nz
	}
	return path[len(path)-1], len(path) - 1
}

// remaining is the distance left along path from (x, z), which is on or
// near segment idx (from path[idx] to path[idx+1]).
func remaining(path [][2]float64, idx int, x, z float64) float64 {
	if idx >= len(path)-1 {
		e := path[len(path)-1]
		return math.Hypot(e[0]-x, e[1]-z)
	}
	r := math.Hypot(path[idx+1][0]-x, path[idx+1][1]-z)
	for k := idx + 1; k < len(path)-1; k++ {
		r += math.Hypot(path[k+1][0]-path[k][0], path[k+1][1]-path[k][1])
	}
	return r
}

// cruise follows path to within radius of its end without stopping.
func (b *bot) cruise(ctx context.Context, path [][2]float64, radius float64, limit time.Duration) string {
	if len(path) == 0 {
		return "arrived"
	}
	b.calibrate()
	start := time.Now()
	now := func() float64 { return time.Since(start).Seconds() }
	deadline := now() + limit.Seconds()
	x0, z0, ok := b.pos()
	if !ok {
		return "lost position"
	}
	d := &dead{x: x0, z: z0, turnRate: 1.5}
	// Face the first aim point and put the camera behind: from here on
	// forward is where the character faces.
	aim, _ := pursuit(path, 0, x0, z0, lookahead)
	if dir, _, _, moved := b.press(b.best(math.Atan2(aim[1]-z0, aim[0]-x0))[0], 350*time.Millisecond); moved {
		b.cameraBehind(dir)
		d.heading, d.haveHeading = dir, true
	}
	x0, z0, _ = b.pos()
	d.report(x0, z0, now())
	d.speed = RunPerMs * 1000

	var se *sensor
	if !b.inTown && !b.fighting {
		se = startSensor()
		defer close(se.stop)
	}
	held := ""
	hold := func(k string) {
		if k == held {
			return
		}
		if held != "" {
			keyUp(held)
		}
		if k != "" {
			keyDown(k)
		}
		held = k
	}
	defer hold("")
	// Which side key turns toward +angle (atan2's positive direction):
	// with the camera behind, the side key goes to cam + side*90 degrees.
	turnKey := func(sign float64) string {
		if sign*b.side > 0 {
			return "KP_8 KP_6"
		}
		return "KP_8 KP_4"
	}
	idx, sharpFails := 0, 0
	lastX, lastZ, lastReport := x0, z0, now()
	// Progress: the real distance left along the route, checked every
	// progressWindow.
	end := path[len(path)-1]
	progX, progZ, progAt := x0, z0, now()
	progLeft := remaining(path, 0, x0, z0)
	hp0 := -1.0
	tick := time.NewTicker(cruiseTick)
	defer tick.Stop()
	for now() < deadline {
		select {
		case <-ctx.Done():
			return "stopped"
		case <-tick.C:
		}
		t := now()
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
		if x, z, ok := b.pos(); ok && (x != lastX || z != lastZ) {
			d.report(x, z, t)
			lastX, lastZ, lastReport = x, z, t
		} else if held != "" && t-lastReport > staleAfter.Seconds() {
			hold("")
			return "blocked"
		}
		if t-progAt >= progressWindow.Seconds() {
			left := remaining(path, idx, lastX, lastZ)
			if progLeft-left < progressMin {
				hold("")
				if *verbose {
					log.Printf("cruise: %.0f units along the route in %.0f s (%.0f,%.0f to %.0f,%.0f): blocked", progLeft-left, t-progAt, progX, progZ, lastX, lastZ)
				}
				return "blocked"
			}
			progX, progZ, progAt, progLeft = lastX, lastZ, t, left
		}
		x, z := d.at(t)
		if math.Hypot(end[0]-x, end[1]-z) <= radius {
			hold("")
			// The reckoning ran ahead of the last report: check.
			time.Sleep(300 * time.Millisecond)
			if rx, rz, ok := b.pos(); ok && math.Hypot(end[0]-rx, end[1]-rz) <= radius*2 {
				return "arrived"
			}
			return "short of the end"
		}
		aim, k := pursuit(path, idx, x, z, lookahead)
		if k > idx && math.Hypot(path[idx+1][0]-x, path[idx+1][1]-z) < lookahead {
			idx = k
		}
		err := angleTo(d.headingAt(t), math.Atan2(aim[1]-z, aim[0]-x))
		switch {
		case math.Abs(err) > sharpTurn:
			// Too sharp to steer round: one measured press toward the aim,
			// the camera behind again, and carry on.
			hold("")
			want := math.Atan2(aim[1]-z, aim[0]-x)
			if dir, _, _, moved := b.press(b.best(want)[0], 300*time.Millisecond); moved {
				b.cameraBehind(dir)
				d.heading = dir
				sharpFails = 0
			} else if sharpFails++; sharpFails >= sharpTries {
				return "blocked"
			}
			if rx, rz, ok := b.pos(); ok {
				d.reset(rx, rz, now())
				lastX, lastZ, lastReport = rx, rz, now()
			}
			progX, progZ, progAt = lastX, lastZ, now()
			progLeft = remaining(path, idx, lastX, lastZ)
			d.turning = 0
		case math.Abs(err) <= straightBand:
			if d.turning != 0 {
				d.heading, d.turning = d.headingAt(t), 0
			}
			hold("KP_8")
		default:
			sign := math.Copysign(1, err)
			if d.turning != sign {
				d.heading, d.turning, d.turnSince, d.headingAtTurn = d.headingAt(t), sign, t, d.headingAt(t)
			}
			hold(turnKey(sign))
		}
		if *verbose && int(t*10)%5 == 0 {
			log.Printf("cruise: at %.0f,%.0f heading %.0f° aim err %.0f° holding %q (turn rate %.0f°/s, speed %.0f)",
				x, z, deg(d.headingAt(t)), deg(err), held, deg(d.turnRate), d.speed)
		}
	}
	return "gave up walking"
}

func deg(a float64) float64 { return a * 180 / math.Pi }

// follow drives a route the chosen way (-steer): cruising, and when that
// is blocked or ends short, measured presses for the rest of the time.
func (b *bot) follow(ctx context.Context, path [][2]float64, radius float64, limit time.Duration) string {
	if !b.fighting {
		b.closeText()
	}
	if *steer != "cruise" || b.fighting { // a fight's steps are short: measured presses
		return b.drive(ctx, path, radius, limit)
	}
	start := time.Now()
	r := b.cruise(ctx, path, radius, limit)
	if r != "blocked" && r != "short of the end" {
		return r
	}
	if r == "blocked" && b.closeText() { // the blocker was a text box
		r = b.cruise(ctx, path, radius, limit-time.Since(start))
		if r != "blocked" && r != "short of the end" {
			return r
		}
	}
	if *verbose {
		log.Printf("cruise: %s; measured presses for the rest", r)
	}
	return b.drive(ctx, path, radius, limit-time.Since(start))
}
