package mapgeo

import (
	"math"
	"testing"
)

// floorQuad is two upward triangles covering x0..x1, z0..z1.
func floorQuad(x0, z0, x1, z1 float32) []Face {
	up := [3]float32{0, 1, 0}
	return []Face{
		{V: [3][3]float32{{x0, 0, z0}, {x1, 0, z0}, {x1, 0, z1}}, Normal: up, Flags: 0x101},
		{V: [3][3]float32{{x0, 0, z0}, {x1, 0, z1}, {x0, 0, z1}}, Normal: up, Flags: 0x101},
	}
}

// wall is a vertical triangle pair along x = x from z0 to z1.
func wall(x, z0, z1 float32, flags uint32) []Face {
	side := [3]float32{1, 0, 0}
	return []Face{
		{V: [3][3]float32{{x, 0, z0}, {x, 50, z0}, {x, 0, z1}}, Normal: side, Flags: flags},
		{V: [3][3]float32{{x, 50, z0}, {x, 50, z1}, {x, 0, z1}}, Normal: side, Flags: flags},
	}
}

func TestNavPathGoesThroughTheGap(t *testing.T) {
	// one 400x400 floor split by a wall at x=0 with a gap at z 150..200
	faces := floorQuad(-200, -200, 200, 200)
	faces = append(faces, wall(0, -200, 150, 0x920)...)
	faces = append(faces, wall(0, 200, 200, 0x920)...)
	faces = append(faces, wall(0, 200, 210, 0x920)...)
	// an invisible barrier across the gap does not block (gates use them)
	faces = append(faces, wall(0, 150, 200, FlagInvisible)...)
	n := BuildNav(faces, NavCell)

	if !n.Walkable(-100, 0) || n.Walkable(0, 0) || n.Walkable(500, 0) {
		t.Fatalf("walkable: floor %v wall %v outside %v", n.Walkable(-100, 0), n.Walkable(0, 0), n.Walkable(500, 0))
	}
	p := n.Path(-100, 0, 100, 0)
	if len(p) < 2 {
		t.Fatalf("path %v: want a detour through the gap", p)
	}
	if last := p[len(p)-1]; last != [2]float64{100, 0} {
		t.Errorf("path ends at %v, want the goal", last)
	}
	through := false
	prev := [2]float64{-100, 0}
	for _, q := range p {
		// every leg must stay on open floor
		for s := 0.0; s <= 1; s += 0.01 {
			x, z := prev[0]+(q[0]-prev[0])*s, prev[1]+(q[1]-prev[1])*s
			if !n.Walkable(x, z) {
				t.Fatalf("leg %v -> %v crosses a wall at (%.0f, %.0f)", prev, q, x, z)
			}
			if math.Abs(x) < NavCell && z > 140 && z < 210 {
				through = true
			}
		}
		prev = q
	}
	if !through {
		t.Errorf("path %v never crosses the gap", p)
	}

	// walking distance goes round through the gap, not 200 straight across
	route := n.Distances(-100, 0)
	if d, ok := route(100, 0); !ok || d < 380 || d > 470 { // 2 x |(100, 175)| = 403 through the gap
		t.Errorf("walking distance across the wall = %.0f, %v; want about 400", d, ok)
	}
	if d, ok := route(-100, 100); !ok || d < 90 || d > 120 {
		t.Errorf("walking distance on the same side = %.0f, %v; want about 100", d, ok)
	}

	// a goal inside a wall snaps to the nearest open floor
	if p := n.Path(-100, 0, 0, -100); len(p) == 0 || !n.Walkable(p[len(p)-1][0], p[len(p)-1][1]) {
		t.Errorf("goal in a wall: %v", p)
	}
	// a goal on another, unconnected floor has no route
	faces = append(faces, floorQuad(600, 600, 700, 700)...)
	n2 := BuildNav(faces, NavCell)
	if p := n2.Path(-100, 0, 650, 650); p != nil {
		t.Errorf("unconnected goal: got %v", p)
	}
	if d, ok := n2.Distances(-100, 0)(650, 650); ok {
		t.Errorf("unconnected goal has a walking distance %.0f", d)
	}
}
