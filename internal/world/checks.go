package world

import (
	"fmt"
	"time"

	"bogoma/internal/gamedata"
	"bogoma/internal/obs"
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
	Check     string    `json:"check"`    // damage, movement…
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
