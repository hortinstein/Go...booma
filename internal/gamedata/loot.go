package gamedata

// Drop ("loot") tables. PSO Ver.2 decides drops on the client, from two
// archives on the disc, one REL file per difficulty and Section ID
// (entry = difficulty*10 + section ID):
//
//	ITEMPT.AFS  common drops: per enemy, the chance it drops anything, the
//	            class of item it drops and its meseta range; per area, the
//	            box meseta range and box item-class weights
//	ITEMRT.AFS  rare drops: one item and rate per enemy, and up to 30 box
//	            rares tied to an area
//
// Layouts follow newserv (src/CommonItemSet.hh, src/RareItemSet.hh/.cc).
// Areas in these tables start at Forest 1 (newserv's area_norm): boss
// floors count as the first area of the next section, and Dark Falz as
// Ruins 3.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"

	"bogoma/internal/disc"
	"bogoma/internal/pvr"
)

// LootDifficulties, LootSectionIDs, LootAreas and LootItemClasses name the
// indexes used in loot.json.
var (
	LootDifficulties = []string{"Normal", "Hard", "Very Hard", "Ultimate"}
	LootSectionIDs   = []string{"Viridia", "Greenill", "Skyly", "Bluefull", "Purplenum", "Pinkal", "Redria", "Oran", "Yellowboze", "Whitill"}
	LootAreas        = []string{"Forest 1", "Forest 2", "Cave 1", "Cave 2", "Cave 3", "Mine 1", "Mine 2", "Ruins 1", "Ruins 2", "Ruins 3"}
	LootItemClasses  = []string{"Weapon", "Armor", "Shield", "Unit", "Tool", "Meseta", "Nothing"}
)

const (
	lootEnemies   = 0x64 // enemy entries in the common table (newserv NUM_RT_INDEXES_V3)
	lootRareSlots = 0x65 // enemy entries in the rare table on v2 (0x33 on v1)
	lootAreas     = 10
	lootClasses   = 7
)

// Loot is data/items/loot.json.
type Loot struct {
	Difficulties []string    `json:"difficulties"`
	SectionIDs   []string    `json:"section_ids"`
	Areas        []string    `json:"areas"`
	ItemClasses  []string    `json:"item_classes"`
	Tables       []LootTable `json:"tables"` // one per difficulty and Section ID
}

// LootTable is the drop data for one difficulty and Section ID.
type LootTable struct {
	Difficulty int         `json:"difficulty"`
	SectionID  int         `json:"section_id"`
	Enemies    []EnemyLoot `json:"enemies"`   // only enemies that can drop something
	Boxes      []BoxLoot   `json:"boxes"`     // one per area
	BoxRares   []RareDrop  `json:"box_rares"` // Area set
}

// EnemyLoot is what one enemy kind (the bestiary's index) can drop.
type EnemyLoot struct {
	Kind        int       `json:"kind"`
	DropPercent int       `json:"drop_percent"` // chance of dropping anything
	ItemClass   int       `json:"item_class"`   // index into ItemClasses (6 = nothing)
	Meseta      [2]int    `json:"meseta"`       // min, max
	Rare        *RareDrop `json:"rare,omitempty"`
}

// BoxLoot is the common box table for one area.
type BoxLoot struct {
	Area    int    `json:"area"`
	Meseta  [2]int `json:"meseta"`
	Classes []int  `json:"classes"` // weight per item class
}

// RareDrop is a rare item and its rate. Rate is the probability (0-1) once
// the enemy has decided to drop something; boxes roll it directly.
type RareDrop struct {
	Area int     `json:"area,omitempty"` // boxes only: index into Areas
	Code string  `json:"code"`           // item code, as in items.json
	Rate float64 `json:"rate"`
}

// lootRate decodes a rare table's one-byte rate (newserv
// RareItemSet::expand_rate): bits SSSSSVVV give (2 << max(S-4, 0)) * (V+7)
// out of 2^32.
func lootRate(pc byte) float64 {
	if pc == 0 {
		return 0
	}
	shift := int(pc>>3) - 4
	if shift < 0 {
		shift = 0
	}
	return float64(uint64(2)<<shift*uint64(pc&7+7)) / (1 << 32)
}

// relRoot returns the root offset from a REL file's 0x20-byte footer.
func relRoot(d []byte) (int, error) {
	if len(d) < 0x20 {
		return 0, errors.New("REL file too short")
	}
	root := int(binary.LittleEndian.Uint32(d[len(d)-0x10:]))
	if root < 0 || root >= len(d)-0x20 {
		return 0, fmt.Errorf("REL root %#x out of range", root)
	}
	return root, nil
}

type relReader struct{ d []byte }

func (r relReader) u32(o int) (int, error) {
	if o < 0 || o+4 > len(r.d) {
		return 0, fmt.Errorf("offset %#x out of range", o)
	}
	return int(binary.LittleEndian.Uint32(r.d[o:])), nil
}

// bytesAt returns n bytes at the offset stored in the root slot at o.
func (r relReader) bytesAt(slot, n int) ([]byte, error) {
	off, err := r.u32(slot)
	if err != nil {
		return nil, err
	}
	if off < 0 || off+n > len(r.d) {
		return nil, fmt.Errorf("table at %#x (+%d) out of range", off, n)
	}
	return r.d[off : off+n], nil
}

func itemCode(b []byte) string { return fmt.Sprintf("%02X%02X%02X", b[0], b[1], b[2]) } // as in items.json

// parseRareTable reads one ITEMRT entry: enemy rares (indexed by enemy
// kind) and box rares.
func parseRareTable(d []byte) (enemies map[int]RareDrop, boxes []RareDrop, err error) {
	root, err := relRoot(d)
	if err != nil {
		return nil, nil, err
	}
	r := relReader{d}
	mon, err := r.bytesAt(root, lootRareSlots*4)
	if err != nil {
		return nil, nil, err
	}
	enemies = map[int]RareDrop{}
	for k := 0; k < lootRareSlots; k++ {
		e := mon[k*4 : k*4+4]
		if e[0] != 0 && (e[1] != 0 || e[2] != 0 || e[3] != 0) {
			enemies[k] = RareDrop{Code: itemCode(e[1:]), Rate: lootRate(e[0])}
		}
	}
	count, err := r.u32(root + 4)
	if err != nil || count > 256 {
		return nil, nil, fmt.Errorf("box count %d: %v", count, err)
	}
	areas, err := r.bytesAt(root+8, count)
	if err != nil {
		return nil, nil, err
	}
	drops, err := r.bytesAt(root+12, count*4)
	if err != nil {
		return nil, nil, err
	}
	for i := 0; i < count; i++ {
		e := drops[i*4 : i*4+4]
		if areas[i] == 0 || areas[i] > lootAreas || (e[1] == 0 && e[2] == 0 && e[3] == 0) {
			continue
		}
		boxes = append(boxes, RareDrop{Area: int(areas[i]) - 1, Code: itemCode(e[1:]), Rate: lootRate(e[0])})
	}
	return enemies, boxes, nil
}

// parseCommonTable reads the parts of one ITEMPT entry the dashboard shows.
func parseCommonTable(d []byte) (enemies []EnemyLoot, boxes []BoxLoot, err error) {
	root, err := relRoot(d)
	if err != nil {
		return nil, nil, err
	}
	r := relReader{d}
	meseta, err := r.bytesAt(root+0x18, lootEnemies*4)
	if err != nil {
		return nil, nil, err
	}
	probs, err := r.bytesAt(root+0x1C, lootEnemies)
	if err != nil {
		return nil, nil, err
	}
	classes, err := r.bytesAt(root+0x20, lootEnemies)
	if err != nil {
		return nil, nil, err
	}
	boxMeseta, err := r.bytesAt(root+0x24, lootAreas*4)
	if err != nil {
		return nil, nil, err
	}
	boxClasses, err := r.bytesAt(root+0x50, lootClasses*lootAreas)
	if err != nil {
		return nil, nil, err
	}
	u16 := func(b []byte, o int) int { return int(binary.LittleEndian.Uint16(b[o:])) }
	for k := 0; k < lootEnemies; k++ {
		c := int(classes[k])
		if c > 6 {
			c = 6
		}
		enemies = append(enemies, EnemyLoot{Kind: k, DropPercent: int(probs[k]), ItemClass: c,
			Meseta: [2]int{u16(meseta, k*4), u16(meseta, k*4+2)}})
	}
	for a := 0; a < lootAreas; a++ {
		w := make([]int, lootClasses)
		for c := range w {
			w[c] = int(boxClasses[c*lootAreas+a])
		}
		boxes = append(boxes, BoxLoot{Area: a, Meseta: [2]int{u16(boxMeseta, a*4), u16(boxMeseta, a*4+2)}, Classes: w})
	}
	return enemies, boxes, nil
}

// buildLoot combines the two archives' entries.
func buildLoot(pt, rt [][]byte) (*Loot, error) {
	if len(pt) < 40 || len(rt) < 40 {
		return nil, fmt.Errorf("expected 40 tables, got %d common and %d rare", len(pt), len(rt))
	}
	l := &Loot{Difficulties: LootDifficulties, SectionIDs: LootSectionIDs, Areas: LootAreas, ItemClasses: LootItemClasses}
	for diff := 0; diff < 4; diff++ {
		for sec := 0; sec < 10; sec++ {
			i := diff*10 + sec
			common, boxes, err := parseCommonTable(pt[i])
			if err != nil {
				return nil, fmt.Errorf("common table %d: %w", i, err)
			}
			rares, boxRares, err := parseRareTable(rt[i])
			if err != nil {
				return nil, fmt.Errorf("rare table %d: %w", i, err)
			}
			t := LootTable{Difficulty: diff, SectionID: sec, Boxes: boxes, BoxRares: boxRares}
			for _, e := range common {
				if r, ok := rares[e.Kind]; ok {
					e.Rare = &RareDrop{Code: r.Code, Rate: r.Rate}
				}
				if e.DropPercent > 0 || e.Rare != nil {
					t.Enemies = append(t.Enemies, e)
				}
			}
			l.Tables = append(l.Tables, t)
		}
	}
	return l, nil
}

// extractLoot writes dir/loot.json.
func extractLoot(img *disc.Image, dir string) (int, error) {
	read := func(name string) ([][]byte, error) {
		raw, err := img.ReadFile("PSO/" + name)
		if err != nil {
			return nil, err
		}
		return pvr.AFS(raw)
	}
	pt, err := read("ITEMPT.AFS")
	if err != nil {
		return 0, err
	}
	rt, err := read("ITEMRT.AFS")
	if err != nil {
		return 0, err
	}
	l, err := buildLoot(pt, rt)
	if err != nil {
		return 0, err
	}
	return len(l.Tables), saveJSON(filepath.Join(dir, "loot.json"), l)
}

// LoadLoot reads dataDir/items/loot.json. A missing or empty file is an
// error: loadJSON reads a missing file as an empty value, and the
// dashboard would offer drop tables it doesn't have.
func LoadLoot(dataDir string) (*Loot, error) {
	l, err := loadJSON[Loot](filepath.Join(dataDir, "items", "loot.json"))
	if err != nil {
		return nil, err
	}
	if len(l.Tables) == 0 {
		return nil, errors.New("no drop tables extracted")
	}
	return &l, nil
}
