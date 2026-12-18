package gamedata

import (
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"bogoma/internal/disc"
	"bogoma/internal/mapgeo"
	"bogoma/internal/prs"
	"bogoma/internal/quest"
)

// The disc's offline (single-player story) quests: PSO/QUEST/QUESTnn_E.BIN
// holds each quest's script and text in English, PSO/QUESTnn_J.DAT its
// enemies, objects and wave events (shared by every language). Neither is
// compressed on the DC v2 disc. Set-data positions are relative to a map
// section ("room"); the section table of the floor's *N.REL file gives each
// room's position and Y rotation, which turns them into world coordinates the
// floor plans use.

// DiscQuest is one offline quest.
type DiscQuest struct {
	File    string           `json:"file"` // QUEST01
	Number  int              `json:"number"`
	Name    string           `json:"name"`
	Short   string           `json:"short"`
	Long    string           `json:"long"`
	Lines   []string         `json:"lines"` // text in the script: dialogue, messages, menu entries
	Floors  []DiscQuestFloor `json:"floors"`
	Enemies int              `json:"enemies"`
}

// DiscQuestFloor is one floor of a quest.
type DiscQuestFloor struct {
	Floor   int          `json:"floor"`
	Area    string       `json:"area"`
	Map     string       `json:"map,omitempty"` // AA-LL key of the floor plan the rooms match best
	Enemies []QuestEnemy `json:"enemies"`
	Objects int          `json:"objects"`
	Waves   int          `json:"waves"`
	Placed  int          `json:"placed"` // enemies whose room was found on Map
}

// QuestEnemy is one spawn.
type QuestEnemy struct {
	Kind  int     `json:"kind"`
	Name  string  `json:"name"`
	Count int     `json:"count,omitempty"` // with its children (a Hildebear pack, Monest's Mothmants), when more than 1
	Room  int     `json:"room"`
	Wave  int     `json:"wave"`
	X     float64 `json:"x"`
	Z     float64 `json:"z"`
	OnMap bool    `json:"on_map"`
}

const discQuestFile = "offline_quests.json"

func extractQuests(img *disc.Image, text Text, dir string) (int, error) {
	names, err := img.ReadDir("PSO/QUEST")
	if err != nil {
		return 0, err
	}
	sections := map[string][]mapgeo.Section{} // AA-LL -> rooms, loaded as needed
	roomsOf := func(area mapgeo.Area, layout int) []mapgeo.Section {
		key := mapgeo.Key(area.ID, layout)
		if s, ok := sections[key]; ok {
			return s
		}
		var s []mapgeo.Section
		if raw, err := img.ReadFile("PSO/SCENE/" + area.Scene(layout) + "N.REL"); err == nil {
			s, _ = mapgeo.ParseSections(raw)
		}
		sections[key] = s
		return s
	}
	var out []DiscQuest
	for _, n := range names {
		if !strings.HasSuffix(n, "_E.BIN") {
			continue
		}
		base := strings.TrimSuffix(n, "_E.BIN")
		bin, err := img.ReadFile("PSO/QUEST/" + n)
		if err != nil {
			continue
		}
		dat, err := img.ReadFile("PSO/" + base + "_J.DAT")
		if err != nil {
			continue
		}
		q, err := parseDiscQuest(base, bin, dat)
		if err != nil {
			continue
		}
		for i := range q.Floors {
			placeFloor(&q.Floors[i], text, roomsOf)
		}
		out = append(out, *q)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return len(out), saveJSON(filepath.Join(dir, discQuestFile), out)
}

// unpack returns b decompressed if it is PRS data, else b.
func unpack(b []byte) []byte {
	if d, err := prs.Decompress(b, 4<<20); err == nil && len(d) > len(b) {
		return d
	}
	return b
}

func parseDiscQuest(file string, bin, dat []byte) (*DiscQuest, error) {
	h, code, _, err := quest.ParseBin(bin)
	if err != nil {
		if h, code, _, err = quest.ParseBin(unpack(bin)); err != nil {
			return nil, err
		}
	}
	floors, err := quest.ParseDat(dat)
	if err != nil {
		if floors, err = quest.ParseDat(unpack(dat)); err != nil {
			return nil, err
		}
	}
	q := &DiscQuest{File: file, Number: int(h.Number), Name: h.Name, Short: stripNote(h.Short), Long: stripNote(h.Long)}
	for _, s := range quest.FindStrings(code) {
		if t := strings.TrimSpace(s.Text); t != "" {
			q.Lines = append(q.Lines, t)
		}
	}
	for _, f := range floors {
		if len(f.Enemies) == 0 && len(f.Objects) == 0 {
			continue
		}
		df := DiscQuestFloor{Floor: f.Floor, Objects: len(f.Objects), Waves: len(f.Events)}
		for _, e := range f.Enemies {
			qe := QuestEnemy{Room: int(e.Room), Wave: int(e.Wave), X: float64(e.Pos.X), Z: float64(e.Pos.Z)}
			qe.Kind = expandOne(setEntry{typ: int(e.Type), children: int(e.NumChildren), param2: e.Params[1], param3: e.Params[2],
				param6: e.Param6, param7: e.Param7}, &qe.Count)
			df.Enemies = append(df.Enemies, qe)
		}
		q.Enemies += len(df.Enemies)
		q.Floors = append(q.Floors, df)
	}
	return q, nil
}

// devNote matches the developers' comments left in some quest descriptions:
// tabs, a semicolon, then Shift-JIS text ("the reward amount is variable")
// the game doesn't show.
var devNote = regexp.MustCompile(`\t+;[^\n]*`)

func stripNote(s string) string { return devNote.ReplaceAllString(s, "") }

// expandOne names a set entry by its first enemy kind and sets count to how
// many enemies it spawns.
func expandOne(e setEntry, count *int) int {
	kinds := expand(e)
	*count = 0
	if len(kinds) > 1 {
		*count = len(kinds)
	}
	return kinds[0]
}

// placeFloor names the enemies and turns room-relative positions into world
// coordinates, picking the layout whose rooms match the quest's best.
func placeFloor(f *DiscQuestFloor, text Text, roomsOf func(mapgeo.Area, int) []mapgeo.Section) {
	if f.Floor < 0 || f.Floor >= len(mapgeo.Areas) {
		f.Area = "floor " + strconv.Itoa(f.Floor)
	} else {
		a := mapgeo.Areas[f.Floor]
		f.Area = a.Name
		best, bestN := -1, -1
		for l := 0; l < max(a.Layouts, 1); l++ {
			rooms := map[uint32]bool{}
			for _, s := range roomsOf(a, l) {
				rooms[s.ID] = true
			}
			n := 0
			for _, e := range f.Enemies {
				if rooms[uint32(e.Room)] {
					n++
				}
			}
			if n > bestN {
				best, bestN = l, n
			}
		}
		if best >= 0 && bestN > 0 {
			f.Map = mapgeo.Key(a.ID, best)
			byID := map[uint32]mapgeo.Section{}
			for _, s := range roomsOf(a, best) {
				byID[s.ID] = s
			}
			for i := range f.Enemies {
				e := &f.Enemies[i]
				s, ok := byID[uint32(e.Room)]
				if !ok {
					continue
				}
				// Rotate about Y (0x10000 = a full turn), then move to the room.
				th := float64(s.Angle[1]) * 2 * math.Pi / 65536
				c, sn := math.Cos(th), math.Sin(th)
				x, z := e.X*c+e.Z*sn, -e.X*sn+e.Z*c
				e.X, e.Z = round1(x+float64(s.Pos[0])), round1(z+float64(s.Pos[2]))
				e.OnMap = true
				f.Placed++
			}
		}
	}
	for i := range f.Enemies {
		e := &f.Enemies[i]
		switch e.Kind {
		case kindNPC:
			e.Name = "NPC"
		case kindUnknown:
			e.Name = "?"
		default:
			e.Name = text.get(textEnemies, e.Kind)
		}
	}
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// LoadDiscQuests reads data/text/offline_quests.json.
func LoadDiscQuests(dataDir string) ([]DiscQuest, error) {
	return loadJSON[[]DiscQuest](filepath.Join(dataDir, "text", discQuestFile))
}
