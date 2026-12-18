package gamedata

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteLootReport(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "items"), 0o755)
	l := Loot{Difficulties: []string{"Normal"}, SectionIDs: []string{"Viridia", "Greenill"}, Areas: []string{"Forest 1"},
		ItemClasses: []string{"Weapon", "Armor", "Shield", "Unit", "Tool", "Meseta", "Nothing"},
		Tables: []LootTable{
			{SectionID: 0, Enemies: []EnemyLoot{{Kind: 1, DropPercent: 80, Meseta: [2]int{22, 30}, Rare: &RareDrop{Code: "030B00", Rate: 1.0 / 455}}}},
			{SectionID: 1, Enemies: []EnemyLoot{{Kind: 1, DropPercent: 80, Meseta: [2]int{22, 30}}},
				BoxRares: []RareDrop{{Area: 0, Code: "000100", Rate: 1.0 / 100}}},
		}}
	if err := saveJSON(filepath.Join(dir, "items", "loot.json"), l); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(filepath.Join(dir, "items", "items.json"), Catalog{Items: []Item{{Code: "030B00", Kind: "Tool", Name: "Power Material", Image: "t0b.png"}}}); err != nil {
		t.Fatal(err)
	}
	if err := WriteLootReport(dir); err != nil {
		t.Fatal(err)
	}
	h, _ := os.ReadFile(filepath.Join(dir, "items", LootReportHTML))
	for _, want := range []string{"Viridia", "Greenill", `<img src="t0b.png"`, "Power Material", "1/569 per kill", "enemy 1", "Box in Forest 1"} {
		if !strings.Contains(string(h), want) {
			t.Errorf("html lacks %q", want)
		}
	}
	c, _ := os.ReadFile(filepath.Join(dir, "items", LootReportCSV))
	lines := strings.Split(strings.TrimSpace(string(c)), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[1], "Normal,Viridia,enemy 1,80,Weapon,22,30,030B00,Power Material,") {
		t.Errorf("csv:\n%s", c)
	}
}
