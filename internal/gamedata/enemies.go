package gamedata

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"

	"bogoma/internal/arc"
	"bogoma/internal/disc"
	"bogoma/internal/mapgeo"
	"bogoma/internal/ninja"
	"bogoma/internal/prs"
	"bogoma/internal/pvr"
)

// Enemy kinds are indexes into the game's enemy name list (textEnemies):
// 1 Hildebear, 5 Rag Rappy, 9 Booma, ... 47 Dark Falz.
const (
	kindNPC     = -1 // a Pioneer 2 NPC set entry (not an enemy)
	kindUnknown = 0
)

// Bestiary is data/enemies/enemies.json.
type Bestiary struct {
	Names         []string          `json:"names"`           // by kind
	UltimateNames []string          `json:"ultimate_names"`  // by kind
	Images        map[int]string    `json:"images"`          // kind -> file in data/enemies
	Areas         map[int][]string  `json:"areas"`           // kind -> area names it appears in
	Sets          map[string][]int  `json:"sets"`            // "AA-LL-EE" -> kind of each enemy index on that floor
	Spots         map[string][]Spot `json:"spots"`           // "AA-LL-EE" -> where each of those enemies is placed
	Doors         map[string][]Door `json:"doors,omitempty"` // "AA-LL-EE" -> the floor's doors (see DoorTypes)
	NPCsCount     bool              `json:"npcs_count"`      // whether Pioneer 2's NPC entries take enemy indexes
}

// Spot is where an enemy is placed: the map section ("room") it belongs to,
// its wave there, and its position relative to that section (see
// mapgeo.Section.ToWorld). Children share their parent's spot.
type Spot struct {
	Section int        `json:"section"`
	Wave    int        `json:"wave"`
	Pos     [3]float32 `json:"pos"`
}

// setEntry is the part of a 0x48-byte enemy set entry the expansion needs.
type setEntry struct {
	typ, children  int
	param2, param3 float32
	param6, param7 int16
	section, wave  int
	pos            [3]float32
}

// ExpandEntry is expand for a quest's enemy entry (quest.Enemy fields):
// the kind of each enemy index the entry takes.
func ExpandEntry(typ, children int, param2, param3 float32, param6, param7 int16) []int {
	return expand(setEntry{typ: typ, children: children, param2: param2, param3: param3, param6: param6, param7: param7})
}

func parseSet(d []byte) []setEntry {
	var out []setEntry
	for o := 0; o+0x48 <= len(d); o += 0x48 {
		out = append(out, setEntry{
			typ:      int(binary.LittleEndian.Uint16(d[o:])),
			children: int(binary.LittleEndian.Uint16(d[o+6:])),
			param2:   math.Float32frombits(binary.LittleEndian.Uint32(d[o+0x30:])),
			param3:   math.Float32frombits(binary.LittleEndian.Uint32(d[o+0x34:])),
			param6:   int16(binary.LittleEndian.Uint16(d[o+0x40:])),
			param7:   int16(binary.LittleEndian.Uint16(d[o+0x42:])),
			section:  int(binary.LittleEndian.Uint16(d[o+0x0C:])),
			wave:     int(binary.LittleEndian.Uint16(d[o+0x0E:])),
			pos: [3]float32{math.Float32frombits(binary.LittleEndian.Uint32(d[o+0x14:])),
				math.Float32frombits(binary.LittleEndian.Uint32(d[o+0x18:])), math.Float32frombits(binary.LittleEndian.Uint32(d[o+0x1C:]))},
		})
	}
	return out
}

func clamp3(v int16) int { return int(min(max(v, 0), 2)) }

func repeat(kind, n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = kind
	}
	return out
}

// expand turns one set entry into the enemy indexes the game gives it:
// one per enemy, plus the children some enemies bring (a Monest's 30
// Mothmants, a Canane's 8 Canadines, a Bulclaw's 4 Claws, ...). The
// counts and variant fields follow newserv's map code; num_children is 0
// for every Episode 1 free-play entry except the bosses'.
func expand(e setEntry) []int {
	kids := func(def int) int {
		if e.children > 0 {
			return e.children
		}
		return def
	}
	switch e.typ {
	case 0x40:
		return []int{1}
	case 0x41:
		return []int{5}
	case 0x42:
		return append([]int{4}, repeat(3, kids(30))...)
	case 0x43:
		if e.param2 >= 1 {
			return []int{8}
		}
		return []int{7}
	case 0x44:
		return []int{9 + clamp3(e.param6)}
	case 0x60:
		return []int{12}
	case 0x61:
		return []int{13}
	case 0x62:
		return []int{15}
	case 0x63:
		return []int{16 + clamp3(e.param6)}
	case 0x64:
		k := 19
		if e.param7&1 != 0 {
			k = 20
		}
		return repeat(k, 1+min(kids(4), 4))
	case 0x65:
		return []int{21, 23, 22} // Pan Arms, Hidoom, Migium
	case 0x80:
		if e.param6 != 0 {
			return []int{50}
		}
		return []int{24}
	case 0x81:
		return []int{25}
	case 0x82:
		if e.param2 >= 1 {
			return repeat(27, 1+kids(4))
		}
		return repeat(26, 1+kids(4))
	case 0x83:
		return []int{28}
	case 0x84:
		return append([]int{29}, repeat(28, 8)...)
	case 0x85:
		return []int{49}
	case 0xA0:
		return []int{30}
	case 0xA1:
		return []int{31, 32, 33}
	case 0xA2:
		return []int{34}
	case 0xA3:
		return []int{35}
	case 0xA4:
		return []int{36}
	case 0xA5:
		return []int{37}
	case 0xA6:
		return []int{41 + clamp3(e.param6)}
	case 0xA7:
		return append([]int{40}, repeat(38, 4)...)
	case 0xA8:
		return []int{38}
	case 0xC0:
		return []int{44}
	case 0xC1:
		return repeat(45, 1+e.children)
	case 0xC2:
		return repeat(46, 1+e.children)
	case 0xC5:
		return []int{46}
	case 0xC8:
		return []int{47}
	}
	if e.typ < 0x40 || (e.typ >= 0x45 && e.typ <= 0x4F) || e.typ == 0xA9 {
		return []int{kindNPC}
	}
	return []int{kindUnknown}
}

// SetKey names an area's enemy set file: area, layout, entity set.
func SetKey(area, layout, entities int) string {
	return fmt.Sprintf("%02X-%02d-%02d", area, layout, entities)
}

// setFile is the SET/ file holding an area layout's enemies.
func setFile(a mapgeo.Area, layout, entities int) string {
	scene := a.Scene(layout)
	if a.Entities > 1 {
		scene += fmt.Sprintf("_%02d", entities)
	}
	return "PSO/SET/" + scene + "E.DAT"
}

// enemyModel says where an enemy's model is: a BML inside an area's GSL
// (or a BML file of its own when gsl is empty) and the NJ member.
type enemyModel struct {
	kind          int
	gsl, bml, njm string
}

var enemyModels = []enemyModel{
	{1, "GSL_FOREST02.GSL", "bm_ene_bm2_moja.bml", "bm2c_s_moj_body.nj"},
	{3, "GSL_FOREST01.GSL", "bm_ene_bm3_fly.bml", "bm3_fly_body.nj"},
	{4, "GSL_FOREST01.GSL", "bm_ene_bm3_fly.bml", "bm3_s_nest.nj"},
	{5, "GSL_FOREST01.GSL", "bm_ene_lappy.bml", "re3_b_lappy_base.nj"},
	{7, "GSL_FOREST01.GSL", "bm_ene_bm5_wolf.bml", "bm5_s_kem_body.nj"},
	{8, "GSL_FOREST01.GSL", "bm_ene_bm5_wolf.bml", "bm5_s_keml_body.nj"},
	{9, "GSL_FOREST01.GSL", "bm_ene_re8_b_beast.bml", "re8_b_beast_wola_body.nj"},
	{10, "GSL_FOREST01.GSL", "bm_ene_re8_b_beast.bml", "re8_b_rdbeast_wola_body.nj"},
	{11, "GSL_FOREST01.GSL", "bm_ene_re8_b_beast.bml", "re8_b_srdbeast_wola_body.nj"},
	{12, "GSL_CAVE01.GSL", "bm_ene_grass.bml", "re1_b_grass_base.nj"},
	{13, "GSL_CAVE01.GSL", "bm_ene_re2_flower.bml", "re2_b_flower_root.nj"},
	{15, "GSL_CAVE01.GSL", "bm_ene_nanodrago.bml", "bm6_s_drc_body.nj"},
	{16, "GSL_CAVE01.GSL", "bm_ene_bm1_shark.bml", "bm1_s_wala_body.nj"},
	{17, "GSL_CAVE01.GSL", "bm_ene_bm1_shark.bml", "bm1f_s_wala_body.nj"},
	{18, "GSL_CAVE01.GSL", "bm_ene_bm1_shark.bml", "bm1tl_s_wala_body.nj"},
	{19, "GSL_CAVE02.GSL", "bm4_ps_ma_body.bml", "bm4_ps_ma_body.nj"},
	{21, "GSL_CAVE01.GSL", "bm7_s_paa_body.bml", "bm7_s_paa_body.nj"},
	{22, "GSL_CAVE01.GSL", "bm7_s_paa_body.bml", "bm7_s_pal_body.nj"},
	{23, "GSL_CAVE01.GSL", "bm7_s_paa_body.bml", "bm7_s_par_body.nj"},
	{24, "GSL_MACHINE01.GSL", "bm_ene_dubchik.bml", "me2_y_me2.nj"},
	{50, "GSL_MACHINE01.GSL", "bm_ene_dubchik.bml", "me2_y_me2_2.nj"},
	{25, "GSL_MACHINE01.GSL", "bm_ene_gyaranzo.bml", "me4_y_me4.nj"},
	{26, "GSL_MACHINE01.GSL", "bm_ene_me3_shinowa.bml", "me3_y_me3.nj"},
	{28, "GSL_MACHINE01.GSL", "bm_ene_me1_mb.bml", "me1_y_mb.nj"},
	{29, "GSL_MACHINE01.GSL", "bm_ene_me1_mb.bml", "me1n_y_mb.nj"},
	{30, "GSL_ANCIENT01.GSL", "bm_ene_df1_saver.bml", "df1_s_kil_body.nj"},
	{31, "GSL_ANCIENT01.GSL", "bm_ene_re4_sorcerer.bml", "re4_b_sorcer_body.nj"},
	{32, "GSL_ANCIENT01.GSL", "bm_ene_re4_sorcerer.bml", "re4_b_bit.nj"},
	{34, "GSL_ANCIENT02.GSL", "bm_ene_darkgunner.bml", "re5_b_gunner_body.nj"},
	{36, "GSL_ANCIENT02.GSL", "bm_ene_df2_bringer.bml", "bm8_s_kb_body.nj"},
	{37, "GSL_ANCIENT01.GSL", "bm_ene_re7_berura.bml", "re7_b_bell_body.nj"},
	{38, "GSL_ANCIENT01.GSL", "bm_ene_balclaw.bml", "re6_b_claw_body.nj"},
	{39, "GSL_ANCIENT01.GSL", "bm_ene_balclaw.bml", "re6_b_bal_body.nj"},
	{40, "GSL_ANCIENT01.GSL", "bm_ene_balclaw.bml", "re6_b_bcbody.nj"},
	{41, "GSL_ANCIENT01.GSL", "bm_ene_df3_dimedian.bml", "df3_s_wala_body.nj"},
	{42, "GSL_ANCIENT01.GSL", "bm_ene_df3_dimedian.bml", "df3_sl_wala_body.nj"},
	{43, "GSL_ANCIENT01.GSL", "bm_ene_df3_dimedian.bml", "df3_ssl_wala_body.nj"},
	{44, "", "PSO/BM_BOSS1_DRAGON.BML", ""},
	{45, "", "PSO/BM_BOSS2_DE_ROL_LE.BML", ""},
	{46, "", "PSO/BM_BOSS3_VOLOPT.BML", ""},
	{47, "", "PSO/DARKFALZ_DAT.BML", ""},
}

// sideOn turns enemies whose bind pose spreads arms or wings wide (they
// have no animation applied) so they don't come out tiny.
var sideOn = map[int][2]float64{1: {65, -12}, 3: {150, -60}, 15: {150, -60}, 44: {150, -60}}

// Kinds that share another kind's model (rare and colour variants).
var sameModel = map[int]int{2: 1, 6: 5, 14: 13, 20: 19, 27: 26, 33: 32, 35: 34}

func extractEnemies(img *disc.Image, text Text, dir string, res *Result) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Pioneer 2's NPC entries take enemy indexes: checked with a real client
	// (Dec 2026), whose first hit in Forest 1 was index 34, set entry 14 (a
	// Booma of the first wave, where the player stood) after Pioneer 2's 20
	// NPCs.
	b := &Bestiary{Names: text[textEnemies], UltimateNames: text[textEnemiesUltimate],
		Images: map[int]string{}, Areas: map[int][]string{}, Sets: map[string][]int{}, Spots: map[string][]Spot{}, Doors: map[string][]Door{}, NPCsCount: true}
	for _, a := range mapgeo.Areas {
		layouts := max(a.Layouts, 1)
		for l := 0; l < layouts; l++ {
			for e := 0; e < max(a.Entities, 1); e++ {
				raw, err := img.ReadFile(setFile(a, l, e))
				if err != nil {
					continue
				}
				var kinds []int
				var spots []Spot
				for _, se := range parseSet(raw) {
					ks := expand(se)
					kinds = append(kinds, ks...)
					for range ks {
						spots = append(spots, Spot{Section: se.section, Wave: se.wave, Pos: se.pos})
					}
				}
				for _, k := range kinds {
					if k > 0 && !contains(b.Areas[k], a.Name) {
						b.Areas[k] = append(b.Areas[k], a.Name)
					}
				}
				b.Sets[SetKey(a.ID, l, e)] = kinds
				b.Spots[SetKey(a.ID, l, e)] = spots
				if objs, err := img.ReadFile(objFile(setFile(a, l, e))); err == nil {
					if doors := parseDoors(objs); len(doors) > 0 {
						b.Doors[SetKey(a.ID, l, e)] = doors
					}
				}
			}
		}
	}
	gsls := map[string][]arc.File{}
	for _, m := range enemyModels {
		file, err := enemyPart(img, gsls, m)
		if err != nil {
			res.Failed = append(res.Failed, fmt.Sprintf("enemy %s: %v", text.get(textEnemies, m.kind), err))
			continue
		}
		name := fmt.Sprintf("e%02d.png", m.kind)
		parts := []ninja.Part{file}
		view := [2]float64{30, -12}
		if v, ok := sideOn[m.kind]; ok {
			view = v
		}
		pic := ninja.Render(parts, ninja.Frame(parts, view[0], view[1], 192, 192), 192, 192)
		if err := writePNG(filepath.Join(dir, name), pic); err != nil {
			return err
		}
		b.Images[m.kind] = name
		res.Images++
	}
	for k, src := range sameModel {
		if f, ok := b.Images[src]; ok {
			b.Images[k] = f
		}
	}
	res.Enemies = len(b.Images)
	return saveJSON(filepath.Join(dir, "enemies.json"), b)
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// enemyPart loads an enemy's model with every texture its archive carries,
// then the area's texture sets (e.g. the Rappy's colours).
func enemyPart(img *disc.Image, gsls map[string][]arc.File, m enemyModel) (ninja.Part, error) {
	var bmlData []byte
	var area []arc.File
	if m.gsl == "" {
		raw, err := img.ReadFile(m.bml)
		if err != nil {
			return ninja.Part{}, err
		}
		bmlData = raw
	} else {
		files, ok := gsls[m.gsl]
		if !ok {
			raw, err := img.ReadFile("PSO/" + m.gsl)
			if err != nil {
				return ninja.Part{}, err
			}
			if files, err = arc.GSL(raw); err != nil {
				return ninja.Part{}, err
			}
			gsls[m.gsl] = files
		}
		f, ok := arc.Find(files, m.bml)
		if !ok {
			return ninja.Part{}, fmt.Errorf("%s not in %s", m.bml, m.gsl)
		}
		bmlData, area = f.Data, files
	}
	members, err := arc.BML(bmlData)
	if err != nil {
		return ninja.Part{}, err
	}
	tex := texSet{}
	var first []*image.NRGBA // the archive's first texture set, in order
	for _, mb := range members {
		if t, err := mb.TexData(); err == nil && t != nil {
			tex.addPVM(t)
			if first == nil {
				ts, _ := pvr.PVM(t)
				for _, x := range ts {
					var im *image.NRGBA
					if x.Texture != nil {
						im = x.Image
					}
					first = append(first, im)
				}
			}
		}
	}
	for _, g := range area {
		if strings.HasSuffix(strings.ToLower(g.Name), ".pvm") {
			d := g.Data
			if len(d) > 0 && d[0] != 'P' {
				if u, err := prs.Decompress(d, 8<<20); err == nil {
					d = u
				}
			}
			tex.addPVM(d)
		}
	}
	var nj arc.File
	ok := false
	if m.njm == "" { // the biggest model in the archive
		for _, mb := range members {
			if strings.HasSuffix(strings.ToLower(mb.Name), ".nj") && (!ok || mb.Size() > nj.Size()) {
				nj, ok = mb, true
			}
		}
	} else {
		nj, ok = arc.Find(members, m.njm)
	}
	if !ok {
		return ninja.Part{}, fmt.Errorf("%s not in %s", m.njm, m.bml)
	}
	d, err := nj.Unpack()
	if err != nil {
		return ninja.Part{}, err
	}
	p, err := tex.part(d)
	if err == nil && len(p.Tex) == 0 {
		// no texture list of its own: it uses its sibling's (a Monest's
		// nest uses the Mothmant's textures)
		p.Tex = first
	}
	return p, err
}

// LoadBestiary reads data/enemies/enemies.json.
func LoadBestiary(dataDir string) (*Bestiary, error) {
	b, err := os.ReadFile(filepath.Join(dataDir, "enemies", "enemies.json"))
	if err != nil {
		return nil, err
	}
	out := &Bestiary{}
	return out, json.Unmarshal(b, out)
}

// FloorSet is the enemy set a game uses on one floor.
type FloorSet struct{ Floor, Area, Layout, Entities int }

// Locate finds enemy index (as in subcommand 6x0A) in a game whose floors
// use sets: the floor it is on and its kind. The game numbers enemies
// across all floors in floor order.
func (b *Bestiary) Locate(sets []FloorSet, index int) (floor, kind int, ok bool) {
	base := 0
	for _, fs := range sets {
		kinds := b.Sets[SetKey(fs.Area, fs.Layout, fs.Entities)]
		n := 0
		for _, k := range kinds {
			if k != kindNPC || b.NPCsCount {
				n++
			}
		}
		if index < base+n {
			i := index - base
			for _, k := range kinds {
				if k == kindNPC && !b.NPCsCount {
					continue
				}
				if i == 0 {
					return fs.Floor, k, k > 0
				}
				i--
			}
		}
		base += n
	}
	return 0, 0, false
}

// PlacedEnemy is one enemy index of a free game: its kind and spot.
type PlacedEnemy struct {
	Index int
	Floor int
	Kind  int
	Spot  Spot
}

// Placed lists every enemy index of a game whose floors use sets, numbered
// as Locate numbers them (across floors, in floor order, NPCs included when
// they take indexes). Spot is zero when the bestiary predates Spots.
func (b *Bestiary) Placed(sets []FloorSet) []PlacedEnemy {
	var out []PlacedEnemy
	base := 0
	for _, fs := range sets {
		key := SetKey(fs.Area, fs.Layout, fs.Entities)
		kinds, spots := b.Sets[key], b.Spots[key]
		i := 0
		for j, k := range kinds {
			if k == kindNPC && !b.NPCsCount {
				continue
			}
			pe := PlacedEnemy{Index: base + i, Floor: fs.Floor, Kind: k}
			if j < len(spots) {
				pe.Spot = spots[j]
			}
			if k > 0 {
				out = append(out, pe)
			}
			i++
		}
		base += i
	}
	return out
}

// Name returns a kind's name (ultimate: the Ultimate difficulty's names).
func (b *Bestiary) Name(kind int, ultimate bool) string {
	names := b.Names
	if ultimate && kind < len(b.UltimateNames) && b.UltimateNames[kind] != "" {
		names = b.UltimateNames
	}
	if kind > 0 && kind < len(names) {
		return names[kind]
	}
	return ""
}
