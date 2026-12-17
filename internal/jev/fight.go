package jev

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// A fight is decided a step at a time: once an enemy is on the radar close
// by, jevbot stops carrying out the floor-level plan and asks Jev before
// every move, with what it read off the screen a moment before (HP from the
// HUD, enemies from the radar) and what this fight has measured so far.
// Each option is one short move (about a second), priced in seconds and in
// what the same move has cost and gained earlier in the fight.
//
// This follows jevcraft's design (code lists priced options, Jev picks, code
// carries the pick out; Jev never names a key or a coordinate), at the rate
// a fight needs: a real-time game punishes slow thinking, so the screen is
// read by pixel counting and Jev answers in well under a second.

// A step's Target says which way to move relative to its X, Z.
const (
	Toward = 0  // toward X, Z
	Away   = -1 // directly away from X, Z
	Across = -2 // at right angles to the line to X, Z
)

// FightInputs is one fight step's facts.
type FightInputs struct {
	Session int
	Name    string
	Class   string
	Level   uint32
	Floor   string

	Fight   int     // this run's fight number
	Step    int     // questions asked so far in this fight
	Seconds float64 // since the fight began

	HP        float64 // fraction of max HP on the HUD; -1 unknown
	MaxHP     int     // estimated
	HPLost3s  float64 // fraction lost in the last 3 seconds
	Enemies   []Seen  // on the radar, nearest first
	Monomates int
	LastHeal  float64 // fraction the last Monomate restored; -1 unknown

	Dealt   int      // damage the server recorded this fight
	Kills   []string // enemies defeated this fight
	Combos  int      // combos swung this fight
	Landed  int      // combos that dealt damage
	PerHit  float64  // average damage of a combo that landed; 0 unknown
	Reach   float64  // world units a combo reaches
	History []string // the last few moves and what they came to, oldest first
	// Record is what each move has cost and gained so far this fight, and
	// Repeat how many times in a row the last move was chosen: every option
	// carries its price in units that compare (jevcraft: an unpriced option
	// wins by default, and a loop is as costly as a death).
	Record map[string]MoveStat
	Repeat int
	// Locked is true when the game's target box shows: an enemy is in
	// front and in reach, so a combo now goes to it.
	Locked bool
}

// MoveStat is one move's record in a fight.
type MoveStat struct {
	N      int     // times taken
	HPLost float64 // fraction of max HP lost while it was carried out
	Dealt  int     // damage dealt while it was carried out
}

// priced appends a move's record in this fight to its description.
func (in FightInputs) priced(key, desc string) string {
	r, ok := in.Record[key]
	if !ok || r.N == 0 {
		return desc + " Not tried yet this fight."
	}
	return desc + fmt.Sprintf(" This fight so far: taken %d times; %.0f%% of max HP lost and %d damage dealt while doing it.", r.N, r.HPLost*100, r.Dealt)
}

// Seen is an enemy on the radar.
type Seen struct {
	Dist    float64 `json:"dist"`    // world units
	Bearing string  `json:"bearing"` // relative to the camera: ahead, ahead-right, right ...
	X       float64 `json:"x"`       // world position
	Z       float64 `json:"z"`
}

// BuildFight builds one fight step's question.
func BuildFight(in FightInputs) Context {
	c := Context{Session: in.Session, Name: in.Name, Playable: true, Mode: "fight"}
	if len(in.Enemies) == 0 {
		c.Playable, c.Why = false, "no enemy on the radar"
		return c
	}
	sort.Slice(in.Enemies, func(i, j int) bool { return in.Enemies[i].Dist < in.Enemies[j].Dist })
	near := in.Enemies[0]
	reach := in.Reach
	if reach == 0 {
		reach = 45
	}
	inReach := 0
	for _, e := range in.Enemies {
		if e.Dist <= reach {
			inReach++
		}
	}

	hp := "unknown"
	if in.HP >= 0 {
		hp = fmt.Sprintf("%.0f%%", in.HP*100)
		if in.MaxHP > 0 {
			hp = fmt.Sprintf("%d of %d (%.0f%%)", int(math.Round(in.HP*float64(in.MaxHP))), in.MaxHP, in.HP*100)
		}
	}
	threats := make([]Threat, 0, len(in.Enemies))
	for _, e := range in.Enemies {
		threats = append(threats, Threat{Name: "enemy (radar dot)", Distance: int(e.Dist), Direction: e.Bearing, Group: "this fight"})
	}
	record := map[string]any{"secondsIn": math.Round(in.Seconds), "combosSwung": in.Combos, "combosThatLanded": in.Landed, "damageDealt": in.Dealt}
	if len(in.Kills) > 0 {
		record["defeated"] = strings.Join(in.Kills, ", ")
	}
	c.State = State{
		Goal:      "Win this fight: defeat the enemies around the character without dying, then carry on clearing the floor.",
		Character: map[string]any{"name": in.Name, "class": in.Class, "level": in.Level},
		Health: map[string]any{"hp": hp, "lostInLast3s": fmt.Sprintf("%.0f%%", in.HPLost3s*100),
			"source": "read off the HUD a moment ago"},
		Where:    map[string]any{"floor": in.Floor, "enemiesWithinReach": inReach, "enemiesOnRadar": len(in.Enemies)},
		Threats:  threats,
		RunClock: record,
	}
	if in.Monomates > 0 {
		c.State.Items = map[string]int{"Monomate": in.Monomates}
	}
	if len(in.History) > 0 {
		c.State.PreviousStance = map[string]any{"lastMoves": in.History}
		if in.Repeat > 1 {
			c.State.PreviousStance["sameMoveInARow"] = in.Repeat
		}
	}

	landed := "no combo swung yet this fight"
	if in.Combos > 0 {
		landed = fmt.Sprintf("%d of %d combos this fight landed", in.Landed, in.Combos)
		if in.PerHit > 0 {
			landed += fmt.Sprintf(", about %.0f damage each", in.PerHit)
		}
	}
	bite := "no HP lost in the last 3 s"
	if in.HPLost3s > 0 {
		bite = fmt.Sprintf("%.0f%% of max HP lost in the last 3 s", in.HPLost3s*100)
	}
	add := func(key, desc string, a Action, prior float64) {
		if key != "none_good" {
			desc = in.priced(key, desc)
		}
		c.Options = append(c.Options, Option{Key: key, Description: desc, Action: a, Prior: prior})
	}

	// The radar reading is rough (a few units a pixel), and a swing waits
	// for the game's own target box, so attack is offered a little past reach.
	if near.Dist <= reach*1.5 || in.Locked {
		aim := "The game shows no target box yet, so the character turns first and swings only if one appears in front"
		if in.Locked {
			aim = "The game's target box is up: an enemy is in front and in reach right now"
		}
		add("attack", fmt.Sprintf("Turn to the nearest enemy (%s, %d units) and swing a three-hit combo: about 1.3 s rooted in place. %s. %s. While swinging the character can't dodge (%s).",
			near.Bearing, int(near.Dist), aim, landed, bite), Action{Kind: "swing", X: near.X, Z: near.Z, Seconds: 1.3}, 0.5)
		if len(in.Enemies) > 1 && in.Enemies[1].Dist <= reach && in.Enemies[1].Bearing != near.Bearing {
			o := in.Enemies[1]
			add("attack_other", fmt.Sprintf("Turn to the other enemy in reach (%s, %d units) and swing a three-hit combo: about 1.3 s.", o.Bearing, int(o.Dist)),
				Action{Kind: "swing", X: o.X, Z: o.Z, Seconds: 1.3}, 0.1)
		}
	} else {
		run := math.Max(0.5, math.Min((near.Dist-reach/2)/RunSpeed, 1.2))
		add("close_in", fmt.Sprintf("Run toward the nearest enemy (%s, %d units away; a combo reaches about %d): about %.1f s.",
			near.Bearing, int(near.Dist), int(reach), run),
			Action{Kind: "step", X: near.X, Z: near.Z, Seconds: run}, 0.4)
	}
	// Away from the enemies' middle.
	var mx, mz float64
	for _, e := range in.Enemies {
		mx, mz = mx+e.X, mz+e.Z
	}
	mx, mz = mx/float64(len(in.Enemies)), mz/float64(len(in.Enemies))
	add("back_off", fmt.Sprintf("Run directly away from the enemies for about 1.2 s (about %d units). They follow: it buys a moment, not safety.", int(math.Round(1.2*RunSpeed))),
		Action{Kind: "step", X: mx, Z: mz, Seconds: 1.2, Target: Away}, 0.1)
	add("sidestep", fmt.Sprintf("Step sideways past the nearest enemy (%s) for about 0.5 s, out of the line of its attack.", near.Bearing),
		Action{Kind: "step", X: near.X, Z: near.Z, Seconds: 0.5, Target: Across}, 0.05)
	if in.Monomates > 0 && in.HP >= 0 && in.HP < 0.9 {
		heal := "how much it restores is not measured yet"
		if in.LastHeal > 0 {
			heal = fmt.Sprintf("the last one restored %.0f%% of max HP", in.LastHeal*100)
		}
		add("heal", fmt.Sprintf("Use a Monomate (%d left): about 1.5 s standing still; %s.", in.Monomates, heal), Action{Kind: "item", Seconds: 1.5}, 0.2)
	}
	add("wait", "Stand still for about 0.6 s and let the enemies come.", Action{Kind: "hold", Seconds: 0.6}, 0.05)
	add("none_good", "None of these is what a good player would do now.", Action{Kind: "hold", Seconds: 0.5}, 0)
	c.Facts = fmt.Sprintf("fight %d step %d", in.Fight, in.Step)
	return c
}
