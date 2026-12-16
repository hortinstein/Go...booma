package dashboard

// The Jev context harness's server side (internal/jev, cmd/jevbot):
//
//	GET  /api/jev/{session}       what Jev would be asked about this character now
//	POST /api/jev/decisions       record a decision (with an optional screenshot)
//	GET  /api/jev/decisions       recent decisions and running totals
//	GET  /api/jev/shots/{file}    a decision's screenshot

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bogoma/internal/gamedata"
	"bogoma/internal/jev"
	"bogoma/internal/mapgeo"
	"bogoma/internal/quest"
	"bogoma/internal/world"
)

const jevKeep = 2000 // fights are decided a step at a time: a fight can be a hundred decisions

type jevState struct {
	sections atomic.Pointer[map[string][]mapgeo.Section]
	navs     sync.Map // layout key -> *mapgeo.Nav

	mu        sync.Mutex
	decisions []jev.Decision
	last      map[int]*jev.Decision   // by session
	floors    map[int]floorSince      // by session
	opened    map[uint32]map[int]bool // room -> switch flags set by a console jevbot used
	maxHP     map[int]int             // by session: the highest HP reported
	totals    jevTotals
	load      sync.Once // the flight record read back after a restart
}

type floorSince struct {
	floor string
	since time.Time
}

type jevTotals struct {
	Decisions int            `json:"decisions"`
	Asked     int            `json:"asked"` // decisions that called Jev (or the stand-in)
	Tokens    int            `json:"tokens"`
	CostUSD   float64        `json:"cost_usd"`
	By        map[string]int `json:"by"`
	First     time.Time      `json:"first"`
	Last      time.Time      `json:"last"`
}

func (d *Dashboard) jevSections() map[string][]mapgeo.Section {
	if s := d.jev.sections.Load(); s != nil {
		return *s
	}
	if d.dataDir == "" {
		return nil
	}
	s, err := gamedata.LoadSections(d.dataDir)
	if err != nil {
		return nil
	}
	d.jev.sections.Store(&s)
	return s
}

// GET /api/jev/path/{session}?x=&z= routes the character to (x, z) over
// its floor's walkability grid: {"path": [[x, z], ...]}, corners in order,
// each leg a straight walk. An empty path means no route was found.
func (d *Dashboard) jevPath(w http.ResponseWriter, r *http.Request) {
	session, err := strconv.Atoi(r.PathValue("session"))
	tx, err2 := strconv.ParseFloat(r.URL.Query().Get("x"), 64)
	tz, err3 := strconv.ParseFloat(r.URL.Query().Get("z"), 64)
	if err != nil || err2 != nil || err3 != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("want /api/jev/path/{session}?x=&z="))
		return
	}
	p, ok := d.World.PlayerDetail(session)
	if !ok {
		writeErr(w, http.StatusNotFound, fmt.Errorf("session %d is not connected", session))
		return
	}
	room, ok := d.World.RoomDetail(p.RoomID, 0)
	if !ok || room.Kind != world.KindGame {
		writeErr(w, http.StatusNotFound, fmt.Errorf("session %d is not in a game", session))
		return
	}
	floor := -1
	for _, m := range room.Members {
		if m.Session == session {
			floor = m.Floor
		}
	}
	var key string
	for _, fl := range room.Layouts {
		if fl.Floor == floor {
			key = mapgeo.Key(fl.Area, fl.Layout)
		}
	}
	if _, err := d.jevNav(key); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var live []jev.Enemy
	if floor > 0 && floor < 15 {
		live, _ = d.jevEnemies(room, floor)
	}
	nav, _, _ := d.jevRouting(room, floor, float64(p.Position[0]), float64(p.Position[2]), live)
	if nav == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("no walkability grid for %s", key))
		return
	}
	path := nav.Path(float64(p.Position[0]), float64(p.Position[2]), tx, tz)
	if path == nil {
		path = [][2]float64{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"floor": p.Floor, "layout": key, "path": path})
}

// doorRadius closes a door's doorway in the walkability grid.
const doorRadius = 36

// fenceRadius is how far either side of a laser fence's line is closed.
const fenceRadius = 12

// fenceLine is a laser fence as points every grid cell along its line:
// centre (x, z), turned rot about the vertical, half as long as about 20
// units plus 15 a step of its length parameter (a guess from Forest 1's
// fences: the long ones, size 4, close a whole way).
func fenceLine(x, z, rot float64, size float32) [][2]float64 {
	half := 20 + 15*float64(size)
	dx, dz := math.Cos(rot), -math.Sin(rot)
	var out [][2]float64
	for t := -half; t <= half; t += mapgeo.NavCell {
		out = append(out, [2]float64{x + t*dx, z + t*dz})
	}
	return out
}

// jevRouting picks the grid to route on. Field doors start locked and the
// server doesn't track switch flags yet, so a door is closed unless jevbot
// has used its console in this game. While some live enemy can be reached
// with the doors as they are, routes keep to that. When none can, routes
// may go through doors (the game opens some when a room is cleared), and
// the nearest reachable console of a locked door is returned for Jev's
// open_door option.
func (d *Dashboard) jevRouting(room world.RoomDetail, floor int, x, z float64, enemies []jev.Enemy) (*mapgeo.Nav, string, *jev.Console) {
	var fl *world.FloorLayout
	for i := range room.Layouts {
		if room.Layouts[i].Floor == floor {
			fl = &room.Layouts[i]
		}
	}
	if fl == nil {
		return nil, "", nil
	}
	key := mapgeo.Key(fl.Area, fl.Layout)
	open, err := d.jevNav(key)
	if err != nil {
		return nil, "", nil
	}
	b := d.bestiary.Load()
	if b == nil || room.Quest != "" {
		return open, "", nil
	}
	doors := b.Doors[gamedata.SetKey(fl.Area, fl.Layout, fl.Entities)]
	if len(doors) == 0 {
		return open, "", nil
	}
	d.jev.mu.Lock()
	opened := map[int]bool{}
	for f := range d.jev.opened[room.ID] {
		opened[f] = true
	}
	d.jev.mu.Unlock()
	// Flags the client has set (6x05): consoles used, rooms cleared.
	for _, f := range room.SwitchFlags[floor] {
		opened[f] = true
	}
	type placed struct {
		gamedata.Door
		x, z float64
	}
	var all []placed
	var shut, fences [][2]float64
	nFences := 0
	for _, dr := range doors {
		for _, s := range d.jevSections()[key] {
			if int(s.ID) == dr.Section {
				w := s.ToWorld(dr.Pos)
				p := placed{dr, float64(w[0]), float64(w[2])}
				all = append(all, p)
				switch {
				case dr.Console || opened[dr.Flag]:
				case dr.Fence:
					nFences++
					fences = append(fences, fenceLine(p.x, p.z, dr.Rot+float64(s.Angle[1]&0xFFFF)/0x10000*2*math.Pi, dr.Size)...)
				default:
					shut = append(shut, [2]float64{p.x, p.z})
				}
			}
		}
	}
	closed := open.Block(shut, doorRadius).Block(fences, fenceRadius)
	route := closed.Distances(x, z)
	for _, e := range enemies {
		if _, ok := route(e.X, e.Z); ok && !e.Dead {
			return closed, fmt.Sprintf("%d of the floor's doors are locked and %d laser fences are up (a door opens when its console is used or its room is cleared; a fence when its room's waves are cleared); distances keep to open ways", len(shut), nFences), nil
		}
	}
	// Nothing reachable: the nearest console, reachable as things stand,
	// whose door is still shut.
	var best *jev.Console
	for _, k := range all {
		if !k.Console || opened[k.Flag] {
			continue
		}
		r, ok := route(k.x, k.z)
		if !ok || (best != nil && r >= best.Route) {
			continue
		}
		for _, dr := range all {
			if !dr.Console && dr.Flag == k.Flag {
				best = &jev.Console{Flag: k.Flag, X: k.x, Z: k.z, Route: max(r, 1), DoorX: dr.x, DoorZ: dr.z}
				break
			}
		}
	}
	return open, "no live enemy is reachable without passing a locked door: distances go through doors", best
}

// jevOpened remembers a console jevbot pressed A at, so its door counts as
// open for the rest of the game.
func (d *Dashboard) jevOpened(dec jev.Decision) {
	var a *jev.Action
	for i := range dec.Options {
		if dec.Options[i].Key == dec.Taken {
			a = &dec.Options[i].Action
		}
	}
	if a == nil || a.Kind != "use" {
		return
	}
	p, ok := d.World.PlayerDetail(dec.Session)
	if !ok || p.RoomID == 0 {
		return
	}
	d.jev.mu.Lock()
	defer d.jev.mu.Unlock()
	if d.jev.opened == nil {
		d.jev.opened = map[uint32]map[int]bool{}
	}
	if d.jev.opened[p.RoomID] == nil {
		d.jev.opened[p.RoomID] = map[int]bool{}
	}
	d.jev.opened[p.RoomID][a.Target] = true
}

func (d *Dashboard) jevNav(key string) (*mapgeo.Nav, error) {
	if key == "" {
		return nil, fmt.Errorf("the character's floor has no layout yet")
	}
	if n, ok := d.jev.navs.Load(key); ok {
		return n.(*mapgeo.Nav), nil
	}
	if d.dataDir == "" {
		return nil, fmt.Errorf("no data directory")
	}
	n, err := gamedata.LoadNav(d.dataDir, key)
	if err != nil {
		return nil, fmt.Errorf("%w (restart the server with -disc so it re-extracts)", err)
	}
	d.jev.navs.Store(key, n)
	return n, nil
}

// GET /api/jev/{session}
func (d *Dashboard) jevContext(w http.ResponseWriter, r *http.Request) {
	session, err := strconv.Atoi(r.PathValue("session"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("bad session id"))
		return
	}
	in, err := d.jevInputs(session, time.Now())
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	c := jev.Build(in)
	req := c.Request()
	tokens := jev.EstimateTokens(req)
	writeJSON(w, http.StatusOK, map[string]any{"context": c, "request": req, "estimated_tokens": tokens,
		"estimated_cost_usd": jev.Cost(tokens, jev.DefaultPricePerMTok)})
}

// jevInputs gathers what the server knows about one character.
func (d *Dashboard) jevInputs(session int, now time.Time) (jev.Inputs, error) {
	p, ok := d.World.PlayerDetail(session)
	if !ok {
		return jev.Inputs{}, fmt.Errorf("session %d is not connected", session)
	}
	in := jev.Inputs{Session: session, Name: p.Name, Class: p.Class, Level: p.Level, SectionID: p.SectionID, Floor: p.Floor,
		X: float64(p.Position[0]), Z: float64(p.Position[2]), HP: p.HP, Now: now, Joined: p.Since, Items: map[string]int{}}
	if p.HP != nil && *p.HP <= 0 && p.Floor != "" {
		// A living character reporting 0 is the last hit before a death:
		// revival restores HP without a hit to report it. Jev read the 0 as
		// "dead" and answered none_good until the next hit (live run 5).
		in.HP = nil
	}
	for _, it := range p.Inventory {
		if it.Category == "Tool" && it.Name != "" {
			n := 1 // a stack's detail reads "x4"
			if c, err := strconv.Atoi(strings.TrimPrefix(it.Detail, "x")); err == nil && c > 0 {
				n = c
			}
			in.Items[it.Name] += n
		}
	}
	// Max HP isn't sent: the character data has the HP stat (20 for a level
	// 1 HUmar, whose max is 40), and hits report the HP left. Estimate it
	// as twice the stat, raised by the highest HP seen.
	in.MaxHP = 2 * int(p.Stats["HP stat"])
	d.jev.mu.Lock()
	if d.jev.maxHP == nil {
		d.jev.maxHP = map[int]int{}
	}
	if p.HP != nil && *p.HP > d.jev.maxHP[session] {
		d.jev.maxHP[session] = *p.HP
	}
	in.MaxHP = max(in.MaxHP, d.jev.maxHP[session])
	if d.jev.floors == nil {
		d.jev.floors = map[int]floorSince{}
	}
	fs := d.jev.floors[session]
	if fs.floor != p.Floor {
		fs = floorSince{p.Floor, now}
		d.jev.floors[session] = fs
	}
	in.FloorSince = fs.since
	if last := d.jev.last[session]; last != nil {
		l := *last
		in.Last = &l
	}
	d.jev.mu.Unlock()

	if p.RoomID == 0 {
		return in, nil
	}
	room, ok := d.World.RoomDetail(p.RoomID, 0)
	if !ok || room.Kind != world.KindGame {
		return in, nil
	}
	in.Difficulty, in.Quest, in.Joined = room.Difficulty, room.Quest, room.Created
	floor := -1
	for _, m := range room.Members {
		if m.Session == session {
			floor = m.Floor
			in.Kills, in.Deaths = m.Combat.Kills, m.Combat.Deaths
			continue
		}
		in.Party = append(in.Party, jev.Mate{Name: m.Name, X: float64(m.Position[0]), Z: float64(m.Position[2]), Floor: m.FloorName, HP: m.HP})
	}
	in.Field = floor > 0 && floor < 15
	for _, f := range room.Floors {
		if f.Floor != floor {
			continue
		}
		for _, pt := range f.Points {
			if pt.Session == session {
				in.Trail = append(in.Trail, jev.Sample{T: pt.T, X: float64(pt.X), Z: float64(pt.Z)})
			}
		}
		for _, e := range f.Events {
			if e.Session == session && e.Kind == "hit" {
				in.Hits = append(in.Hits, jev.Hit{T: e.T, Amount: e.Amount})
			}
		}
	}
	if in.Field {
		in.Enemies, in.PlacedNote = d.jevEnemies(room, floor)
		if nav, note, console := d.jevRouting(room, floor, in.X, in.Z, in.Enemies); nav != nil {
			in.RouteNote, in.Console = note, console
			route := nav.Distances(in.X, in.Z)
			for i := range in.Enemies {
				e := &in.Enemies[i]
				if r, ok := route(e.X, e.Z); ok {
					e.Route = max(r, 1)
				} else {
					e.Unreachable = true
				}
			}
		}
	}
	return in, nil
}

// jevEnemies places this floor's enemies in world coordinates and marks
// the ones the room's hit reports say are dead.
func (d *Dashboard) jevEnemies(room world.RoomDetail, floor int) ([]jev.Enemy, string) {
	b := d.bestiary.Load()
	if b == nil {
		return nil, "no disc data (start the server with -disc)"
	}
	if b.Spots == nil {
		return nil, "the extracted enemy data predates placements; restart the server with the disc so it re-extracts"
	}
	secs := d.jevSections()
	if secs == nil {
		return nil, "no map sections extracted (data/maps/sections.json)"
	}
	var layout *world.FloorLayout
	var sets []gamedata.FloorSet
	for i, fl := range room.Layouts {
		sets = append(sets, gamedata.FloorSet{Floor: fl.Floor, Area: fl.Area, Layout: fl.Layout, Entities: fl.Entities})
		if fl.Floor == floor {
			layout = &room.Layouts[i]
		}
	}
	if layout == nil {
		return nil, fmt.Sprintf("floor %d has no layout", floor)
	}
	sections := secs[mapgeo.Key(layout.Area, layout.Layout)]
	if len(sections) == 0 {
		return nil, "no map sections for " + layout.Key
	}
	ultimate := room.Difficulty == "Ultimate"
	var placed []gamedata.PlacedEnemy
	if room.Quest != "" {
		q, ok := d.Quests.Get(room.Quest)
		if !ok {
			return nil, "quest " + room.Quest + " is not in the catalog"
		}
		placed = questPlaced(q, b.NPCsCount)
	} else {
		placed = b.Placed(sets)
	}
	state := map[int]world.EnemyState{}
	for _, e := range room.Enemies {
		state[e.Index] = e
	}
	out := []jev.Enemy{}
	for _, pe := range placed {
		if pe.Floor != floor {
			continue
		}
		var sec *mapgeo.Section
		for i := range sections {
			if int(sections[i].ID) == pe.Spot.Section {
				sec = &sections[i]
				break
			}
		}
		if sec == nil {
			continue // a section this layout doesn't have
		}
		pos := sec.ToWorld(pe.Spot.Pos)
		st := state[pe.Index]
		out = append(out, jev.Enemy{Index: pe.Index, Name: b.Name(pe.Kind, ultimate), Section: pe.Spot.Section, Wave: pe.Spot.Wave,
			X: float64(pos[0]), Z: float64(pos[2]), Dead: st.Dead, Damage: st.Damage})
	}
	return out, ""
}

// questPlaced numbers a quest's enemies the way the game numbers a free
// game's: across floors in floor order, each entry expanded into its
// enemies and children. (Unchecked on a real client for quests.)
func questPlaced(q *quest.Quest, npcsCount bool) []gamedata.PlacedEnemy {
	floors := append([]quest.FloorData(nil), q.Floors...)
	sort.Slice(floors, func(i, j int) bool { return floors[i].Floor < floors[j].Floor })
	var out []gamedata.PlacedEnemy
	idx := 0
	for _, f := range floors {
		for _, e := range f.Enemies {
			for _, k := range gamedata.ExpandEntry(int(e.Type), int(e.NumChildren), e.Params[1], e.Params[2], e.Param6, e.Param7) {
				if k < 0 && !npcsCount {
					continue
				}
				if k > 0 {
					out = append(out, gamedata.PlacedEnemy{Index: idx, Floor: int(f.Floor), Kind: k,
						Spot: gamedata.Spot{Section: int(e.Room), Wave: int(e.Wave), Pos: [3]float32{e.Pos.X, e.Pos.Y, e.Pos.Z}}})
				}
				idx++
			}
		}
	}
	return out
}

var shotName = regexp.MustCompile(`^[A-Za-z0-9_.-]+\.jpg$`)

// POST /api/jev/decisions: a jev.Decision as JSON, with an optional
// "screenshot_jpeg" (base64) saved under data/jev/shots.
func (d *Dashboard) jevRecord(w http.ResponseWriter, r *http.Request) {
	var body struct {
		jev.Decision
		ShotJPEG string `json:"screenshot_jpeg"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	d.jevLoad() // before this decision reaches the record, or it would be read back twice
	dec := body.Decision
	if dec.Time.IsZero() {
		dec.Time = time.Now()
	}
	dir := filepath.Join(d.dataDir, "jev")
	if d.dataDir != "" && body.ShotJPEG != "" {
		if img, err := base64.StdEncoding.DecodeString(body.ShotJPEG); err == nil {
			name := fmt.Sprintf("%s-%d-%s.jpg", safeName(dec.Run), dec.Session, dec.Time.Format("150405.000"))
			if os.MkdirAll(filepath.Join(dir, "shots"), 0o755) == nil && os.WriteFile(filepath.Join(dir, "shots", name), img, 0o644) == nil {
				dec.Screenshot = name
			}
		}
	}
	if d.dataDir != "" && os.MkdirAll(dir, 0o755) == nil {
		if f, err := os.OpenFile(filepath.Join(dir, dec.Time.Format("2006-01-02")+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			bw := bufio.NewWriter(f)
			json.NewEncoder(bw).Encode(dec)
			bw.Flush()
			f.Close()
		}
	}
	d.jevOpened(dec)
	d.jev.mu.Lock()
	if d.jev.last == nil {
		d.jev.last = map[int]*jev.Decision{}
	}
	saved := dec
	d.jev.last[dec.Session] = &saved
	d.jev.decisions = append(d.jev.decisions, dec)
	if len(d.jev.decisions) > jevKeep {
		d.jev.decisions = d.jev.decisions[len(d.jev.decisions)-jevKeep:]
	}
	t := &d.jev.totals
	if t.By == nil {
		t.By = map[string]int{}
		t.First = dec.Time
	}
	t.Decisions++
	if dec.By == "jev" || dec.By == "stand-in" {
		t.Asked++
	}
	t.Tokens += dec.Tokens
	t.CostUSD += dec.CostUSD
	t.By[dec.By]++
	t.Last = dec.Time
	d.jev.mu.Unlock()

	p := dec.Probabilities[dec.Choice]
	text := fmt.Sprintf("%s: %s picked %s", dec.Name, dec.By, dec.Choice)
	if p > 0 {
		text += fmt.Sprintf(" (%.2f)", p)
	}
	if dec.Taken != "" && dec.Taken != dec.Choice {
		text += ", took " + dec.Taken
	}
	kind := "say"
	if dec.Error != "" {
		kind, text = "problem", fmt.Sprintf("%s: Jev not answering (%s); holding", dec.Name, dec.Error)
	}
	d.narrate(kind, text)
	d.World.Broker.Publish(world.EvJev, dec)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "screenshot": dec.Screenshot})
}

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
	if s == "" {
		return "run"
	}
	return s
}

// GET /api/jev/decisions?limit=N: newest last, with totals.
func (d *Dashboard) jevDecisions(w http.ResponseWriter, r *http.Request) {
	d.jevLoad()
	n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if n <= 0 || n > jevKeep {
		n = 50
	}
	d.jev.mu.Lock()
	list := d.jev.decisions
	if len(list) > n {
		list = list[len(list)-n:]
	}
	out := map[string]any{"decisions": append([]jev.Decision{}, list...), "totals": d.jev.totals, "price_per_mtok": jev.DefaultPricePerMTok}
	d.jev.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

// GET /api/jev/shots/{file}
func (d *Dashboard) jevShot(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	if d.dataDir == "" || !shotName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "max-age=86400")
	http.ServeFile(w, r, filepath.Join(d.dataDir, "jev", "shots", name))
}
