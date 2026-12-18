package gamedata

import (
	"encoding/binary"
	"fmt"
	"path/filepath"

	"bogoma/internal/disc"
)

// Enemy stats come from PSO/BATTLEPARAMENTRY_ON.DAT, the battle parameter
// table the game uses online (BATTLEPARAMENTRY.DAT is the offline one, with
// weaker enemies). The layout is from newserv's BattleParamsIndex.hh: four
// little-endian arrays of [4 difficulties][0x60 entries]:
//
//	0x0000 stats      0x24 bytes: ATP MST EVP HP DFP ATA LCK ESP (u16), two
//	                  floats, level, EXP, meseta (u32)
//	0x3600 attacks    0x30 bytes (min/max ATP and ATA, reach…)
//	0x7E00 resists    0x20 bytes: EVP bonus, EFR EIC ETH ELT EDK (u16)…
//	0xAE00 movement   0x30 bytes
//
// Entries are indexed by a "battle parameter index", not by the enemy kinds
// BoGoma uses (the drop-table order); kindBP maps one to the other (from
// newserv's EnemyType.cc, Episode 1).

const (
	bpSize      = 0xF600
	bpEntries   = 0x60
	bpStatSize  = 0x24
	bpResistOff = 0x7E00
	bpResistSz  = 0x20
)

// kindBP maps an enemy kind (index into the name list) to its battle
// parameter entry. Containers (48) and Dubwitch (49) have none.
var kindBP = map[int]int{
	1: 0x49, 2: 0x4A, 3: 0x00, 4: 0x01, 5: 0x18, 6: 0x19, 7: 0x02, 8: 0x03, 9: 0x4B, 10: 0x4C,
	11: 0x4D, 12: 0x4E, 13: 0x04, 14: 0x05, 15: 0x1A, 16: 0x4F, 17: 0x50, 18: 0x51, 19: 0x30, 20: 0x34,
	21: 0x31, 22: 0x33, 23: 0x32, 24: 0x1B, 25: 0x1D, 26: 0x06, 27: 0x13, 28: 0x07, 29: 0x09, 30: 0x52,
	31: 0x0A, 32: 0x0B, 33: 0x0C, 34: 0x1E, 35: 0x1E, 36: 0x0D, 37: 0x0E, 38: 0x20, 39: 0x1F, 40: 0x1F,
	41: 0x53, 42: 0x54, 43: 0x55, 44: 0x12, 45: 0x0F, 46: 0x25, 47: 0x37, 50: 0x1C,
}

// EnemyStats is one enemy's numbers on one difficulty.
type EnemyStats struct {
	HP  int `json:"hp"`
	ATP int `json:"atp"`
	DFP int `json:"dfp"`
	MST int `json:"mst"`
	EVP int `json:"evp"`
	ATA int `json:"ata"`
	LCK int `json:"lck"`
	ESP int `json:"esp"`
	EXP int `json:"exp"`
	// Resistances to fire, ice, lightning, light and dark techniques.
	EFR int `json:"efr"`
	EIC int `json:"eic"`
	ETH int `json:"eth"`
	ELT int `json:"elt"`
	EDK int `json:"edk"`
}

// EnemyStatsFile is data/enemies/stats.json: Stats[kind][difficulty].
type EnemyStatsFile struct {
	Source string                `json:"source"`
	Stats  map[int][4]EnemyStats `json:"stats"`
}

const enemyStatsFile = "stats.json"

// parseBattleParams reads the table for every kind with an entry.
func parseBattleParams(b []byte) (map[int][4]EnemyStats, error) {
	if len(b) != bpSize {
		return nil, fmt.Errorf("battle parameters: %d bytes, want %d", len(b), bpSize)
	}
	u16 := func(o int) int { return int(binary.LittleEndian.Uint16(b[o:])) }
	out := map[int][4]EnemyStats{}
	for kind, bp := range kindBP {
		var per [4]EnemyStats
		for d := 0; d < 4; d++ {
			o := (d*bpEntries + bp) * bpStatSize
			r := bpResistOff + (d*bpEntries+bp)*bpResistSz
			per[d] = EnemyStats{ATP: u16(o), MST: u16(o + 2), EVP: u16(o + 4), HP: u16(o + 6), DFP: u16(o + 8),
				ATA: u16(o + 10), LCK: u16(o + 12), ESP: u16(o + 14), EXP: int(binary.LittleEndian.Uint32(b[o+0x1C:])),
				EFR: u16(r + 2), EIC: u16(r + 4), ETH: u16(r + 6), ELT: u16(r + 8), EDK: u16(r + 10)}
		}
		out[kind] = per
	}
	return out, nil
}

func extractEnemyStats(img *disc.Image, dir string) (int, error) {
	const src = "PSO/BATTLEPARAMENTRY_ON.DAT"
	raw, err := img.ReadFile(src)
	if err != nil {
		return 0, err
	}
	stats, err := parseBattleParams(raw)
	if err != nil {
		return 0, err
	}
	return len(stats), saveJSON(filepath.Join(dir, enemyStatsFile), EnemyStatsFile{Source: src, Stats: stats})
}

// LoadEnemyStats reads data/enemies/stats.json.
func LoadEnemyStats(dataDir string) (*EnemyStatsFile, error) {
	f, err := loadJSON[EnemyStatsFile](filepath.Join(dataDir, "enemies", enemyStatsFile))
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// For returns kind's stats on difficulty d (0 Normal … 3 Ultimate).
func (f *EnemyStatsFile) For(kind, d int) (EnemyStats, bool) {
	if f == nil || d < 0 || d > 3 {
		return EnemyStats{}, false
	}
	s, ok := f.Stats[kind]
	return s[d], ok
}
