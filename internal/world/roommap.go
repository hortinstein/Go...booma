package world

import (
	"fmt"
	"math"
	"sort"
	"time"

	"bogoma/internal/protocol"
)

// Match maps: for every room, BoGoma remembers where its players have been
// on each floor and where combat happened, so the dashboard can draw a
// top-down plot of the match.
//
// Positions come from the movement subcommands (6x20, 6x3E, 6x3F, 6x40,
// 6x42), which carry absolute world coordinates (x, z on the ground plane).
// BoGoma has no map geometry, so the walked trails are what sketch the
// areas. Quest .dat spawn positions are relative to map sections and can't
// be placed without the game's map files, so enemies are listed, not drawn.

// TrackPoint is one position sample. T is milliseconds since the room was
// created; N is the room's sample sequence number, the cursor for
// incremental fetches (?since=N).
type TrackPoint struct {
	N       int64   `json:"n"`
	Session int     `json:"s"`
	X       float32 `json:"x"`
	Z       float32 `json:"z"`
	T       int64   `json:"t"`
}

// MapEvent is a combat event placed where it happened: at the attacker for
// damage and kills, at the victim for hits, deaths and revives.
type MapEvent struct {
	N       int64   `json:"n"`
	Kind    string  `json:"kind"`
	Session int     `json:"s"`
	Player  string  `json:"player"`
	X       float32 `json:"x"`
	Z       float32 `json:"z"`
	Amount  int     `json:"amount,omitempty"`
	Enemy   int     `json:"enemy,omitempty"`
	T       int64   `json:"t"`
}

type floorTrack struct {
	points []TrackPoint
	events []MapEvent
	last   map[int]TrackPoint // newest sample per session, for thinning
}

const (
	maxTrackPoints = 4000 // per floor
	maxMapEvents   = 600  // per floor
	trackMinMove   = 4.0  // world units: closer samples are dropped...
	trackMaxGap    = 2000 // ...unless this many ms have passed
)

func (r *Room) floorTrack(floor int) *floorTrack {
	if r.tracks == nil {
		r.tracks = map[int]*floorTrack{}
	}
	ft := r.tracks[floor]
	if ft == nil {
		ft = &floorTrack{last: map[int]TrackPoint{}}
		r.tracks[floor] = ft
	}
	return ft
}

func (r *Room) clock() int64 { return time.Since(r.Created).Milliseconds() }

// recordTrackLocked samples p's position into its room. Caller holds w.mu.
func (w *World) recordTrackLocked(p *Player) {
	r := p.room
	if r == nil {
		return
	}
	if r.names == nil {
		r.names = map[int]string{}
	}
	r.names[p.SessionID] = p.Name()
	ft := r.floorTrack(p.Floor)
	pt := TrackPoint{Session: p.SessionID, X: p.X, Z: p.Z, T: r.clock()}
	if last, ok := ft.last[p.SessionID]; ok {
		d := math.Hypot(float64(pt.X-last.X), float64(pt.Z-last.Z))
		if d < trackMinMove && (d == 0 || pt.T-last.T < trackMaxGap) {
			return
		}
	}
	r.seq++
	pt.N = r.seq
	ft.last[p.SessionID] = pt
	ft.points = append(ft.points, pt)
	if len(ft.points) > maxTrackPoints {
		ft.points = append([]TrackPoint(nil), ft.points[len(ft.points)-maxTrackPoints*3/4:]...)
	}
}

// recordMapEventLocked places a combat event at p's position. Caller holds w.mu.
func (w *World) recordMapEventLocked(p *Player, e CombatEvent) {
	r := p.room
	if r == nil {
		return
	}
	if r.names == nil {
		r.names = map[int]string{}
	}
	r.names[p.SessionID] = p.Name()
	ft := r.floorTrack(p.Floor)
	r.seq++
	ft.events = append(ft.events, MapEvent{N: r.seq, Kind: e.Kind, Session: p.SessionID, Player: p.Name(), X: p.X, Z: p.Z,
		Amount: e.Amount, Enemy: e.Enemy, T: r.clock()})
	if len(ft.events) > maxMapEvents {
		ft.events = append([]MapEvent(nil), ft.events[len(ft.events)-maxMapEvents*3/4:]...)
	}
}

// RoomDetail is everything the match view shows about one room.
type RoomDetail struct {
	ID         uint32         `json:"id"`
	Kind       RoomKind       `json:"kind"`
	Label      string         `json:"label"`
	Name       string         `json:"name"`
	Ship       int            `json:"ship"`
	Block      int            `json:"block"`
	Number     int            `json:"number,omitempty"`
	Difficulty string         `json:"difficulty,omitempty"`
	SectionID  string         `json:"section_id,omitempty"`
	Seed       string         `json:"seed,omitempty"`
	Locked     bool           `json:"locked"`
	Quest      string         `json:"quest,omitempty"`
	Leader     int            `json:"leader"`
	Created    time.Time      `json:"created"`
	Age        string         `json:"age"`
	Clock      int64          `json:"clock"` // newest sample number: pass back as ?since=
	Members    []MemberDetail `json:"members"`
	Names      map[int]string `json:"names"` // every session that has been in the room
	Totals     Combat         `json:"totals"`
	Enemies    []EnemyState   `json:"enemies"`
	Floors     []FloorMap     `json:"floors"`
	Layouts    []FloorLayout  `json:"layouts,omitempty"` // games only
	// SwitchFlags are the switch flags set on each floor (games only), as
	// the clients reported them: what doors and fences are open.
	SwitchFlags map[int][]int `json:"switch_flags,omitempty"`
}

// MemberDetail is one player in the room.
type MemberDetail struct {
	Session   int        `json:"session"`
	ClientID  int        `json:"client_id"`
	Name      string     `json:"name"`
	Class     string     `json:"class"`
	Level     uint32     `json:"level"`
	SectionID string     `json:"section_id"`
	HP        *int       `json:"current_hp"`
	Floor     int        `json:"floor"`
	FloorName string     `json:"floor_name"`
	Position  [3]float32 `json:"position"`
	Combat    Combat     `json:"combat"`
	Leader    bool       `json:"leader"`
	Bot       bool       `json:"bot"`
}

// EnemyState is what the room's 6x0A reports say about one enemy.
type EnemyState struct {
	Index  int    `json:"index"`
	Name   string `json:"name,omitempty"` // from the disc's enemy lists
	Damage int    `json:"damage"`
	Dead   bool   `json:"dead"`
}

// FloorMap holds the samples and events on one floor newer than ?since.
type FloorMap struct {
	Floor  int          `json:"floor"`
	Name   string       `json:"name"`
	Points []TrackPoint `json:"points"`
	Events []MapEvent   `json:"events"`
}

// RoomDetail returns room id with map data newer than sample number since
// (0 for everything).
func (w *World) RoomDetail(id uint32, since int64) (RoomDetail, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	r, ok := w.rooms[id]
	if !ok {
		return RoomDetail{}, false
	}
	d := RoomDetail{ID: r.ID, Kind: r.Kind, Label: r.Label(), Name: r.Name, Ship: r.Ship, Block: r.Block, Number: r.Number,
		Locked: r.Password != "", Quest: r.QuestID, Leader: r.Leader, Created: r.Created,
		Age: time.Since(r.Created).Round(time.Second).String(), Clock: r.seq, Names: map[int]string{}}
	if r.Kind == KindGame {
		if int(r.Difficulty) < len(difficultyNames) {
			d.Difficulty = difficultyNames[r.Difficulty]
		}
		d.SectionID = sectionName(r.SectionID)
		d.Seed = fmt.Sprintf("%08X", r.Seed)
		d.Layouts = r.floorLayouts()
	}
	for sid, n := range r.names {
		d.Names[sid] = n
	}
	for _, m := range r.Members() {
		md := MemberDetail{Session: m.SessionID, ClientID: m.ClientID, Name: m.Name(), Floor: m.Floor, FloorName: protocol.FloorName(m.Floor),
			Position: [3]float32{m.X, m.Y, m.Z}, Combat: m.Combat, Leader: m.ClientID == r.Leader, Bot: m.Bot}
		if m.HasChar {
			md.Class, md.Level, md.SectionID = m.Char.ClassName(), m.Char.Level, m.Char.SectionIDName()
		}
		if m.HPKnown {
			hp := m.CurrentHP
			md.HP = &hp
		}
		d.Names[m.SessionID] = m.Name()
		d.Totals = addCombat(d.Totals, m.Combat)
		d.Members = append(d.Members, md)
	}
	for idx, dmg := range r.enemyDamage {
		d.Enemies = append(d.Enemies, EnemyState{Index: int(idx), Name: w.enemyNameLocked(r, int(idx)), Damage: dmg, Dead: r.enemyDead[idx]})
	}
	sort.Slice(d.Enemies, func(i, j int) bool { return d.Enemies[i].Index < d.Enemies[j].Index })
	for floor, fs := range r.switchFlags {
		if d.SwitchFlags == nil {
			d.SwitchFlags = map[int][]int{}
		}
		for f := range fs {
			d.SwitchFlags[floor] = append(d.SwitchFlags[floor], f)
		}
		sort.Ints(d.SwitchFlags[floor])
	}
	for floor, ft := range r.tracks {
		fm := FloorMap{Floor: floor, Name: protocol.FloorName(floor), Points: []TrackPoint{}, Events: []MapEvent{}}
		for _, p := range ft.points {
			if p.N > since {
				fm.Points = append(fm.Points, p)
			}
		}
		for _, e := range ft.events {
			if e.N > since {
				fm.Events = append(fm.Events, e)
			}
		}
		d.Floors = append(d.Floors, fm)
	}
	sort.Slice(d.Floors, func(i, j int) bool { return d.Floors[i].Floor < d.Floors[j].Floor })
	return d, true
}
