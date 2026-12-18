package gamedata

import (
	"encoding/binary"
	"testing"

	"bogoma/internal/mapgeo"
	"bogoma/internal/quest"
)

func TestParseBattleParams(t *testing.T) {
	if _, err := parseBattleParams(make([]byte, 100)); err == nil {
		t.Error("short table accepted")
	}
	b := make([]byte, bpSize)
	put := func(o, v int) { binary.LittleEndian.PutUint16(b[o:], uint16(v)) }
	// Booma (kind 1, entry 0x49) on Very Hard.
	const d = 2
	o := (d*bpEntries + 0x49) * bpStatSize
	put(o, 120)   // ATP
	put(o+6, 950) // HP
	put(o+8, 80)  // DFP
	binary.LittleEndian.PutUint32(b[o+0x1C:], 450)
	put(bpResistOff+(d*bpEntries+0x49)*bpResistSz+2, 35) // EFR
	stats, err := parseBattleParams(b)
	if err != nil {
		t.Fatal(err)
	}
	f := &EnemyStatsFile{Stats: stats}
	s, ok := f.For(1, d)
	if !ok || s.HP != 950 || s.ATP != 120 || s.DFP != 80 || s.EXP != 450 || s.EFR != 35 {
		t.Errorf("Booma %+v %v", s, ok)
	}
	if s, _ := f.For(1, 0); s.HP != 0 {
		t.Errorf("Normal picked up Very Hard's numbers: %+v", s)
	}
	if _, ok := f.For(48, 0); ok {
		t.Error("Container has stats")
	}
	if _, ok := f.For(1, 4); ok {
		t.Error("difficulty 4 accepted")
	}
	var nilFile *EnemyStatsFile
	if _, ok := nilFile.For(1, 0); ok {
		t.Error("nil file has stats")
	}
}

func TestParseMagFeed(t *testing.T) {
	const at = 0x10
	pmt := make([]byte, at+4*magFeedTables+magFeedTables*8*len(MagFoods))
	for tb := 0; tb < magFeedTables; tb++ {
		o := at + 4*magFeedTables + tb*8*len(MagFoods)
		binary.LittleEndian.PutUint32(pmt[at+4*tb:], uint32(o))
		pmt[o] = byte(tb) // Monomate: DEF +tb
	}
	// Table 1, Star Atomizer: POW -5, synchro +7.
	o := at + 4*magFeedTables + 1*8*len(MagFoods) + 8*10
	pmt[o+1], pmt[o+5] = 0xFB, 7
	feed := parseMagFeed(pmt, at)
	if len(feed) != magFeedTables || len(feed[0]) != len(MagFoods) {
		t.Fatalf("feed tables %d", len(feed))
	}
	if feed[3][0].DEF != 3 || feed[1][10].POW != -5 || feed[1][10].Synchro != 7 {
		t.Errorf("feed %+v %+v", feed[3][0], feed[1][10])
	}
	if parseMagFeed(pmt, len(pmt)-4) != nil || parseMagFeed(pmt, 0) != nil {
		t.Error("bad offsets accepted")
	}
}

// A quest's set data is placed on the layout whose rooms it uses, rotated
// about Y and moved to the room's position.
func TestDiscQuest(t *testing.T) {
	files, err := quest.Builtins()[0].Build()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name     string
		bin, dat []byte
	}{{"plain", files.BinPlain, files.DatPlain}, {"PRS", files.Bin, files.Dat}} {
		q, err := parseDiscQuest("QUEST01", c.bin, c.dat)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if q.Name == "" || len(q.Floors) == 0 || q.Enemies != 11 {
			t.Fatalf("%s: %q floors %d enemies %d", c.name, q.Name, len(q.Floors), q.Enemies)
		}
	}
	q, _ := parseDiscQuest("QUEST01", files.BinPlain, files.DatPlain)
	var f DiscQuestFloor
	for _, fl := range q.Floors {
		if len(fl.Enemies) > 0 {
			f = fl
		}
	}
	f.Floor = 3 // Cave 1 has three layouts to choose from
	rooms := map[int][]mapgeo.Section{
		0: {{ID: 11}},
		1: {{ID: 10, Pos: [3]float32{-50, 0, 0}}, {ID: 11, Pos: [3]float32{100, 5, 200}, Angle: [3]uint32{0, 0x4000, 0}}},
	}
	text := make(Text, textEnemies+1)
	text[textEnemies] = make([]string, 60)
	for i := range text[textEnemies] {
		text[textEnemies][i] = "enemy"
	}
	placeFloor(&f, text, func(a mapgeo.Area, l int) []mapgeo.Section { return rooms[l] })
	if f.Area != "Cave 1" || f.Map != mapgeo.Key(3, 1) || f.Placed != 11 {
		t.Fatalf("area %q map %q placed %d", f.Area, f.Map, f.Placed)
	}
	// The first Rag Rappy is at (-19.1, 181.5) in room 11; a quarter turn
	// takes it to (181.5, 19.1).
	e := f.Enemies[0]
	if !e.OnMap || e.Room != 11 || e.X != 281.5 || e.Z != 219.1 || e.Name != "enemy" {
		t.Errorf("first enemy %+v", e)
	}
	last := f.Enemies[len(f.Enemies)-1] // the Hildebear in room 10, no turn
	if last.X != 29.1 || last.Z != -102.9 {
		t.Errorf("Hildebear %+v", last)
	}
}

func TestStripNote(t *testing.T) {
	in := "Reward: 750 Meseta\t\t;\x95\xf1\x8fV\nDifficulty: Easy\n"
	if got := stripNote(in); got != "Reward: 750 Meseta\nDifficulty: Easy\n" {
		t.Errorf("%q", got)
	}
}
