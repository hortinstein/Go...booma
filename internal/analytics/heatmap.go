// Package analytics answers questions across every recorded game: where
// players walk, fight and die on each floor plan (heatmaps and routes), and
// a small query language over the games' events, players and packets.
//
// Everything here works on games rebuilt from their recordings
// (internal/history), so it covers past games as well as running ones, and
// survives restarts.
package analytics

import (
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	"bogoma/internal/history"
	"bogoma/internal/mapgeo"
	"bogoma/internal/protocol"
)

// Cell is the heatmap's grid size in world units: a little under a
// character's width, so packs of enemies and doorways stay distinct.
const Cell = 20.0

// Layers are the heatmap layers, in the order the dashboard offers them.
var Layers = []string{"walk", "kill", "hit", "death", "drop"}

// HeatMap is one floor plan's activity across games.
type HeatMap struct {
	Key     string           `json:"key"` // data/maps key (area-layout), or "floor N" when unknown
	Floor   int              `json:"floor"`
	Area    string           `json:"area"`
	Cell    float64          `json:"cell"`
	Games   int              `json:"games"`
	Players []string         `json:"players"`
	Seconds float64          `json:"seconds"` // player-seconds spent here
	Layers  map[string][]Bin `json:"layers"`
	Max     map[string]int   `json:"max"`
	Routes  []Route          `json:"routes"`
}

// Bin is one grid cell: its centre and count. It marshals as [x, z, n].
type Bin struct {
	X, Z float64
	N    int
}

func (b Bin) MarshalJSON() ([]byte, error) { return json.Marshal([3]float64{b.X, b.Z, float64(b.N)}) }

// Route is one walked path, thinned for drawing.
type Route struct {
	File   string       `json:"file"`
	Player string       `json:"player"`
	Start  time.Time    `json:"start"`
	Points [][2]float32 `json:"points"`
}

// Options narrow what goes into the heatmaps.
type Options struct {
	Bots   bool      // include mock clients and server bots
	Since  time.Time // only games started after this
	Player string    // only this player (case-insensitive)
}

const (
	maxRoutes      = 60  // per floor plan, newest kept
	maxRoutePoints = 160 // per route
	minRoutePoints = 8
)

type grid map[[2]int32]int

func (g grid) add(x, z float32) {
	g[[2]int32{int32(math.Floor(float64(x) / Cell)), int32(math.Floor(float64(z) / Cell))}]++
}

// Heatmaps builds one HeatMap per floor plan seen in hs, the busiest first.
func Heatmaps(hs []*history.History, o Options) []*HeatMap {
	type acc struct {
		hm      *HeatMap
		grids   map[string]grid
		players map[string]bool
		games   map[string]bool
	}
	maps := map[string]*acc{}
	get := func(key string, floor int, area string) *acc {
		a := maps[key]
		if a == nil {
			a = &acc{hm: &HeatMap{Key: key, Floor: floor, Area: area, Cell: Cell}, grids: map[string]grid{},
				players: map[string]bool{}, games: map[string]bool{}}
			for _, l := range Layers {
				a.grids[l] = grid{}
			}
			maps[key] = a
		}
		return a
	}
	for _, h := range hs {
		if h == nil || (!o.Since.IsZero() && h.Start.Before(o.Since)) {
			continue
		}
		players := map[int]*history.Player{}
		for _, p := range h.Players {
			players[p.Session] = p
		}
		keep := func(s int) (*history.Player, bool) {
			p := players[s]
			if p == nil {
				return nil, o.Player == "" && o.Bots
			}
			if p.Bot && !o.Bots {
				return p, false
			}
			return p, o.Player == "" || strings.EqualFold(p.Name, o.Player)
		}
		// Each floor's plan follows from the layout the game picked for it.
		at := func(floor int) *acc {
			if h.Room == nil || floor < 0 || floor >= len(mapgeo.Areas) {
				return nil
			}
			a := get(mapgeo.Key(mapgeo.Areas[floor].ID, int(h.Room.Variations[floor][0])), floor, protocol.FloorName(floor))
			a.games[h.File] = true
			return a
		}
		for _, f := range h.Floors {
			if a := at(f.Floor); a != nil {
				a.hm.Seconds += f.Seconds
			}
		}
		for _, path := range h.Paths {
			p, ok := keep(path.Session)
			a := at(path.Floor)
			if !ok || a == nil {
				continue
			}
			if p != nil {
				a.players[p.Name] = true
			}
			for _, pt := range path.Points {
				a.grids["walk"].add(pt[1], pt[2])
			}
			if len(path.Points) >= minRoutePoints {
				r := Route{File: h.File, Start: h.Start.Add(time.Duration(path.Points[0][0] * float32(time.Second)))}
				if p != nil {
					r.Player = p.Name
				}
				step := max(1, (len(path.Points)+maxRoutePoints-1)/maxRoutePoints)
				for i := 0; i < len(path.Points); i += step {
					r.Points = append(r.Points, [2]float32{path.Points[i][1], path.Points[i][2]})
				}
				a.hm.Routes = append(a.hm.Routes, r)
			}
		}
		for _, e := range h.Events {
			layer := e.Kind
			if layer != "kill" && layer != "hit" && layer != "death" || !e.Pos {
				continue
			}
			if _, ok := keep(e.Session); !ok {
				continue
			}
			if a := at(e.Floor); a != nil {
				a.grids[layer].add(e.X, e.Z)
			}
		}
		if o.Player == "" {
			for _, d := range h.Drops {
				if a := at(d.Floor); a != nil && (d.X != 0 || d.Z != 0) {
					a.grids["drop"].add(d.X, d.Z)
				}
			}
		}
	}
	out := make([]*HeatMap, 0, len(maps))
	for _, a := range maps {
		hm := a.hm
		hm.Games = len(a.games)
		hm.Layers, hm.Max = map[string][]Bin{}, map[string]int{}
		for l, g := range a.grids {
			bins := make([]Bin, 0, len(g))
			for k, n := range g {
				bins = append(bins, Bin{X: (float64(k[0]) + 0.5) * Cell, Z: (float64(k[1]) + 0.5) * Cell, N: n})
				hm.Max[l] = max(hm.Max[l], n)
			}
			sort.Slice(bins, func(i, j int) bool { // stable output
				if bins[i].X != bins[j].X {
					return bins[i].X < bins[j].X
				}
				return bins[i].Z < bins[j].Z
			})
			hm.Layers[l] = bins
		}
		for p := range a.players {
			hm.Players = append(hm.Players, p)
		}
		sort.Strings(hm.Players)
		sort.Slice(hm.Routes, func(i, j int) bool { return hm.Routes[i].Start.After(hm.Routes[j].Start) })
		if len(hm.Routes) > maxRoutes {
			hm.Routes = hm.Routes[:maxRoutes]
		}
		if hm.Players == nil {
			hm.Players = []string{}
		}
		if hm.Routes == nil {
			hm.Routes = []Route{}
		}
		out = append(out, hm)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Seconds != out[j].Seconds {
			return out[i].Seconds > out[j].Seconds
		}
		return out[i].Key < out[j].Key
	})
	return out
}
