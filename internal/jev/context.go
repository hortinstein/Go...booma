package jev

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// RunSpeed is world units a character covers a second at a run, measured
// on a real client in December 2026: 47 units in 3 s in the lobby, 95 in
// 8.6 s across Pioneer 2, about 13 a second in Forest 1's fights. (It was
// 60, a guess, which made every walking time offered 4 times too short.)
const RunSpeed = 14.0

// Enemy is one placed enemy on the character's floor, in world coordinates.
type Enemy struct {
	Index   int     `json:"index"` // as in subcommand 6x0A
	Name    string  `json:"name"`
	Section int     `json:"section"`
	Wave    int     `json:"wave"`
	X       float64 `json:"x"`
	Z       float64 `json:"z"`
	Dead    bool    `json:"dead"`
	Damage  int     `json:"damage"` // dealt to it so far
	// Route is the walking distance from the character around walls (0 when
	// the floor has no walkability grid: straight-line distance is used).
	// Unreachable marks an enemy with no walking route at all.
	Route       float64 `json:"route,omitempty"`
	Unreachable bool    `json:"unreachable,omitempty"`
}

// Mate is another player in the game.
type Mate struct {
	Name  string  `json:"name"`
	X, Z  float64 `json:"-"`
	Floor string  `json:"-"`
	HP    *int    `json:"hp,omitempty"`
}

// Sample is a past position (unix ms).
type Sample struct {
	T    int64
	X, Z float64
}

// Hit is damage the character took (unix ms).
type Hit struct {
	T      int64
	Amount int
}

// Inputs is everything the harness knows about one character, gathered by
// the server (internal/dashboard/jev.go) from its own telemetry.
type Inputs struct {
	Session    int
	Name       string
	Class      string
	Level      uint32
	SectionID  string
	Floor      string
	Field      bool // a floor with enemies (not Pioneer 2 or a lobby)
	X, Z       float64
	HP         *int
	MaxHP      int // estimated; 0 when unknown
	Deaths     int
	Kills      int
	Difficulty string
	Quest      string
	Enemies    []Enemy  // this floor's; nil when placements are unknown
	PlacedNote string   // why Enemies is empty, when it is
	RouteNote  string   // how walking distances treat doors, when known
	Console    *Console // a locked door's console in reach, when every enemy is behind doors
	Party      []Mate
	Trail      []Sample
	Hits       []Hit
	Items      map[string]int // usable items carried, by name
	FloorSince time.Time
	Joined     time.Time
	Last       *Decision
	Now        time.Time
}

// Console is the console of a locked door: pressing A at it sets the
// door's switch flag and opens it.
type Console struct {
	Flag         int
	X, Z         float64
	Route        float64 // walking distance to it
	DoorX, DoorZ float64
}

// Action is what an option makes the pad do (cmd/jevbot).
type Action struct {
	Kind    string  `json:"kind"`             // walk, fight, use (press A at a console), item (the B palette slot), hold
	X       float64 `json:"x,omitempty"`      // walk / fight: where to go
	Z       float64 `json:"z,omitempty"`      //
	Target  int     `json:"target,omitempty"` // fight: enemy index (fight until it is dead)
	Seconds float64 `json:"seconds"`          // expected duration; the executor gives up at about twice this
	Radius  float64 `json:"radius,omitempty"` // walk: close enough
}

// Option is one thing the character can do now.
type Option struct {
	Key         string  `json:"key"`
	Description string  `json:"description"`
	Action      Action  `json:"action"`
	Prior       float64 `json:"prior"` // the declared stand-in's weight (not part of the question Jev is sent)
}

// Context is one question's worth of state and options.
type Context struct {
	Session  int      `json:"session"`
	Name     string   `json:"name"`
	Playable bool     `json:"playable"`
	Mode     string   `json:"mode,omitempty"` // "fight" for a fight step; empty for the floor-level plan
	Why      string   `json:"why,omitempty"`  // when not playable
	Facts    string   `json:"facts"`          // changes when a fact the options rest on changes
	State    State    `json:"state"`
	Options  []Option `json:"options"`
}

// State is what Jev is sent: what a player would weigh, worked out by code.
type State struct {
	Goal            string           `json:"goal"`
	Character       map[string]any   `json:"character"`
	Health          map[string]any   `json:"health"`
	Where           map[string]any   `json:"where"`
	FloorProgress   map[string]any   `json:"floorProgress,omitempty"`
	Threats         []Threat         `json:"threats"`
	Party           []map[string]any `json:"party,omitempty"`
	Items           map[string]int   `json:"items,omitempty"`
	RecentPositions [][2]int         `json:"recentPositions,omitempty"`
	RunClock        map[string]any   `json:"runClock"`
	PreviousStance  map[string]any   `json:"previousStance,omitempty"`
}

// Threat is a live enemy near the character.
type Threat struct {
	Name      string `json:"name"`
	Distance  int    `json:"distance"` // walking, around walls, when the floor has a grid
	Direction string `json:"direction"`
	Hurt      int    `json:"damageTakenSoFar,omitempty"`
	Group     string `json:"group"`
}

// Question builds the System One question for a context.
func (c Context) Question() Question {
	crit := map[string]string{}
	for _, o := range c.Options {
		crit[o.Key] = o.Description
	}
	if c.Mode == "fight" {
		return Question{Type: "choice", Instructions: map[string]string{
			"task": "Choose this PSO hunter's next move in a fight that is happening now.",
			"guidance": "Each option is one short move, priced in seconds and in what the same move has cost and gained earlier in this fight. " +
				"Enemies move and attack in real time while the character acts. Health is in hit points; at 0 the character dies and is sent back to Pioneer 2. " +
				"Win the fight if it can be won; keep the character alive. Choose none_good if the move a player would make is not listed.",
		}, Criteria: crit}
	}
	return Question{Type: "choice", Instructions: map[string]string{
		"task": "Choose what this PSO hunter does next on this floor.",
		"guidance": "The options are what code can carry out right now, each with its cost in seconds and what it gains toward the goal. " +
			"Prefer progress toward clearing the floor while keeping the character alive. Health is in hit points; a death drops meseta and sends the character back to Pioneer 2. " +
			"Choose none_good if the move a player would make is not listed.",
	}, Criteria: crit}
}

// Request is the System One request for a context.
func (c Context) Request() Request {
	return Request{State: c.State, Questions: map[string]Question{"next": c.Question()}}
}

// Priors returns the stand-in's weights for these options.
func (c Context) Priors() map[string]float64 {
	m := map[string]float64{}
	for _, o := range c.Options {
		m[o.Key] = o.Prior
	}
	return m
}

func dist(ax, az, bx, bz float64) float64 { return math.Hypot(bx-ax, bz-az) }

// compass names the direction from a to b on the top-down map (x right,
// z down, so north is -z).
func compass(ax, az, bx, bz float64) string {
	a := math.Atan2(-(bz-az), bx-ax) * 180 / math.Pi // 0 = east, 90 = north
	names := []string{"east", "north-east", "north", "north-west", "west", "south-west", "south", "south-east"}
	i := int(math.Round(a/45)) % 8
	if i < 0 {
		i += 8
	}
	return names[i]
}

func secs(d float64) float64 { return math.Round(d/RunSpeed*10) / 10 }

// Build turns inputs into the state Jev is sent and the priced options.
func Build(in Inputs) Context {
	c := Context{Session: in.Session, Name: in.Name}
	if !in.Field {
		c.Why = fmt.Sprintf("%s is on %s, not a field floor: the harness plays field floors only (take the character into a field first)", in.Name, in.Floor)
		return c
	}
	if in.Enemies == nil {
		c.Why = "enemy placements are unknown here: " + in.PlacedNote
		return c
	}
	c.Playable = true

	// far is how far the character must walk to an enemy: by the route when
	// known (a room behind a wall can be close in a straight line and a
	// whole floor away on foot).
	far := func(e Enemy) float64 {
		if e.Route > 0 {
			return e.Route
		}
		return dist(in.X, in.Z, e.X, e.Z)
	}
	// all: every live enemy. alive: the ones to act on, reachable and in
	// their section's earliest live wave (a later wave doesn't exist until
	// the one before it is cleared; seen on a real client, a wave-4 wolf
	// was the "nearest" while wave 1's Boomas did the fighting).
	var all, alive []Enemy
	first := map[int]int{}
	for _, e := range in.Enemies {
		if !e.Dead {
			all = append(all, e)
			if w, ok := first[e.Section]; !ok || e.Wave < w {
				first[e.Section] = e.Wave
			}
		}
	}
	later, unreachable := 0, 0
	for _, e := range all {
		switch {
		case e.Wave != first[e.Section]:
			later++
		case e.Unreachable:
			unreachable++
		default:
			alive = append(alive, e)
		}
	}
	sort.Slice(alive, func(i, j int) bool { return far(alive[i]) < far(alive[j]) })
	group := func(e Enemy) string { return fmt.Sprintf("section %d wave %d", e.Section, e.Wave) }
	near := func(r float64) (n int) {
		for _, e := range alive {
			if far(e) <= r {
				n++
			}
		}
		return
	}

	// State.
	st := State{
		Goal:      fmt.Sprintf("Clear %s: defeat every enemy placed on it, then move on. Stay alive.", in.Floor),
		Character: map[string]any{"name": in.Name, "class": in.Class, "level": in.Level, "sectionId": in.SectionID},
		Where:     map[string]any{"floor": in.Floor, "position": [2]int{int(in.X), int(in.Z)}, "difficulty": in.Difficulty},
		Threats:   []Threat{},
		Items:     in.Items,
	}
	if in.Quest != "" {
		st.Where["quest"] = in.Quest
	}
	if in.RouteNote != "" {
		st.Where["routes"] = in.RouteNote
	}
	health := map[string]any{"deathsThisSession": in.Deaths}
	if in.HP != nil && in.MaxHP > 0 {
		health["hp"] = fmt.Sprintf("%d of about %d (%d%%)", *in.HP, in.MaxHP, *in.HP*100/in.MaxHP)
	} else if in.HP != nil {
		health["hp"] = *in.HP
	} else if in.MaxHP > 0 {
		health["hp"] = fmt.Sprintf("unknown until the client reports damage (about %d when unhurt)", in.MaxHP)
	} else {
		health["hp"] = "unknown until the client reports damage"
	}
	took := 0
	for _, h := range in.Hits {
		if in.Now.UnixMilli()-h.T <= 30000 {
			took += h.Amount
		}
	}
	health["damageTakenLast30s"] = took
	st.Health = health
	waves := map[string]bool{}
	for _, e := range all {
		waves[group(e)] = true
	}
	st.FloorProgress = map[string]any{"enemiesPlaced": len(in.Enemies), "defeated": len(in.Enemies) - len(all), "left": len(all), "groupsLeft": len(waves)}
	if later > 0 {
		st.FloorProgress["comingLater"] = later // later waves of rooms already started
	}
	if unreachable > 0 {
		st.FloorProgress["noRouteYet"] = unreachable
	}
	for _, e := range alive {
		d := far(e)
		if d > 500 || len(st.Threats) == 6 {
			break
		}
		st.Threats = append(st.Threats, Threat{Name: e.Name, Distance: int(d), Direction: compass(in.X, in.Z, e.X, e.Z), Hurt: e.Damage, Group: group(e)})
	}
	for _, m := range in.Party {
		pm := map[string]any{"name": m.Name, "floor": m.Floor}
		if m.Floor == in.Floor {
			pm["distance"] = int(dist(in.X, in.Z, m.X, m.Z))
		}
		if m.HP != nil {
			pm["hp"] = *m.HP
		}
		st.Party = append(st.Party, pm)
	}
	// Every 15 seconds over the last two minutes, so circling shows.
	var lastT int64
	for _, s := range in.Trail {
		if in.Now.UnixMilli()-s.T <= 120000 && s.T-lastT >= 15000 {
			st.RecentPositions = append(st.RecentPositions, [2]int{int(s.X), int(s.Z)})
			lastT = s.T
		}
	}
	st.RunClock = map[string]any{"minutesInGame": math.Round(in.Now.Sub(in.Joined).Minutes()*10) / 10,
		"minutesOnThisFloor": math.Round(in.Now.Sub(in.FloorSince).Minutes()*10) / 10, "kills": in.Kills}

	// Options. Every one says what it does, what it costs and what it gains.
	left := len(all)
	others := func(e Enemy, r float64) int {
		n := 0
		for _, o := range alive {
			if o.Index != e.Index && dist(e.X, e.Z, o.X, o.Z) <= r {
				n++
			}
		}
		return n
	}
	add := func(o Option) { c.Options = append(c.Options, o) }
	if len(alive) > 0 {
		e := alive[0]
		d := far(e)
		if d <= 600 {
			add(Option{Key: "fight_nearest", Prior: 0.5, Action: Action{Kind: "fight", X: e.X, Z: e.Z, Target: e.Index, Seconds: secs(d) + 6},
				Description: fmt.Sprintf("Walk %d units (about %.1f s) %s to the nearest live %s and attack with three-hit combos until it dies (a few seconds). "+
					"Gain: one of the %d enemies left on %s. %d other live enemies are within 100 units of it and will join in. How hard they hit is not measured yet.",
					int(d), secs(d), compass(in.X, in.Z, e.X, e.Z), e.Name, left, in.Floor, others(e, 100))})
		}
		// The most hurt live enemy in reach, when it is not the nearest.
		var hurt *Enemy
		for i := range alive {
			if alive[i].Damage > 0 && alive[i].Index != e.Index && far(alive[i]) <= 300 && (hurt == nil || alive[i].Damage > hurt.Damage) {
				hurt = &alive[i]
			}
		}
		if hurt != nil {
			hd := far(*hurt)
			add(Option{Key: "finish_hurt", Prior: 0.3, Action: Action{Kind: "fight", X: hurt.X, Z: hurt.Z, Target: hurt.Index, Seconds: secs(hd) + 4},
				Description: fmt.Sprintf("Walk %d units (about %.1f s) %s to the %s that has already taken %d damage and finish it. Gain: one enemy, likely faster than a fresh one.",
					int(hd), secs(hd), compass(in.X, in.Z, hurt.X, hurt.Z), hurt.Name, hurt.Damage)})
		}
		if near(150) == 0 {
			// Walk to the nearest group's middle.
			g := group(e)
			var sx, sz float64
			n := 0
			kinds := map[string]int{}
			for _, o := range alive {
				if group(o) == g {
					sx, sz = sx+o.X, sz+o.Z
					n++
					kinds[o.Name]++
				}
			}
			cx, cz := sx/float64(n), sz/float64(n)
			gd := math.Max(dist(in.X, in.Z, cx, cz), far(e))
			var ks []string
			for k, v := range kinds {
				ks = append(ks, fmt.Sprintf("%s x%d", k, v))
			}
			sort.Strings(ks)
			add(Option{Key: "advance", Prior: 0.4, Action: Action{Kind: "walk", X: cx, Z: cz, Radius: 60, Seconds: secs(gd)},
				Description: fmt.Sprintf("No live enemy within 150 units. Walk %d units (about %.1f s) %s to the next group (%s: %s), stopping 60 units short, and be asked again. "+
					"Gain: brings %d enemies into reach; some groups only appear when the character enters their room.",
					int(gd), secs(gd), compass(in.X, in.Z, cx, cz), g, strings.Join(ks, ", "), n)})
		}
		if n := near(80); n > 0 {
			// Directly away from the nearest threat.
			dx, dz := in.X-e.X, in.Z-e.Z
			l := math.Hypot(dx, dz)
			if l < 1 {
				dx, dz, l = 1, 0, 1
			}
			bx, bz := in.X+dx/l*120, in.Z+dz/l*120
			add(Option{Key: "back_off", Prior: 0.1, Action: Action{Kind: "walk", X: bx, Z: bz, Radius: 20, Seconds: 2},
				Description: fmt.Sprintf("Walk 120 units %s, away from the %d enemies within 80 units (about 2 s), then be asked again. Gain: none toward the floor; room to recover or let them come one at a time.",
					compass(in.X, in.Z, bx, bz), n)})
		}
	}
	for _, m := range in.Party {
		if m.Floor == in.Floor {
			if d := dist(in.X, in.Z, m.X, m.Z); d > 250 {
				add(Option{Key: "regroup", Prior: 0.15, Action: Action{Kind: "walk", X: m.X, Z: m.Z, Radius: 80, Seconds: secs(d)},
					Description: fmt.Sprintf("Walk %d units (about %.1f s) %s to %s and fight alongside them. Gain: nothing directly; enemies split their attacks.", int(d), secs(d), compass(in.X, in.Z, m.X, m.Z), m.Name)})
				break
			}
		}
	}
	if k := in.Console; k != nil {
		add(Option{Key: "open_door", Prior: 0.6, Action: Action{Kind: "use", X: k.X, Z: k.Z, Target: k.Flag, Radius: 15, Seconds: secs(k.Route) + 2},
			Description: fmt.Sprintf("Every live enemy left is behind a locked door. Walk %d units (about %.1f s) %s to the console of the locked door %d units %s of here, and press A at it to unlock that door. "+
				"Gain: opens the way on toward the %d enemies left; nothing on this floor can be reached until a door opens.",
				int(k.Route), secs(k.Route), compass(in.X, in.Z, k.X, k.Z), int(dist(in.X, in.Z, k.DoorX, k.DoorZ)), compass(in.X, in.Z, k.DoorX, k.DoorZ), len(all))})
	}
	if in.HP != nil && in.MaxHP > 0 && *in.HP*10 < in.MaxHP*7 && in.Items["Monomate"] > 0 {
		add(Option{Key: "heal", Prior: 0.4, Action: Action{Kind: "item", Seconds: 2},
			Description: fmt.Sprintf("Use a Monomate from the action palette (about 1 s, standing still): HP is %d of about %d. %d Monomates carried. "+
				"Gain: more HP before the next exchange; nothing toward the floor.", *in.HP, in.MaxHP, in.Items["Monomate"])})
	}
	add(Option{Key: "hold", Prior: 0.05, Action: Action{Kind: "hold", Seconds: 4},
		Description: "Stand still for 4 seconds, then be asked again. Enemies that have noticed the character come to it; nothing else changes."})
	add(Option{Key: "none_good", Prior: 0.01, Action: Action{Kind: "hold", Seconds: 1},
		Description: "The move a player would make here is not listed. (Code logs the missing option and takes the most likely listed one.)"})

	// Facts the options rest on: floor, who is alive, the nearest enemy,
	// what is close, and health in 20-point steps.
	hp := -1
	if in.HP != nil {
		hp = *in.HP / 20
	}
	nearest := -1
	if len(alive) > 0 {
		nearest = alive[0].Index
	}
	console := -1
	if in.Console != nil {
		console = in.Console.Flag
	}
	sum := sha1.Sum([]byte(fmt.Sprintf("%s|%d|%d|%d|%d|%d|%d", in.Floor, len(alive), nearest, near(80), near(150), hp, console)))
	c.Facts = hex.EncodeToString(sum[:6])
	if in.Last != nil {
		why := "the facts it rested on changed (an enemy died or came close, health changed, or the floor changed)"
		if in.Last.Facts == c.Facts {
			why = "the last action finished"
		}
		st.PreviousStance = map[string]any{"choice": in.Last.Choice, "secondsAgo": int(in.Now.Sub(in.Last.Time).Seconds()), "askedAgainBecause": why}
	}
	c.State = st
	return c
}
