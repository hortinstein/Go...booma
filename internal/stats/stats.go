// Package stats keeps persistent per-character statistics: time online and
// in games, time and distance per floor, enemies hit and defeated by kind,
// damage, deaths, levels, the last inventory seen, and a log of what
// happened. Characters are keyed by guild card number, which BoGoma derives
// from the character's identity, so it is the same on every login.
//
// Everything lives in the data directory:
//
//	players/<gc>.json   the profile (rewritten when it changes)
//	players/<gc>.jsonl  one JSON event per line, appended
//
// The world calls the Store from its event points; the Store never calls
// back into the world.
package stats

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bogoma/internal/gamedata"
	"bogoma/internal/protocol"
)

// Profile is one character's lifetime record.
type Profile struct {
	GuildCard uint32    `json:"guild_card"`
	Name      string    `json:"name"`
	Class     string    `json:"class"`
	SectionID string    `json:"section_id"`
	Level     uint32    `json:"level"`
	EXP       uint32    `json:"exp"`
	Meseta    uint32    `json:"meseta"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`

	Sessions      int                `json:"sessions"`
	OnlineSeconds float64            `json:"online_seconds"`
	GameSeconds   float64            `json:"game_seconds"`
	FloorSeconds  map[string]float64 `json:"floor_seconds"`  // in games, by floor name
	Distance      float64            `json:"distance"`       // world units moved in games
	FloorDistance map[string]float64 `json:"floor_distance"` // by floor name
	GamesJoined   int                `json:"games_joined"`
	GamesCreated  int                `json:"games_created"`

	Kills       map[string]int `json:"kills"`       // by enemy name
	Encountered map[string]int `json:"encountered"` // enemies hit at least once, by name
	DamageDealt int            `json:"damage_dealt"`
	Hits        int            `json:"hits"`
	DamageTaken int            `json:"damage_taken"`
	TimesHit    int            `json:"times_hit"`
	Deaths      int            `json:"deaths"`
	LevelUps    int            `json:"level_ups"` // seen by this server

	Inventory   []gamedata.Described `json:"inventory"`
	InventoryAt time.Time            `json:"inventory_at"`
	ItemsGained int                  `json:"items_gained"`
	ItemsLost   int                  `json:"items_lost"`
	ItemsSeen   map[string]int       `json:"items_seen"`   // item code -> times newly seen in the inventory
	PickedUp    int                  `json:"picked_up"`    // items picked up (6x59), meseta not counted
	MesetaFound int                  `json:"meseta_found"` // meseta picked up
	PickedFrom  map[string]int       `json:"picked_from"`  // pickups by where the item came from (enemy name, "box", a player)

	Online bool `json:"online"` // filled in by views
}

// Event is one line of a character's log.
type Event struct {
	Time   time.Time `json:"t"`
	Kind   string    `json:"kind"` // login, logout, join, leave, floor, kill, death, level, gained, lost, meseta, pickup
	Room   string    `json:"room,omitempty"`
	Floor  string    `json:"floor,omitempty"`
	Name   string    `json:"name,omitempty"` // enemy or item
	Amount float64   `json:"amount,omitempty"`
	Detail string    `json:"detail,omitempty"`
}

// live is what the Store tracks while a character is connected.
type live struct {
	since     time.Time // session start
	gameSince time.Time // zero outside games
	room      string
	floor     string
	floorAt   time.Time
	hit       map[uint32]map[int]bool // per game room: enemy indexes already counted
	picked    []pickup                // picked up since the last character data, not yet seen in it
}

// pickup is an item picked up and not yet matched to an inventory change.
type pickup struct {
	item   gamedata.Described
	source string
	floor  string
}

// maxPending bounds the pickups waiting for character data.
const maxPending = 64

// Store holds the profiles. Its methods are safe for concurrent use and
// do nothing for guild card 0 (a client before login).
type Store struct {
	dir     string
	catalog func() *gamedata.Catalog
	mu      sync.Mutex
	p       map[uint32]*Profile
	live    map[uint32]*live
	dirty   map[uint32]bool
	stop    chan struct{}
	done    chan struct{}
	now     func() time.Time
}

// Open loads the profiles under dir (created if missing) and starts
// saving changed ones every interval. catalog names inventory items; it
// may return nil (no game data yet).
func Open(dir string, catalog func() *gamedata.Catalog, interval time.Duration) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, catalog: catalog, p: map[uint32]*Profile{}, live: map[uint32]*live{}, dirty: map[uint32]bool{},
		stop: make(chan struct{}), done: make(chan struct{}), now: time.Now}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		gc, err := strconv.ParseUint(strings.TrimSuffix(e.Name(), ".json"), 10, 32)
		if err != nil || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		p := &Profile{}
		if err := json.Unmarshal(b, p); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		p.GuildCard = uint32(gc)
		p.init()
		s.p[p.GuildCard] = p
	}
	if interval <= 0 {
		interval = 30 * time.Second
	}
	go s.flusher(interval)
	return s, nil
}

func (p *Profile) init() {
	if p.FloorSeconds == nil {
		p.FloorSeconds = map[string]float64{}
	}
	if p.FloorDistance == nil {
		p.FloorDistance = map[string]float64{}
	}
	if p.Kills == nil {
		p.Kills = map[string]int{}
	}
	if p.Encountered == nil {
		p.Encountered = map[string]int{}
	}
	if p.ItemsSeen == nil {
		p.ItemsSeen = map[string]int{}
	}
	if p.PickedFrom == nil {
		p.PickedFrom = map[string]int{}
	}
}

func (s *Store) flusher(every time.Duration) {
	defer close(s.done)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			s.Flush()
		case <-s.stop:
			return
		}
	}
}

// Close ends every open session (crediting its time), saves and stops.
func (s *Store) Close() error {
	s.mu.Lock()
	for gc := range s.live {
		s.logoutLocked(gc, "server stopped")
	}
	s.mu.Unlock()
	close(s.stop)
	<-s.done
	return s.Flush()
}

// Flush writes changed profiles.
func (s *Store) Flush() error {
	s.mu.Lock()
	var out []Profile
	for gc := range s.dirty {
		out = append(out, s.copyLocked(gc, false))
	}
	s.dirty = map[uint32]bool{}
	s.mu.Unlock()
	var first error
	for _, p := range out {
		b, err := json.MarshalIndent(p, "", "  ")
		if err == nil {
			path := filepath.Join(s.dir, fmt.Sprint(p.GuildCard)+".json")
			tmp := path + ".tmp"
			if err = os.WriteFile(tmp, b, 0o644); err == nil {
				err = os.Rename(tmp, path)
			}
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

// profile returns gc's profile, creating it. Caller holds mu.
func (s *Store) profile(gc uint32) *Profile {
	p := s.p[gc]
	if p == nil {
		p = &Profile{GuildCard: gc, FirstSeen: s.now().UTC()}
		p.init()
		s.p[gc] = p
	}
	s.dirty[gc] = true
	return p
}

// logLocked appends ev to gc's log. Caller holds mu (keeps lines ordered).
func (s *Store) logLocked(gc uint32, ev Event) {
	ev.Time = s.now().UTC()
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(s.dir, fmt.Sprint(gc)+".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	f.Write(append(b, '\n'))
	f.Close()
}

// ---------------------------------------------------------------------------
// Event points (called by the world)

// Character records 61/98 character data: who the character is, its level,
// meseta and inventory. The first one of a connection starts a session.
func (s *Store) Character(gc uint32, c protocol.Character) {
	if gc == 0 {
		return
	}
	cat := s.catalog()
	inv := make([]gamedata.Described, 0, len(c.Items))
	for _, it := range c.Items {
		d := cat.Describe(it.Data1)
		d.Equipped = it.Equipped
		inv = append(inv, d)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.profile(gc)
	now := s.now()
	if s.live[gc] == nil {
		s.live[gc] = &live{since: now}
		p.Sessions++
		s.logLocked(gc, Event{Kind: "login", Detail: fmt.Sprintf("%s Lv.%d %s", c.ClassName(), c.Level, c.SectionIDName())})
	}
	if p.Level != 0 && c.Level > p.Level {
		p.LevelUps += int(c.Level - p.Level)
		s.logLocked(gc, Event{Kind: "level", Amount: float64(c.Level), Detail: fmt.Sprintf("Lv.%d -> Lv.%d", p.Level, c.Level)})
	}
	if p.InventoryAt != (time.Time{}) && c.Meseta != p.Meseta {
		s.logLocked(gc, Event{Kind: "meseta", Amount: float64(int64(c.Meseta) - int64(p.Meseta)), Detail: fmt.Sprintf("%d -> %d", p.Meseta, c.Meseta)})
	}
	// Inventory changes, by item (name and detail) as a multiset: the
	// client renumbers items between games, so ids don't line up.
	if p.InventoryAt != (time.Time{}) {
		gained, lost := diff(p.Inventory, inv)
		l := s.live[gc]
		for _, d := range gained {
			p.ItemsGained++
			detail := d.Detail
			if pk, ok := l.match(d); ok {
				detail = strings.TrimSpace(detail + " " + fmt.Sprintf("(picked up from %s on %s)", pk.source, pk.floor))
			}
			s.logLocked(gc, Event{Kind: "gained", Name: d.Name, Detail: detail})
		}
		l.picked = nil // whatever is left was used, sold or dropped again before this snapshot
		for _, d := range lost {
			p.ItemsLost++
			s.logLocked(gc, Event{Kind: "lost", Name: d.Name, Detail: d.Detail})
		}
		for _, d := range gained {
			p.ItemsSeen[d.Code]++
		}
	} else {
		for _, d := range inv {
			p.ItemsSeen[d.Code]++
		}
	}
	p.Name, p.Class, p.SectionID = c.Name, c.ClassName(), c.SectionIDName()
	p.Level, p.EXP, p.Meseta = c.Level, c.EXP, c.Meseta
	p.Inventory, p.InventoryAt = inv, now.UTC()
	p.LastSeen = now.UTC()
}

func itemKey(d gamedata.Described) string { return d.Code + "|" + d.Name + "|" + d.Detail }

// diff returns the items in b missing from a (gained) and in a missing
// from b (lost). A stack whose count changed shows as one lost, one gained.
func diff(a, b []gamedata.Described) (gained, lost []gamedata.Described) {
	count := map[string]int{}
	for _, d := range a {
		count[itemKey(d)]++
	}
	for _, d := range b {
		k := itemKey(d)
		if count[k] > 0 {
			count[k]--
		} else {
			gained = append(gained, d)
		}
	}
	for _, d := range a {
		k := itemKey(d)
		if count[k] > 0 {
			count[k]--
			lost = append(lost, d)
		}
	}
	return gained, lost
}

// match removes and returns the pickup that explains gaining d: the same
// item, or failing that the same kind of item (a picked-up stack merges with
// one already held, which changes its count).
func (l *live) match(d gamedata.Described) (pickup, bool) {
	for pass := 0; pass < 2; pass++ {
		for i, pk := range l.picked {
			if (pass == 0 && itemKey(pk.item) == itemKey(d)) || (pass == 1 && pk.item.Code == d.Code) {
				l.picked = append(l.picked[:i], l.picked[i+1:]...)
				return pk, true
			}
		}
	}
	return pickup{}, false
}

// PickedUp records picking an item up in a game. amount is the meseta for
// a pile of meseta. The item is matched with an inventory gain when the
// next character data arrives.
func (s *Store) PickedUp(gc uint32, item gamedata.Described, amount int, source, floor string) {
	if gc == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.profile(gc)
	p.PickedFrom[source]++
	if item.Kind == "Meseta" {
		p.MesetaFound += amount
		s.logLocked(gc, Event{Kind: "pickup", Name: "Meseta", Amount: float64(amount), Floor: floor, Detail: "from " + source})
		return
	}
	p.PickedUp++
	s.logLocked(gc, Event{Kind: "pickup", Name: item.Name, Floor: floor, Detail: strings.TrimSpace(item.Detail + " from " + source)})
	if l := s.live[gc]; l != nil {
		l.picked = append(l.picked, pickup{item: item, source: source, floor: floor})
		if len(l.picked) > maxPending {
			l.picked = l.picked[len(l.picked)-maxPending:]
		}
	}
}

// Joined records entering a lobby or game.
func (s *Store) Joined(gc uint32, room string, game, created bool, floor string) {
	if gc == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.live[gc]
	if l == nil {
		return // no character data yet
	}
	s.leaveLocked(gc, l)
	p := s.profile(gc)
	l.room = room
	if game {
		now := s.now()
		l.gameSince, l.floor, l.floorAt = now, floor, now
		p.GamesJoined++
		if created {
			p.GamesCreated++
		}
		s.logLocked(gc, Event{Kind: "join", Room: room, Detail: map[bool]string{true: "created", false: "joined"}[created]})
	}
}

// Left records leaving the current room.
func (s *Store) Left(gc uint32) {
	if gc == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.live[gc]; l != nil {
		s.leaveLocked(gc, l)
	}
}

// leaveLocked credits game and floor time and closes the game.
func (s *Store) leaveLocked(gc uint32, l *live) {
	if l.gameSince.IsZero() {
		l.room = ""
		return
	}
	p := s.profile(gc)
	now := s.now()
	s.floorTimeLocked(p, l, now)
	secs := now.Sub(l.gameSince).Seconds()
	p.GameSeconds += secs
	s.logLocked(gc, Event{Kind: "leave", Room: l.room, Amount: secs})
	l.gameSince, l.room, l.floor = time.Time{}, "", ""
}

func (s *Store) floorTimeLocked(p *Profile, l *live, now time.Time) {
	if l.floor != "" && !l.floorAt.IsZero() {
		p.FloorSeconds[l.floor] += now.Sub(l.floorAt).Seconds()
	}
	l.floorAt = now
}

// Floor records moving to another floor inside a game.
func (s *Store) Floor(gc uint32, floor string) {
	if gc == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.live[gc]
	if l == nil || l.gameSince.IsZero() || floor == l.floor {
		return
	}
	p := s.profile(gc)
	s.floorTimeLocked(p, l, s.now())
	l.floor = floor
	s.logLocked(gc, Event{Kind: "floor", Room: l.room, Floor: floor})
}

// Moved adds distance walked or run on a floor.
func (s *Store) Moved(gc uint32, floor string, d float64) {
	if gc == 0 || d <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.live[gc]; l == nil || l.gameSince.IsZero() {
		return
	}
	p := s.profile(gc)
	p.Distance += d
	p.FloorDistance[floor] += d
}

// EnemyHit records damage to an enemy: room identifies the game, index the
// enemy within it (so it counts as encountered once), enemy its name ("" if
// unknown).
func (s *Store) EnemyHit(gc, room uint32, index int, enemy, floor string, damage int, killed bool) {
	if gc == 0 {
		return
	}
	if enemy == "" {
		enemy = "Unknown enemy"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.profile(gc)
	if damage > 0 {
		p.DamageDealt += damage
		p.Hits++
	}
	if l := s.live[gc]; l != nil {
		if l.hit == nil {
			l.hit = map[uint32]map[int]bool{}
		}
		if l.hit[room] == nil {
			l.hit = map[uint32]map[int]bool{room: {}} // keep only the current game
		}
		if !l.hit[room][index] {
			l.hit[room][index] = true
			p.Encountered[enemy]++
		}
	}
	if killed {
		p.Kills[enemy]++
		s.logLocked(gc, Event{Kind: "kill", Name: enemy, Floor: floor, Detail: fmt.Sprintf("enemy #%d", index)})
	}
}

// Hurt records damage taken.
func (s *Store) Hurt(gc uint32, damage int) {
	if gc == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.profile(gc)
	p.TimesHit++
	p.DamageTaken += damage
}

// Died records a death.
func (s *Store) Died(gc uint32, floor string) {
	if gc == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.profile(gc).Deaths++
	s.logLocked(gc, Event{Kind: "death", Floor: floor})
}

// Logout ends gc's session.
func (s *Store) Logout(gc uint32) {
	if gc == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logoutLocked(gc, "")
}

func (s *Store) logoutLocked(gc uint32, why string) {
	l := s.live[gc]
	if l == nil {
		return
	}
	s.leaveLocked(gc, l)
	p := s.profile(gc)
	secs := s.now().Sub(l.since).Seconds()
	p.OnlineSeconds += secs
	p.LastSeen = s.now().UTC()
	delete(s.live, gc)
	s.logLocked(gc, Event{Kind: "logout", Amount: secs, Detail: why})
}

// ---------------------------------------------------------------------------
// Views

// copyLocked returns a deep enough copy of gc's profile; with running set,
// open sessions' time so far is included.
func (s *Store) copyLocked(gc uint32, running bool) Profile {
	src := s.p[gc]
	p := *src
	p.FloorSeconds = cloneMap(src.FloorSeconds)
	p.FloorDistance = cloneMap(src.FloorDistance)
	p.Kills = cloneMap(src.Kills)
	p.Encountered = cloneMap(src.Encountered)
	p.ItemsSeen = cloneMap(src.ItemsSeen)
	p.PickedFrom = cloneMap(src.PickedFrom)
	p.Inventory = append([]gamedata.Described(nil), src.Inventory...)
	if l := s.live[gc]; l != nil {
		p.Online = true
		if running {
			now := s.now()
			p.OnlineSeconds += now.Sub(l.since).Seconds()
			if !l.gameSince.IsZero() {
				p.GameSeconds += now.Sub(l.gameSince).Seconds()
				if l.floor != "" {
					p.FloorSeconds[l.floor] += now.Sub(l.floorAt).Seconds()
				}
			}
		}
	}
	return p
}

func cloneMap[V any](m map[string]V) map[string]V {
	out := make(map[string]V, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Profiles returns every profile, most recently seen first, with running
// sessions counted so far.
func (s *Store) Profiles() []Profile {
	s.mu.Lock()
	out := make([]Profile, 0, len(s.p))
	for gc := range s.p {
		out = append(out, s.copyLocked(gc, true))
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen.After(out[j].LastSeen) })
	return out
}

// Profile returns one profile.
func (s *Store) Profile(gc uint32) (Profile, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.p[gc] == nil {
		return Profile{}, false
	}
	return s.copyLocked(gc, true), true
}

// Log returns gc's last n log events, oldest first.
func (s *Store) Log(gc uint32, n int) ([]Event, error) {
	b, err := os.ReadFile(filepath.Join(s.dir, fmt.Sprint(gc)+".jsonl"))
	if os.IsNotExist(err) {
		return []Event{}, nil
	}
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if n > 0 && len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := make([]Event, 0, len(lines))
	for _, l := range lines {
		var e Event
		if json.Unmarshal([]byte(l), &e) == nil {
			out = append(out, e)
		}
	}
	return out, nil
}

// Totals sums every profile's kills and encounters by enemy, and how many
// characters have held each item code.
type Totals struct {
	Kills       map[string]int `json:"kills"`
	Encountered map[string]int `json:"encountered"`
	ItemHolders map[string]int `json:"item_holders"` // item code -> characters that have had it
}

func (s *Store) Totals() Totals {
	t := Totals{Kills: map[string]int{}, Encountered: map[string]int{}, ItemHolders: map[string]int{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.p {
		for k, v := range p.Kills {
			t.Kills[k] += v
		}
		for k, v := range p.Encountered {
			t.Encountered[k] += v
		}
		for k := range p.ItemsSeen {
			t.ItemHolders[k]++
		}
	}
	return t
}
