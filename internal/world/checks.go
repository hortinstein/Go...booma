package world

import (
	"fmt"
	"math"
	"sort"
	"time"

	"bogoma/internal/gamedata"
	"bogoma/internal/obs"
	"bogoma/internal/protocol"
)

// Checks: things a client reported that the game's own numbers say are
// unlikely. PSO v2 trusts the client with combat, so the server can only
// compare what it is told with what it knows (enemy HP from the disc's
// battle parameters). A flag is a reason to look, not proof: each one says
// what else could explain it.

// Flag is one suspicious report.
type Flag struct {
	Time      time.Time `json:"time"`
	Session   int       `json:"session_id"`
	Player    string    `json:"player"`
	GuildCard uint32    `json:"guild_card"`
	Check     string    `json:"check"`    // damage, movement, item
	Severity  int       `json:"severity"` // 1 worth a look, 2 suspicious, 3 very unlikely
	Room      string    `json:"room"`
	RoomID    uint32    `json:"room_id,omitempty"`
	Detail    string    `json:"detail"`
	Innocent  string    `json:"innocent,omitempty"` // what else could explain it
}

const maxFlags = 500

var flagCount = obs.NewCounter("bogoma_checks_flagged_total", "Reports flagged by the server's checks, by check.", "check")

// SetEnemyStats supplies the disc's enemy stats (HP for the damage check).
func (w *World) SetEnemyStats(s *gamedata.EnemyStatsFile) { w.enemyStats.Store(s) }

// Flags returns the recorded flags, oldest first.
func (w *World) Flags() []Flag {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return append([]Flag(nil), w.flags...)
}

// flagLocked records a flag against p (w.mu held).
func (w *World) flagLocked(p *Player, f Flag) {
	f.Time, f.Session, f.Player, f.GuildCard = time.Now(), p.SessionID, p.Name(), p.GuildCard
	if p.room != nil {
		f.Room, f.RoomID = p.room.Label(), p.room.ID
	}
	w.flags = append(w.flags, f)
	if len(w.flags) > maxFlags {
		w.flags = w.flags[len(w.flags)-maxFlags:]
	}
	flagCount.Inc(f.Check)
	w.eventLocked(p, "check", obs.A("check", f.Check), obs.A("detail", f.Detail))
	go w.Broker.Publish(EvCheck, f)
}

// checkDamageLocked compares an enemy's reported damage with its HP.
// before is the damage reported before this hit.
func (w *World) checkDamageLocked(p *Player, r *Room, index uint16, before, total int, killed bool) {
	st := w.enemyStats.Load()
	if st == nil {
		return
	}
	kind, ok := w.enemyKindLocked(r, int(index))
	if !ok {
		return
	}
	s, ok := st.For(kind, int(r.Difficulty))
	if !ok || s.HP <= 0 {
		return
	}
	name := w.enemies.Load().Name(kind, r.Difficulty == 3)
	diff := difficultyName(r.Difficulty)
	switch {
	case killed && total < s.HP*9/10:
		sev := 2
		if total < s.HP/4 {
			sev = 3
		}
		w.flagLocked(p, Flag{Check: "damage", Severity: sev,
			Detail:   fmt.Sprintf("killed %s #%d (HP %d on %s) after %d damage was reported", name, index, s.HP, diff, total),
			Innocent: "Instant-death attacks (the Hell special, Megid) kill without dealing full damage; a lost packet can hide earlier hits."})
	case !killed && before < s.HP*3/2 && total >= s.HP*3/2:
		w.flagLocked(p, Flag{Check: "damage", Severity: 1,
			Detail:   fmt.Sprintf("%s #%d (HP %d on %s) has taken %d damage and is still alive", name, index, s.HP, diff, total),
			Innocent: "The game may have changed the enemy's stats (quests can), or the client counts this enemy differently."})
	}
}

// Movement. Positions come from the movement subcommands (roommap.go). In
// recordings of real Dreamcast play, nobody covered more than about 32 world
// units a second over a second or more, and no step on one floor jumped more
// than 100 units (telepipes, warps and deaths change floor). So:
const (
	teleportDist  = 250  // world units in one report, on one floor
	speedLimit    = 70.0 // world units a second, over speedWindow: twice the fastest seen
	speedWindow   = 1500 * time.Millisecond
	moveFlagEvery = 30 * time.Second // per player and check
)

// checkNow is the movement check's clock (tests replace it).
var checkNow = time.Now

// moveRef is where a player was at the start of the speed window.
type moveRef struct {
	t    time.Time
	x, z float32
	ok   bool
}

// checkMoveLocked looks at a position report on the floor p was already on
// (p.X, p.Z are the previous report). Caller holds w.mu.
func (w *World) checkMoveLocked(p *Player, pos protocol.Position) {
	now := checkNow()
	step := math.Hypot(float64(pos.X-p.X), float64(pos.Z-p.Z))
	if step > teleportDist {
		if w.limitLocked(p, "teleport", now) {
			w.flagLocked(p, Flag{Check: "movement", Severity: 2,
				Detail:   fmt.Sprintf("jumped %.0f units on %s in one position report (%s)", step, protocol.FloorName(p.Floor), subName(pos)),
				Innocent: "Quest scripts can move players, and a burst of lost packets on a bad connection looks like a jump."})
		}
		p.mv = moveRef{t: now, x: pos.X, z: pos.Z, ok: true}
		return
	}
	if !p.mv.ok {
		p.mv = moveRef{t: now, x: pos.X, z: pos.Z, ok: true}
		return
	}
	dt := now.Sub(p.mv.t)
	if dt < speedWindow {
		return
	}
	d := math.Hypot(float64(pos.X-p.mv.x), float64(pos.Z-p.mv.z))
	if v := d / dt.Seconds(); v > speedLimit && dt < 4*speedWindow && w.limitLocked(p, "speed", now) {
		w.flagLocked(p, Flag{Check: "movement", Severity: 1,
			Detail:   fmt.Sprintf("moved %.0f units on %s in %.1fs: %.0f units/s, the fastest real play seen is about 32", d, protocol.FloorName(p.Floor), dt.Seconds(), v),
			Innocent: "Packets held up by the network and then delivered together make normal running look fast."})
	}
	p.mv = moveRef{t: now, x: pos.X, z: pos.Z, ok: true}
}

func subName(pos protocol.Position) string {
	if pos.Floor >= 0 {
		return "a set-position report"
	}
	return "a walk/run report"
}

// limitLocked reports whether check may flag p now, and if so starts its
// quiet period.
func (w *World) limitLocked(p *Player, check string, now time.Time) bool {
	if t, ok := p.flagged[check]; ok && now.Sub(t) < moveFlagEvery {
		return false
	}
	if p.flagged == nil {
		p.flagged = map[string]time.Time{}
	}
	p.flagged[check] = now
	return true
}

// SessionRisk sums up one connection's flags.
type SessionRisk struct {
	Session   int          `json:"session_id"`
	Player    string       `json:"player"`
	GuildCard uint32       `json:"guild_card"`
	Online    bool         `json:"online"`
	Score     int          `json:"score"` // 0-100
	Flags     int          `json:"flags"`
	First     time.Time    `json:"first"`
	Last      time.Time    `json:"last"`
	Reasons   []RiskReason `json:"reasons"`
}

// RiskReason is one kind of flag on a session.
type RiskReason struct {
	Check    string `json:"check"`
	Severity int    `json:"severity"`
	Count    int    `json:"count"`
	Example  string `json:"example"`
	Points   int    `json:"points"` // what it added to the score
}

// riskWeight is how much one flag of a severity moves the score: each flag
// takes this share of the distance left to 100, so many weak flags add up
// but never reach certainty, and one strong flag counts for more than
// several weak ones.
var riskWeight = [4]float64{0, 0.08, 0.25, 0.5}

// Risk scores every session that has a flag, highest first.
func (w *World) Risk() []SessionRisk {
	w.mu.RLock()
	defer w.mu.RUnlock()
	by := map[int]*SessionRisk{}
	reasons := map[int]map[[2]any]*RiskReason{}
	var order []int
	for _, f := range w.flags {
		r := by[f.Session]
		if r == nil {
			r = &SessionRisk{Session: f.Session, Player: f.Player, GuildCard: f.GuildCard, First: f.Time}
			by[f.Session] = r
			reasons[f.Session] = map[[2]any]*RiskReason{}
			order = append(order, f.Session)
		}
		r.Flags++
		r.Last = f.Time
		k := [2]any{f.Check, f.Severity}
		rr := reasons[f.Session][k]
		if rr == nil {
			rr = &RiskReason{Check: f.Check, Severity: f.Severity, Example: f.Detail}
			reasons[f.Session][k] = rr
		}
		rr.Count++
	}
	out := make([]SessionRisk, 0, len(order))
	for _, s := range order {
		r := by[s]
		_, r.Online = w.players[s]
		for _, rr := range reasons[s] {
			r.Reasons = append(r.Reasons, *rr)
		}
		// Strongest reasons first; each takes its share of what is left.
		sort.Slice(r.Reasons, func(i, j int) bool {
			a, b := r.Reasons[i], r.Reasons[j]
			if a.Severity != b.Severity {
				return a.Severity > b.Severity
			}
			return a.Count > b.Count
		})
		left := 1.0
		for i := range r.Reasons {
			rr := &r.Reasons[i]
			sev := min(max(rr.Severity, 1), 3)
			before := left
			left *= math.Pow(1-riskWeight[sev], float64(rr.Count))
			rr.Points = int(math.Round(100 * (before - left)))
		}
		r.Score = int(math.Round(100 * (1 - left)))
		out = append(out, *r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Last.After(out[j].Last)
	})
	return out
}
