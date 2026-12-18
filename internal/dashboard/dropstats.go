package dashboard

import (
	"math"
	"net/http"
	"sort"

	"bogoma/internal/gamedata"
	"bogoma/internal/world"
)

// GET /api/loot/observed: the enemy drops the server has seen, next to what
// the disc's drop tables say they should be (see world/dropstats.go).
//
// For each enemy kind under each table (difficulty × the leader's Section
// ID) it reports kills, drops and rares, the rates the table gives, and how
// likely the counts are if the leader's game follows the table: the exact
// binomial tail probability of seeing at least (or at most) that many. A
// tiny probability means the tables aren't what decided these drops.

// Flag counts whose chance under the table is below this. Small enough that
// an honest server with dozens of rows almost never shows a false alarm.
const surpriseP = 0.001

// ObservedDrops is one row of the comparison.
type ObservedDrops struct {
	world.DropTally
	Name        string  `json:"name"`
	Difficulty  string  `json:"difficulty_name"`
	Section     string  `json:"section_name"`
	TableClass  string  `json:"table_class,omitempty"` // the item class the table gives this enemy
	DropPercent int     `json:"drop_percent"`          // the table's chance of dropping anything
	Expected    float64 `json:"expected_drops"`        // kills × drop chance
	// Chance of at least / at most this many drops under the table.
	PHigh float64 `json:"p_high"`
	PLow  float64 `json:"p_low"`

	RareCode     string  `json:"rare_code,omitempty"`
	RareName     string  `json:"rare_name,omitempty"`
	RareRate     float64 `json:"rare_rate,omitempty"` // per kill: drop chance × the rare's rate
	RareSeen     int     `json:"rare_seen"`
	RareExpected float64 `json:"rare_expected"`
	PRare        float64 `json:"p_rare"` // chance of at least this many rares

	// "", "too many drops", "too few drops", "too many rares", or "no table"
	// when the tables have no entry for this enemy.
	Verdict string `json:"verdict,omitempty"`
	Unknown bool   `json:"unknown_table,omitempty"`
}

func (d *Dashboard) observedDrops(w http.ResponseWriter, r *http.Request) {
	loot, best, cat := d.loot.Load(), d.bestiary.Load(), d.catalog.Load()
	tallies := d.World.DropTallies()
	out := map[string]any{"available": loot != nil && best != nil, "rows": []ObservedDrops{}, "threshold": surpriseP}
	if loot == nil || best == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	rows := make([]ObservedDrops, 0, len(tallies))
	for _, t := range tallies {
		rows = append(rows, compareDrops(t, loot, best, cat))
	}
	sort.SliceStable(rows, func(i, j int) bool { return (rows[i].Verdict != "") && rows[j].Verdict == "" })
	out["rows"] = rows
	writeJSON(w, http.StatusOK, out)
}

func compareDrops(t world.DropTally, loot *gamedata.Loot, best *gamedata.Bestiary, cat *gamedata.Catalog) ObservedDrops {
	o := ObservedDrops{DropTally: t, Name: best.Name(t.Kind, t.Difficulty == 3), PHigh: 1, PLow: 1, PRare: 1}
	if t.Difficulty >= 0 && t.Difficulty < len(gamedata.LootDifficulties) {
		o.Difficulty = gamedata.LootDifficulties[t.Difficulty]
	}
	if t.SectionID >= 0 && t.SectionID < len(gamedata.LootSectionIDs) {
		o.Section = gamedata.LootSectionIDs[t.SectionID]
	}
	var el *gamedata.EnemyLoot
	for i := range loot.Tables {
		lt := &loot.Tables[i]
		if lt.Difficulty != t.Difficulty || lt.SectionID != t.SectionID {
			continue
		}
		for j := range lt.Enemies {
			if lt.Enemies[j].Kind == t.Kind {
				el = &lt.Enemies[j]
			}
		}
	}
	if el == nil {
		// Not in the table: it can't drop anything.
		o.Unknown = true
		if t.Drops > 0 {
			o.Verdict = "no table"
		}
		return o
	}
	if el.ItemClass >= 0 && el.ItemClass < len(gamedata.LootItemClasses) {
		o.TableClass = gamedata.LootItemClasses[el.ItemClass]
	}
	p := float64(el.DropPercent) / 100
	o.DropPercent = el.DropPercent
	o.Expected = float64(t.Kills) * p
	drops := min(t.Drops, t.Kills) // a drop whose kill the server missed still counts once
	o.PHigh, o.PLow = binomUpper(t.Kills, drops, p), binomLower(t.Kills, drops, p)
	if el.Rare != nil && el.Rare.Code != "" {
		o.RareCode, o.RareRate = el.Rare.Code, p*el.Rare.Rate
		if cat != nil {
			if it := cat.Lookup(el.Rare.Code); it != nil {
				o.RareName = it.Name
			}
		}
		o.RareSeen = t.Codes[el.Rare.Code]
		o.RareExpected = float64(t.Kills) * o.RareRate
		o.PRare = binomUpper(t.Kills, min(o.RareSeen, t.Kills), o.RareRate)
	}
	switch {
	case t.Drops > t.Kills:
		o.Verdict = "too many drops" // more drops than kills: impossible
	case o.PRare < surpriseP && o.RareSeen >= 2:
		o.Verdict = "too many rares"
	case o.PHigh < surpriseP:
		o.Verdict = "too many drops"
	case o.PLow < surpriseP:
		o.Verdict = "too few drops"
	}
	return o
}

// binomUpper is P(X >= k) for X ~ Binomial(n, p).
func binomUpper(n, k int, p float64) float64 {
	if k <= 0 {
		return 1
	}
	if k > n {
		return 0
	}
	s := 0.0
	for i := k; i <= n; i++ {
		s += binomPMF(n, i, p)
	}
	return math.Min(1, s)
}

// binomLower is P(X <= k).
func binomLower(n, k int, p float64) float64 {
	if k >= n {
		return 1
	}
	s := 0.0
	for i := 0; i <= k; i++ {
		s += binomPMF(n, i, p)
	}
	return math.Min(1, s)
}

func binomPMF(n, k int, p float64) float64 {
	switch {
	case p <= 0:
		if k == 0 {
			return 1
		}
		return 0
	case p >= 1:
		if k == n {
			return 1
		}
		return 0
	}
	lg := func(x int) float64 { v, _ := math.Lgamma(float64(x) + 1); return v }
	return math.Exp(lg(n) - lg(k) - lg(n-k) + float64(k)*math.Log(p) + float64(n-k)*math.Log1p(-p))
}
