package dashboard

import (
	"math"
	"testing"

	"bogoma/internal/gamedata"
	"bogoma/internal/world"
)

func TestBinomialTails(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	if !near(binomUpper(10, 0, 0.5), 1) || !near(binomUpper(10, 10, 0.5), 1.0/1024) || binomUpper(10, 11, 0.5) != 0 {
		t.Error("upper tail")
	}
	// P(X <= k) + P(X >= k+1) = 1.
	for k := 0; k < 20; k++ {
		if s := binomLower(20, k, 0.3) + binomUpper(20, k+1, 0.3); !near(s, 1) {
			t.Errorf("k=%d: tails sum to %v", k, s)
		}
	}
	if binomUpper(5, 1, 0) != 0 || binomLower(5, 4, 1) != 0 {
		t.Error("p at the edges")
	}
}

func TestCompareDrops(t *testing.T) {
	loot := &gamedata.Loot{Tables: []gamedata.LootTable{{Difficulty: 0, SectionID: 2, Enemies: []gamedata.EnemyLoot{
		{Kind: 1, DropPercent: 30, ItemClass: 4, Rare: &gamedata.RareDrop{Code: "000107", Rate: 0.01}},
	}}}}
	best := &gamedata.Bestiary{Names: []string{"Unknown", "Booma", "Rag Rappy"}, UltimateNames: []string{"", "Bartle", "El Rappy"}}
	row := func(kills, drops int, codes map[string]int, kind int) ObservedDrops {
		return compareDrops(world.DropTally{Difficulty: 0, SectionID: 2, Kind: kind, Kills: kills, Drops: drops, Codes: codes}, loot, best, nil)
	}
	for _, tc := range []struct {
		name string
		o    ObservedDrops
		want string
	}{
		{"as the table says", row(100, 31, nil, 1), ""},
		{"every enemy drops", row(100, 95, nil, 1), "too many drops"},
		{"almost none drop", row(200, 5, nil, 1), "too few drops"},
		{"a shower of rares", row(50, 15, map[string]int{"000107": 6}, 1), "too many rares"},
		{"one lucky rare", row(50, 15, map[string]int{"000107": 1}, 1), ""},
		{"more drops than kills", row(3, 5, nil, 1), "too many drops"},
		{"enemy with no table", row(10, 2, nil, 2), "no table"},
	} {
		if tc.o.Verdict != tc.want {
			t.Errorf("%s: verdict %q, want %q (%+v)", tc.name, tc.o.Verdict, tc.want, tc.o)
		}
	}
	o := row(100, 31, nil, 1)
	if o.Name != "Booma" || o.Section != "Skyly" || o.TableClass != "Tool" || o.Expected != 30 || math.Abs(o.RareExpected-0.3) > 1e-9 {
		t.Errorf("row %+v", o)
	}
}
