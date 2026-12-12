package dashboard

import (
	"net/http"
	"sort"
	"strconv"
	"time"

	"bogoma/internal/recording"
	"bogoma/internal/stats"
	"bogoma/internal/world"
)

// Overview is the landing page: the server right now, and totals across
// every character's lifetime record.
type Overview struct {
	Now struct {
		Players       int    `json:"players"` // real clients (not mock bots)
		Bots          int    `json:"bots"`
		InGames       int    `json:"in_games"`
		Games         int    `json:"games"`
		Lobbies       int    `json:"lobbies_in_use"`
		Uptime        string `json:"uptime"`
		PacketsPerSec uint64 `json:"packets_per_sec"`
		PacketsTotal  uint64 `json:"packets_total"`
		BytesTotal    uint64 `json:"bytes_total"`
		Watchers      int    `json:"dashboard_viewers"`
	} `json:"now"`
	Lifetime struct {
		Characters    int     `json:"characters"`
		Sessions      int     `json:"sessions"`
		OnlineSeconds float64 `json:"online_seconds"`
		GameSeconds   float64 `json:"game_seconds"`
		Distance      float64 `json:"distance"`
		GamesCreated  int     `json:"games_created"`
		GamesJoined   int     `json:"games_joined"`
		Kills         int     `json:"kills"`
		DamageDealt   int     `json:"damage_dealt"`
		DamageTaken   int     `json:"damage_taken"`
		Deaths        int     `json:"deaths"`
		LevelUps      int     `json:"level_ups"`
		ItemsGained   int     `json:"items_gained"`
		Meseta        uint64  `json:"meseta"` // held by all characters
	} `json:"lifetime"`
	Classes    map[string]int `json:"classes"`
	SectionIDs map[string]int `json:"section_ids"`
	Levels     []Count        `json:"levels"` // buckets of 10
	Enemies    []Count        `json:"top_enemies"`
	Floors     []Amount       `json:"floors"` // game time per floor
	Players    []TopPlayer    `json:"top_players"`
	Recent     []TopPlayer    `json:"recent_players"`
	Days       []Day          `json:"days"` // last 14 days, oldest first
	Recorded   struct {
		Games int   `json:"games"`
		Bytes int64 `json:"bytes"`
	} `json:"recorded"`
	Data struct {
		Items      int `json:"items"`
		Enemies    int `json:"enemies"`
		DropTables int `json:"drop_tables"`
		Quests     int `json:"quests"`
	} `json:"data"`
}

// Count, Amount, TopPlayer and Day are Overview rows.
type Count struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}
type Amount struct {
	Name   string  `json:"name"`
	Amount float64 `json:"amount"`
}
type TopPlayer struct {
	GuildCard   uint32    `json:"guild_card"`
	Name        string    `json:"name"`
	Class       string    `json:"class"`
	SectionID   string    `json:"section_id"`
	Level       uint32    `json:"level"`
	GameSeconds float64   `json:"game_seconds"`
	Kills       int       `json:"kills"`
	LastSeen    time.Time `json:"last_seen"`
	Online      bool      `json:"online"`
}
type Day struct {
	Day           string `json:"day"` // YYYY-MM-DD, server local time
	Games         int    `json:"games"`
	NewCharacters int    `json:"new_characters"`
	Active        int    `json:"active_characters"` // last seen that day
}

// GET /api/overview
func (d *Dashboard) overview(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, d.buildOverview(time.Now()))
}

func (d *Dashboard) buildOverview(now time.Time) Overview {
	var o Overview
	snap := d.World.Snapshot()
	for _, p := range snap.Players {
		if p.Bot {
			o.Now.Bots++
			continue
		}
		o.Now.Players++
	}
	for _, rm := range snap.Rooms {
		switch rm.Kind {
		case world.KindGame:
			o.Now.Games++
			o.Now.InGames += len(rm.Members)
		case world.KindLobby:
			if len(rm.Members) > 0 {
				o.Now.Lobbies++
			}
		}
	}
	rt := snap.Runtime
	o.Now.Uptime, o.Now.PacketsPerSec, o.Now.PacketsTotal, o.Now.BytesTotal, o.Now.Watchers = snap.Uptime, rt.PacketsPerSec, rt.PacketsTotal, rt.BytesTotal, rt.SSEClients

	// The last 14 days, keyed by date.
	days := map[string]*Day{}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	for i := 13; i >= 0; i-- {
		day := Day{Day: today.AddDate(0, 0, -i).Format(time.DateOnly)}
		o.Days = append(o.Days, day)
	}
	for i := range o.Days {
		days[o.Days[i].Day] = &o.Days[i]
	}
	dayOf := func(t time.Time) *Day { return days[t.In(now.Location()).Format(time.DateOnly)] }

	o.Classes, o.SectionIDs = map[string]int{}, map[string]int{}
	var profiles []stats.Profile
	if d.stats != nil {
		profiles = d.stats.Profiles()
	}
	kills, floors, levels := map[string]int{}, map[string]float64{}, map[int]int{}
	L := &o.Lifetime
	for _, p := range profiles {
		L.Characters++
		L.Sessions += p.Sessions
		L.OnlineSeconds += p.OnlineSeconds
		L.GameSeconds += p.GameSeconds
		L.Distance += p.Distance
		L.GamesCreated += p.GamesCreated
		L.GamesJoined += p.GamesJoined
		L.DamageDealt += p.DamageDealt
		L.DamageTaken += p.DamageTaken
		L.Deaths += p.Deaths
		L.LevelUps += p.LevelUps
		L.ItemsGained += p.ItemsGained
		L.Meseta += uint64(p.Meseta)
		k := 0
		for name, n := range p.Kills {
			kills[name] += n
			k += n
		}
		L.Kills += k
		for f, s := range p.FloorSeconds {
			floors[f] += s
		}
		if p.Class != "" {
			o.Classes[p.Class]++
		}
		if p.SectionID != "" {
			o.SectionIDs[p.SectionID]++
		}
		if p.Level > 0 {
			levels[int(p.Level-1)/10]++
		}
		if day := dayOf(p.FirstSeen); day != nil {
			day.NewCharacters++
		}
		seen := dayOf(p.LastSeen)
		if p.Online {
			seen = &o.Days[len(o.Days)-1]
		}
		if seen != nil {
			seen.Active++
		}
		o.Players = append(o.Players, TopPlayer{GuildCard: p.GuildCard, Name: p.Name, Class: p.Class, SectionID: p.SectionID,
			Level: p.Level, GameSeconds: p.GameSeconds, Kills: k, LastSeen: p.LastSeen, Online: p.Online})
	}
	o.Recent = append([]TopPlayer{}, o.Players...)
	sort.SliceStable(o.Recent, func(i, j int) bool {
		a, b := o.Recent[i], o.Recent[j]
		if a.Online != b.Online {
			return a.Online
		}
		return a.LastSeen.After(b.LastSeen)
	})
	o.Recent = top(o.Recent, 6)
	sort.SliceStable(o.Players, func(i, j int) bool { return o.Players[i].GameSeconds > o.Players[j].GameSeconds })
	o.Players = top(o.Players, 6)

	for name, n := range kills {
		o.Enemies = append(o.Enemies, Count{name, n})
	}
	sort.Slice(o.Enemies, func(i, j int) bool {
		if o.Enemies[i].Count != o.Enemies[j].Count {
			return o.Enemies[i].Count > o.Enemies[j].Count
		}
		return o.Enemies[i].Name < o.Enemies[j].Name
	})
	o.Enemies = top(o.Enemies, 8)
	for name, s := range floors {
		o.Floors = append(o.Floors, Amount{name, s})
	}
	sort.Slice(o.Floors, func(i, j int) bool { return o.Floors[i].Amount > o.Floors[j].Amount })
	o.Floors = top(o.Floors, 8)
	o.Levels = []Count{}
	maxBucket := -1
	for b := range levels {
		maxBucket = max(maxBucket, b)
	}
	for b := 0; b <= maxBucket; b++ {
		o.Levels = append(o.Levels, Count{levelBucket(b), levels[b]})
	}

	if dir := d.sessionsDir(); dir != "" {
		if files, err := recording.List(dir); err == nil {
			for _, f := range files {
				o.Recorded.Bytes += f.Size
				if !f.Game {
					continue
				}
				o.Recorded.Games++
				if day := dayOf(f.Modified); day != nil {
					day.Games++
				}
			}
		}
	}

	if c := d.catalog.Load(); c != nil {
		o.Data.Items = len(c.Items)
	}
	if b := d.bestiary.Load(); b != nil {
		for k := 1; k < len(b.Names); k++ {
			if len(b.Areas[k]) > 0 {
				o.Data.Enemies++
			}
		}
	}
	if l := d.loot.Load(); l != nil {
		o.Data.DropTables = len(l.Tables)
	}
	if d.Quests != nil {
		o.Data.Quests = len(d.Quests.List())
	}
	return o
}

func top[T any](s []T, n int) []T {
	if len(s) > n {
		return s[:n]
	}
	if s == nil {
		return []T{}
	}
	return s
}

func levelBucket(b int) string {
	lo := b*10 + 1
	return strconv.Itoa(lo) + "–" + strconv.Itoa(lo+9)
}
