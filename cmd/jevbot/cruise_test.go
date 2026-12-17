package main

import (
	"math"
	"testing"
)

func TestPursuit(t *testing.T) {
	path := [][2]float64{{0, 0}, {100, 0}, {100, 100}}
	// On the first leg, 45 ahead.
	p, k := pursuit(path, 0, 10, 5, 45)
	if k != 0 || math.Abs(p[0]-55) > 1e-9 || p[1] != 0 {
		t.Errorf("first leg: %v %d", p, k)
	}
	// Near the corner the aim wraps round it onto the second leg.
	p, k = pursuit(path, 0, 80, 0, 45)
	if k != 1 || p[0] != 100 || math.Abs(p[1]-25) > 1e-9 {
		t.Errorf("corner: %v %d", p, k)
	}
	// Past the end: the end.
	if p, _ := pursuit(path, 1, 100, 90, 45); p != path[2] {
		t.Errorf("end: %v", p)
	}
}

func TestDeadReckoning(t *testing.T) {
	d := &dead{x: 0, z: 0, t0: 0, turnRate: 1, speed: 14}
	d.report(7, 0, 0.5) // running along +x at 14 a second
	if !d.haveHeading || d.heading != 0 || math.Abs(d.speed-14) > 1e-9 {
		t.Fatalf("%+v", d)
	}
	if x, z := d.at(1.0); math.Abs(x-14) > 1e-9 || z != 0 {
		t.Errorf("reckoned %v,%v", x, z)
	}
	// A rough report off to one side moves the heading only part way.
	d.report(14, 7, 1.0)
	if d.heading <= 0 || d.heading >= math.Pi/4 {
		t.Errorf("heading %v: want between 0 and 45 degrees", d.heading)
	}
	// Turning toward +z: the heading grows with the turn rate.
	d.heading, d.turning, d.turnSince, d.t0 = 0, 1, 1.0, 1.0
	if h := d.headingAt(1.5); math.Abs(h-0.5) > 1e-9 {
		t.Errorf("heading while turning %v", h)
	}
	// A report while turning teaches the real rate (faster than 1 rad/s).
	d.headingAtTurn = 0
	d.report(14+7*math.Cos(0.8), 7+7*math.Sin(0.8), 1.5)
	if d.turnRate <= 1 {
		t.Errorf("turn rate not learned: %v", d.turnRate)
	}
}
