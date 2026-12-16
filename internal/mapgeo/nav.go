package mapgeo

import (
	"container/heap"
	"math"
)

// Nav is a top-down walkability grid built from a collision mesh, so a bot
// can route around walls instead of walking straight into them. Cell (i, j)
// covers x in [X0+i*Cell, X0+(i+1)*Cell) and z likewise from Z0; Walk holds
// one byte per cell, row by row (1 = floor with no wall through it).
//
// It is flat: on a floor with a bridge over a path both levels merge. The
// Episode 1 fields this is used on are close enough to flat for that.
type Nav struct {
	X0   float64 `json:"x0"`
	Z0   float64 `json:"z0"`
	Cell float64 `json:"cell"`
	W    int     `json:"w"`
	H    int     `json:"h"`
	Walk []byte  `json:"walk"` // JSON: base64
}

// NavCell is the grid size BuildNav is normally called with: about half a
// character's width, small enough for doorways.
const NavCell = 8

// BuildNav marks every cell whose centre lies on an upward-facing floor
// triangle, then clears every cell a wall or invisible barrier passes
// through.
func BuildNav(faces []Face, cell float64) *Nav {
	b := robustBox(filter(faces, func(f Face) bool { return finite(f.V[0][0]) && finite(f.V[0][2]) }),
		func(f Face) [2]float64 { return [2]float64{float64(f.V[0][0]), float64(f.V[0][2])} })
	n := &Nav{X0: math.Floor(b.X0/cell)*cell - 4*cell, Z0: math.Floor(b.Z0/cell)*cell - 4*cell, Cell: cell}
	n.W = int((b.X1-n.X0)/cell) + 8
	n.H = int((b.Z1-n.Z0)/cell) + 8
	if n.W <= 0 || n.H <= 0 || n.W*n.H > 4<<20 {
		return &Nav{Cell: cell}
	}
	n.Walk = make([]byte, n.W*n.H)
	floor := func(f Face) bool {
		return f.Flags&FlagInvisible == 0 && f.Normal[1] > 0.5
	}
	for _, f := range faces {
		if floor(f) {
			n.fillTriangle(f)
		}
	}
	for _, f := range faces {
		if f.Flags&FlagWall != 0 && math.Abs(float64(f.Normal[1])) < 0.7 {
			for e := 0; e < 3; e++ {
				a, c := f.V[e], f.V[(e+1)%3]
				n.line(float64(a[0]), float64(a[2]), float64(c[0]), float64(c[2]))
			}
		}
	}
	return n
}

func (n *Nav) fillTriangle(f Face) {
	x := [3]float64{float64(f.V[0][0]), float64(f.V[1][0]), float64(f.V[2][0])}
	z := [3]float64{float64(f.V[0][2]), float64(f.V[1][2]), float64(f.V[2][2])}
	i0, j0 := n.cellOf(math.Min(x[0], math.Min(x[1], x[2])), math.Min(z[0], math.Min(z[1], z[2])))
	i1, j1 := n.cellOf(math.Max(x[0], math.Max(x[1], x[2])), math.Max(z[0], math.Max(z[1], z[2])))
	cross := func(ax, az, bx, bz, px, pz float64) float64 { return (bx-ax)*(pz-az) - (bz-az)*(px-ax) }
	for j := max(j0, 0); j <= min(j1, n.H-1); j++ {
		for i := max(i0, 0); i <= min(i1, n.W-1); i++ {
			px, pz := n.centre(i, j)
			d0 := cross(x[0], z[0], x[1], z[1], px, pz)
			d1 := cross(x[1], z[1], x[2], z[2], px, pz)
			d2 := cross(x[2], z[2], x[0], z[0], px, pz)
			if (d0 >= 0 && d1 >= 0 && d2 >= 0) || (d0 <= 0 && d1 <= 0 && d2 <= 0) {
				n.Walk[j*n.W+i] = 1
			}
		}
	}
}

// line clears every cell the segment passes through.
func (n *Nav) line(ax, az, bx, bz float64) {
	steps := int(math.Hypot(bx-ax, bz-az)/(n.Cell/3)) + 1
	if steps > 10000 {
		return
	}
	for s := 0; s <= steps; s++ {
		t := float64(s) / float64(steps)
		if i, j := n.cellOf(ax+(bx-ax)*t, az+(bz-az)*t); n.in(i, j) {
			n.Walk[j*n.W+i] = 0
		}
	}
}

func (n *Nav) cellOf(x, z float64) (int, int) {
	return int(math.Floor((x - n.X0) / n.Cell)), int(math.Floor((z - n.Z0) / n.Cell))
}

func (n *Nav) centre(i, j int) (float64, float64) {
	return n.X0 + (float64(i)+0.5)*n.Cell, n.Z0 + (float64(j)+0.5)*n.Cell
}

func (n *Nav) in(i, j int) bool { return i >= 0 && j >= 0 && i < n.W && j < n.H }

// Block returns a copy with every cell within radius of each point closed:
// locked doors, which the collision mesh doesn't have.
func (n *Nav) Block(points [][2]float64, radius float64) *Nav {
	c := *n
	c.Walk = append([]byte(nil), n.Walk...)
	r := int(radius/n.Cell) + 1
	for _, p := range points {
		ci, cj := n.cellOf(p[0], p[1])
		for dj := -r; dj <= r; dj++ {
			for di := -r; di <= r; di++ {
				i, j := ci+di, cj+dj
				if !n.in(i, j) {
					continue
				}
				if x, z := n.centre(i, j); math.Hypot(x-p[0], z-p[1]) <= radius {
					c.Walk[j*n.W+i] = 0
				}
			}
		}
	}
	return &c
}

// Walkable reports whether the world point (x, z) is on open floor.
func (n *Nav) Walkable(x, z float64) bool {
	i, j := n.cellOf(x, z)
	return n.in(i, j) && n.Walk[j*n.W+i] == 1
}

// nearest finds the closest walkable cell to (i, j), searching out to r cells.
func (n *Nav) nearest(i, j, r int) (int, int, bool) {
	if n.in(i, j) && n.Walk[j*n.W+i] == 1 {
		return i, j, true
	}
	for d := 1; d <= r; d++ {
		best, bi, bj := math.MaxFloat64, 0, 0
		for dj := -d; dj <= d; dj++ {
			for di := -d; di <= d; di++ {
				if max(abs(di), abs(dj)) != d {
					continue
				}
				if x, y := i+di, j+dj; n.in(x, y) && n.Walk[y*n.W+x] == 1 {
					if h := math.Hypot(float64(di), float64(dj)); h < best {
						best, bi, bj = h, x, y
					}
				}
			}
		}
		if best < math.MaxFloat64 {
			return bi, bj, true
		}
	}
	return 0, 0, false
}

// seeds are the open cells a search starts from: every one within about
// 32 units of the character, at its straight-line distance. Starting from
// one cell fails when the character stands where wall slivers cut the grid
// into pockets (a doorway's frame did this on Forest 1); further out, the
// nearest open cell within 48 units.
func (n *Nav) seeds(x, z float64) map[int]float64 {
	ci, cj := n.cellOf(x, z)
	out := map[int]float64{}
	for dj := -4; dj <= 4; dj++ {
		for di := -4; di <= 4; di++ {
			i, j := ci+di, cj+dj
			if !n.in(i, j) || n.Walk[j*n.W+i] == 0 {
				continue
			}
			cx, cz := n.centre(i, j)
			if d := math.Hypot(cx-x, cz-z); d <= 4*n.Cell {
				out[j*n.W+i] = d
			}
		}
	}
	if len(out) == 0 {
		if i, j, ok := n.nearest(ci, cj, 6); ok {
			cx, cz := n.centre(i, j)
			out[j*n.W+i] = math.Hypot(cx-x, cz-z)
		}
	}
	return out
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// Path finds a walkable route from (fx, fz) to (tx, tz) and returns its
// corners in world coordinates, ending at the goal (or the walkable point
// nearest it). Each leg is a straight walk with no wall across it. Nil
// means no route.
func (n *Nav) Path(fx, fz, tx, tz float64) [][2]float64 {
	if len(n.Walk) == 0 {
		return nil
	}
	gi, gj := n.cellOf(tx, tz)
	gi, gj, ok := n.nearest(gi, gj, 12)
	seeds := n.seeds(fx, fz)
	if !ok || len(seeds) == 0 {
		return nil
	}
	goal := gj*n.W + gi
	came := map[int]int{}
	cost := map[int]float64{}
	h := func(c int) float64 { return math.Hypot(float64(c%n.W-gi), float64(c/n.W-gj)) }
	open := &pq{}
	for c, d := range seeds {
		came[c], cost[c] = -1, d/n.Cell
		heap.Push(open, node{c, d/n.Cell + h(c)})
	}
	for open.Len() > 0 {
		cur := heap.Pop(open).(node).cell
		if cur == goal {
			break
		}
		ci, cj := cur%n.W, cur/n.W
		for dj := -1; dj <= 1; dj++ {
			for di := -1; di <= 1; di++ {
				x, y := ci+di, cj+dj
				if (di == 0 && dj == 0) || !n.in(x, y) || n.Walk[y*n.W+x] == 0 {
					continue
				}
				// no corner cutting: both orthogonal neighbours must be open
				if di != 0 && dj != 0 && (n.Walk[cj*n.W+x] == 0 || n.Walk[y*n.W+ci] == 0) {
					continue
				}
				nb := y*n.W + x
				c := cost[cur] + math.Hypot(float64(di), float64(dj)) + n.wallPenalty(x, y)
				if old, seen := cost[nb]; !seen || c < old {
					cost[nb], came[nb] = c, cur
					heap.Push(open, node{nb, c + h(nb)})
				}
			}
		}
	}
	if _, ok := came[goal]; !ok {
		return nil
	}
	var cells []int
	for c := goal; c != -1; c = came[c] {
		cells = append(cells, c)
	}
	for a, b := 0, len(cells)-1; a < b; a, b = a+1, b-1 {
		cells[a], cells[b] = cells[b], cells[a]
	}
	// string pulling: keep only the corners a straight walk can't skip
	var out [][2]float64
	anchor := 0
	for k := 2; k < len(cells); k++ {
		if !n.clear(cells[anchor], cells[k]) {
			anchor = k - 1
			x, z := n.centre(cells[anchor]%n.W, cells[anchor]/n.W)
			out = append(out, [2]float64{x, z})
		}
	}
	x, z := n.centre(gi, gj)
	if n.Walkable(tx, tz) {
		x, z = tx, tz
	}
	return append(out, [2]float64{x, z})
}

// Distances walks the grid outward from (fx, fz) once and returns a lookup
// of walking distance (world units, around walls) to any point; ok is false
// for a point no route reaches. A point just off the floor (an enemy placed
// against a wall) takes its nearest open cell's distance.
func (n *Nav) Distances(fx, fz float64) func(x, z float64) (float64, bool) {
	none := func(float64, float64) (float64, bool) { return 0, false }
	if len(n.Walk) == 0 {
		return none
	}
	seeds := n.seeds(fx, fz)
	if len(seeds) == 0 {
		return none
	}
	d := make([]float64, len(n.Walk))
	for i := range d {
		d[i] = -1
	}
	open := &pq{}
	for c, sd := range seeds {
		d[c] = sd
		heap.Push(open, node{c, sd})
	}
	for open.Len() > 0 {
		cur := heap.Pop(open).(node)
		if cur.f > d[cur.cell] {
			continue
		}
		ci, cj := cur.cell%n.W, cur.cell/n.W
		for dj := -1; dj <= 1; dj++ {
			for di := -1; di <= 1; di++ {
				x, y := ci+di, cj+dj
				if (di == 0 && dj == 0) || !n.in(x, y) || n.Walk[y*n.W+x] == 0 {
					continue
				}
				if di != 0 && dj != 0 && (n.Walk[cj*n.W+x] == 0 || n.Walk[y*n.W+ci] == 0) {
					continue
				}
				nb := y*n.W + x
				c := cur.f + math.Hypot(float64(di), float64(dj))*n.Cell
				if d[nb] < 0 || c < d[nb] {
					d[nb] = c
					heap.Push(open, node{nb, c})
				}
			}
		}
	}
	return func(x, z float64) (float64, bool) {
		i, j := n.cellOf(x, z)
		i, j, ok := n.nearest(i, j, 4)
		if !ok || d[j*n.W+i] < 0 {
			return 0, false
		}
		return d[j*n.W+i], true
	}
}

// wallPenalty keeps routes off the walls, where a character snags.
func (n *Nav) wallPenalty(i, j int) float64 {
	p := 0.0
	for dj := -1; dj <= 1; dj++ {
		for di := -1; di <= 1; di++ {
			if x, y := i+di, j+dj; !n.in(x, y) || n.Walk[y*n.W+x] == 0 {
				p += 0.5
			}
		}
	}
	return p
}

// clear reports whether the straight line between two cell centres, widened
// by a cell to each side, stays on open floor.
func (n *Nav) clear(a, b int) bool {
	ax, az := n.centre(a%n.W, a/n.W)
	bx, bz := n.centre(b%n.W, b/n.W)
	d := math.Hypot(bx-ax, bz-az)
	if d == 0 {
		return true
	}
	px, pz := -(bz-az)/d*n.Cell*0.6, (bx-ax)/d*n.Cell*0.6
	steps := int(d/(n.Cell/3)) + 1
	for s := 0; s <= steps; s++ {
		t := float64(s) / float64(steps)
		x, z := ax+(bx-ax)*t, az+(bz-az)*t
		if !n.Walkable(x, z) || !n.Walkable(x+px, z+pz) || !n.Walkable(x-px, z-pz) {
			return false
		}
	}
	return true
}

type node struct {
	cell int
	f    float64
}

type pq []node

func (q pq) Len() int           { return len(q) }
func (q pq) Less(a, b int) bool { return q[a].f < q[b].f }
func (q pq) Swap(a, b int)      { q[a], q[b] = q[b], q[a] }
func (q *pq) Push(x any)        { *q = append(*q, x.(node)) }
func (q *pq) Pop() any          { o := *q; v := o[len(o)-1]; *q = o[:len(o)-1]; return v }
