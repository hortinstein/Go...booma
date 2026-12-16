package dashboard

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"bogoma/internal/jev"
)

// The Jev view's aggregates (GET /api/jev/stats), worked out from the
// decisions kept in memory: how fast and how sure Jev is, what it picks,
// where it found no good option (jevcraft's main lesson: a missing or
// mispriced option, not Jev's judgement, is the usual fault), repeats that
// could be a loop, and each fight step by step.

type jevStats struct {
	Kept      int                       `json:"kept"`
	Modes     map[string]int            `json:"modes"`
	Latency   map[string]int            `json:"latency_ms"` // p50, p95, max of asked decisions
	PerMinute float64                   `json:"per_minute"` // over the last 5 minutes
	NoneGood  int                       `json:"none_good"`
	Missing   []jevMissing              `json:"missing"` // the latest none_good answers
	Choices   map[string][]jevChoiceRow `json:"choices"` // by mode
	Streak    jevStreak                 `json:"streak"`
	Errors    int                       `json:"errors"`
	Kills     int                       `json:"kills"`
	Fights    []jevFight                `json:"fights"`
	Tiers     jevTiers                  `json:"tiers"`
}

// jevTiers sums up the three-tier loop (jevbot -strategist claude): Claude
// picks a standing goal, the pilot carries it out, Jev fights.
type jevTiers struct {
	ClaudeCalls int            `json:"claude_calls"`
	ClaudeUSD   float64        `json:"claude_usd"`
	ClaudeP50   int            `json:"claude_p50_ms"`
	PilotRuns   int            `json:"pilot_runs"`
	PilotFails  int            `json:"pilot_fails"`
	Asked       map[string]int `json:"asked"` // why Claude was asked: start, stuck, died, ...
	Goal        string         `json:"goal"`
	GoalWhy     string         `json:"goal_why"`
	GoalAsked   string         `json:"goal_asked"`
	GoalAt      time.Time      `json:"goal_at"`
}

type jevMissing struct {
	Time  time.Time `json:"time"`
	Mode  string    `json:"mode"`
	P     float64   `json:"p"`
	Taken string    `json:"taken"`
	Facts string    `json:"facts"`
}

type jevChoiceRow struct {
	Key   string  `json:"key"`
	N     int     `json:"n"`
	MeanP float64 `json:"mean_p"`
}

type jevStreak struct {
	Choice string `json:"choice"`
	N      int    `json:"n"`
	Mode   string `json:"mode"`
}

type jevFight struct {
	Run     string       `json:"run"`
	Fight   int          `json:"fight"`
	Name    string       `json:"name"`
	Start   time.Time    `json:"start"`
	Seconds float64      `json:"seconds"`
	Steps   []jevStepRow `json:"steps"`
	Dealt   int          `json:"dealt"`
	Kills   int          `json:"kills"`
	Swings  int          `json:"swings"`
	Landed  int          `json:"landed"`
}

type jevStepRow struct {
	T       float64 `json:"t"`  // seconds into the fight
	HP      float64 `json:"hp"` // HUD fraction, -1 unknown
	Choice  string  `json:"choice"`
	Taken   string  `json:"taken"`
	P       float64 `json:"p"`
	Enemies int     `json:"enemies"`
	Outcome string  `json:"outcome"`
	Ms      int     `json:"ms"`
}

var dealtRe = regexp.MustCompile(`dealt (\d+)`)
var defeatedRe = regexp.MustCompile(`defeated `)

func buildJevStats(list []jev.Decision, now time.Time) jevStats {
	s := jevStats{Kept: len(list), Modes: map[string]int{}, Latency: map[string]int{}, Choices: map[string][]jevChoiceRow{}}
	var lat, claudeLat []int
	s.Tiers.Asked = map[string]int{}
	type acc struct {
		n int
		p float64
	}
	choices := map[string]map[string]*acc{}
	fights := map[string]*jevFight{}
	var order []string
	run := jevStreak{}
	for _, d := range list {
		mode := d.Mode
		if mode == "" {
			mode = "plan"
		}
		s.Modes[mode]++
		switch d.By {
		case "claude":
			s.Tiers.ClaudeCalls++
			s.Tiers.ClaudeUSD += d.CostUSD
			claudeLat = append(claudeLat, d.LatencyMs)
			why := d.Asked
			if i := strings.IndexAny(why, ":"); i > 0 {
				why = why[:i]
			}
			if strings.HasPrefix(why, "the goal") {
				why = "goal no longer offered"
			}
			if strings.Contains(why, "died") {
				why = "died"
			}
			s.Tiers.Asked[why]++
			if d.Error == "" && d.Taken != "" {
				s.Tiers.Goal, s.Tiers.GoalWhy, s.Tiers.GoalAsked, s.Tiers.GoalAt = d.Taken, d.Why, d.Asked, d.Time
			}
		case "pilot":
			s.Tiers.PilotRuns++
			for _, w := range []string{"stalled", "gave up", "blocked", "lost position", "no enemy on the radar"} {
				if strings.Contains(d.Outcome, w) {
					s.Tiers.PilotFails++
					break
				}
			}
			continue // no question was asked: not a choice, not a repeat
		}
		if d.Error != "" {
			s.Errors++
			continue
		}
		if d.By == "jev" || d.By == "stand-in" {
			lat = append(lat, d.LatencyMs)
		}
		if now.Sub(d.Time) <= 5*time.Minute {
			s.PerMinute += 1.0 / 5
		}
		if d.Choice != "" {
			if choices[mode] == nil {
				choices[mode] = map[string]*acc{}
			}
			a := choices[mode][d.Choice]
			if a == nil {
				a = &acc{}
				choices[mode][d.Choice] = a
			}
			a.n++
			a.p += d.Probabilities[d.Choice]
			if d.Choice == run.Choice && mode == run.Mode {
				run.N++
			} else {
				run = jevStreak{Choice: d.Choice, N: 1, Mode: mode}
			}
			if run.N > s.Streak.N {
				s.Streak = run
			}
		}
		if d.Choice == "none_good" {
			s.NoneGood++
			s.Missing = append(s.Missing, jevMissing{Time: d.Time, Mode: mode, P: d.Probabilities["none_good"], Taken: d.Taken, Facts: d.Facts})
		}
		s.Kills += len(defeatedRe.FindAllString(d.Outcome, -1))
		if mode != "fight" {
			continue
		}
		id := d.Run + "/" + strconv.Itoa(d.Fight)
		f := fights[id]
		if f == nil {
			f = &jevFight{Run: d.Run, Fight: d.Fight, Name: d.Name, Start: d.Time}
			fights[id] = f
			order = append(order, id)
		}
		hp, enemies := -1.0, 0
		if d.Sight != nil {
			hp, enemies = d.Sight.HP, len(d.Sight.Blips)
		}
		f.Seconds = d.Time.Sub(f.Start).Seconds()
		f.Steps = append(f.Steps, jevStepRow{T: f.Seconds, HP: hp, Choice: d.Choice, Taken: d.Taken, P: d.Probabilities[d.Choice], Enemies: enemies, Outcome: d.Outcome, Ms: d.LatencyMs})
		for _, m := range dealtRe.FindAllStringSubmatch(d.Outcome, -1) {
			n, _ := strconv.Atoi(m[1])
			f.Dealt += n
		}
		f.Kills += len(defeatedRe.FindAllString(d.Outcome, -1))
		if d.Taken == "attack" || d.Taken == "attack_other" {
			f.Swings++
			if dealtRe.MatchString(d.Outcome) {
				f.Landed++
			}
		}
	}
	if len(s.Missing) > 8 {
		s.Missing = s.Missing[len(s.Missing)-8:]
	}
	for mode, m := range choices {
		for k, a := range m {
			s.Choices[mode] = append(s.Choices[mode], jevChoiceRow{Key: k, N: a.n, MeanP: a.p / float64(a.n)})
		}
		sort.Slice(s.Choices[mode], func(i, j int) bool { return s.Choices[mode][i].N > s.Choices[mode][j].N })
	}
	if len(lat) > 0 {
		sort.Ints(lat)
		s.Latency["p50"], s.Latency["p95"], s.Latency["max"] = lat[len(lat)/2], lat[min(len(lat)-1, len(lat)*95/100)], lat[len(lat)-1]
	}
	if len(claudeLat) > 0 {
		sort.Ints(claudeLat)
		s.Tiers.ClaudeP50 = claudeLat[len(claudeLat)/2]
	}
	if len(order) > 8 {
		order = order[len(order)-8:]
	}
	for _, id := range order {
		s.Fights = append(s.Fights, *fights[id])
	}
	return s
}

// GET /api/jev/stats
func (d *Dashboard) jevStatsHandler(w http.ResponseWriter, r *http.Request) {
	d.jevLoad()
	d.jev.mu.Lock()
	list := append([]jev.Decision{}, d.jev.decisions...)
	d.jev.mu.Unlock()
	writeJSON(w, http.StatusOK, buildJevStats(list, time.Now()))
}

// GET /api/jev/latest: the newest decision only (the live panel polls it).
func (d *Dashboard) jevLatest(w http.ResponseWriter, r *http.Request) {
	d.jevLoad()
	d.jev.mu.Lock()
	var dec *jev.Decision
	if n := len(d.jev.decisions); n > 0 {
		c := d.jev.decisions[n-1]
		dec = &c
	}
	d.jev.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"decision": dec})
}

// jevLoad reads the flight record's newest days back into memory once, so
// the view survives a server restart.
func (d *Dashboard) jevLoad() {
	d.jev.load.Do(func() {
		if d.dataDir == "" {
			return
		}
		files, _ := filepath.Glob(filepath.Join(d.dataDir, "jev", "*.jsonl"))
		sort.Strings(files)
		if len(files) > 2 {
			files = files[len(files)-2:]
		}
		var list []jev.Decision
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			for _, line := range bytes.Split(b, []byte("\n")) {
				var dec jev.Decision
				if len(line) > 0 && json.Unmarshal(line, &dec) == nil {
					list = append(list, dec)
				}
			}
		}
		if len(list) > jevKeep {
			list = list[len(list)-jevKeep:]
		}
		d.jev.mu.Lock()
		defer d.jev.mu.Unlock()
		d.jev.decisions = append(list, d.jev.decisions...)
		t := &d.jev.totals
		if t.By == nil {
			t.By = map[string]int{}
		}
		for i, dec := range list {
			if i == 0 && (t.First.IsZero() || dec.Time.Before(t.First)) {
				t.First = dec.Time
			}
			t.Decisions++
			if dec.By == "jev" || dec.By == "stand-in" {
				t.Asked++
			}
			t.Tokens += dec.Tokens
			t.CostUSD += dec.CostUSD
			t.By[dec.By]++
			if dec.Time.After(t.Last) {
				t.Last = dec.Time
			}
		}
	})
}
