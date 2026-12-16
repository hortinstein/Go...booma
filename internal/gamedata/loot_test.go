package gamedata

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// rel builds a minimal REL file: body, then a 0x20-byte footer whose u32
// at size-0x10 is the root offset.
func rel(body []byte, root int) []byte {
	d := append([]byte{}, body...)
	foot := make([]byte, 0x20)
	binary.LittleEndian.PutUint32(foot[0x10:], uint32(root))
	return append(d, foot...)
}

func TestLootRate(t *testing.T) {
	for _, c := range []struct {
		pc   byte
		want float64
	}{
		{0, 0},
		{0x07, 2 * 14 / math.Exp2(32)},         // S=0: no shift
		{0x28, (2 << 1) * 7 / math.Exp2(32)},   // S=5
		{0xFF, (2 << 27) * 14 / math.Exp2(32)}, // S=31
	} {
		if got := lootRate(c.pc); math.Abs(got-c.want) > 1e-15 {
			t.Errorf("lootRate(%#x) = %g, want %g", c.pc, got, c.want)
		}
	}
}

func TestParseRareTable(t *testing.T) {
	body := make([]byte, 0x400)
	put := func(o, v int) { binary.LittleEndian.PutUint32(body[o:], uint32(v)) }
	const mon, areas, drops, root = 0x10, 0x200, 0x220, 0x300
	copy(body[mon+5*4:], []byte{0x28, 0x00, 0x01, 0x02}) // enemy 5: item 000102
	copy(body[mon+9*4:], []byte{0x28, 0x00, 0x00, 0x00}) // empty item: skipped
	body[areas], body[areas+1], body[areas+2] = 3, 0, 1  // Cave 2, none, Forest 1
	copy(body[drops:], []byte{0x07, 0x03, 0x01, 0x00})
	copy(body[drops+4:], []byte{0x07, 0x03, 0x02, 0x00})
	copy(body[drops+8:], []byte{0x07, 0x01, 0x01, 0x05})
	put(root, mon)
	put(root+4, 3)
	put(root+8, areas)
	put(root+12, drops)

	en, boxes, err := parseRareTable(rel(body, root))
	if err != nil {
		t.Fatal(err)
	}
	if len(en) != 1 || en[5].Code != "000102" || en[5].Rate != lootRate(0x28) {
		t.Errorf("enemy rares = %+v", en)
	}
	if len(boxes) != 2 || boxes[0] != (RareDrop{Area: 2, Code: "030100", Rate: lootRate(7)}) || boxes[1].Code != "010105" || boxes[1].Area != 0 {
		t.Errorf("box rares = %+v", boxes)
	}
	if _, _, err := parseRareTable([]byte{1, 2, 3}); err == nil {
		t.Error("short file accepted")
	}
}

func TestParseCommonTable(t *testing.T) {
	body := make([]byte, 0x600)
	put := func(o, v int) { binary.LittleEndian.PutUint32(body[o:], uint32(v)) }
	const meseta, probs, classes, boxMeseta, boxClasses, root = 0x10, 0x200, 0x280, 0x300, 0x340, 0x500
	binary.LittleEndian.PutUint16(body[meseta+1*4:], 22)
	binary.LittleEndian.PutUint16(body[meseta+1*4+2:], 30)
	body[probs+1], body[classes+1] = 80, 0 // enemy 1: 80% weapon
	body[classes+2] = 9                    // out of range → nothing
	binary.LittleEndian.PutUint16(body[boxMeseta+2*4+2:], 50)
	body[boxClasses+4*lootAreas+2] = 40 // tools in area 2
	put(root+0x18, meseta)
	put(root+0x1C, probs)
	put(root+0x20, classes)
	put(root+0x24, boxMeseta)
	put(root+0x50, boxClasses)

	en, boxes, err := parseCommonTable(rel(body, root))
	if err != nil {
		t.Fatal(err)
	}
	if len(en) != lootEnemies || en[1].DropPercent != 80 || en[1].ItemClass != 0 || en[1].Meseta != [2]int{22, 30} || en[2].ItemClass != 6 {
		t.Errorf("enemies[1..2] = %+v %+v", en[1], en[2])
	}
	if len(boxes) != lootAreas || boxes[2].Meseta[1] != 50 || boxes[2].Classes[4] != 40 || boxes[3].Classes[4] != 0 {
		t.Errorf("boxes[2] = %+v", boxes[2])
	}
}

// A data directory without drop tables (no disc given yet) has no loot,
// rather than an empty set the dashboard would try to show.
func TestLoadLootMissing(t *testing.T) {
	dir := t.TempDir()
	if l, err := LoadLoot(dir); err == nil {
		t.Fatalf("no loot.json: got %+v, want an error", l)
	}
	if err := os.MkdirAll(filepath.Join(dir, "items"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "items", "loot.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if l, err := LoadLoot(dir); err == nil {
		t.Fatalf("empty loot.json: got %+v, want an error", l)
	}
}
