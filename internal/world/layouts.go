package world

import (
	"math/rand/v2"

	"bogoma/internal/mapgeo"
	"bogoma/internal/protocol"
)

// RandomVariations picks each floor's map layout and entity set the way
// retail servers do (newserv generate_variations): uniformly among the
// online free-play choices, Forest 1 x 5, the Caves, Mines and Ruins 3 x 2,
// everything else fixed. Derived from the game's seed, so a game's layouts
// are reproducible from its seed.
func RandomVariations(seed uint32) protocol.Variations {
	var v protocol.Variations
	rng := rand.New(rand.NewPCG(uint64(seed), 0x5653))
	for floor := range v {
		if floor >= len(mapgeo.Areas) {
			continue
		}
		a := mapgeo.Areas[floor] // Episode 1: floor number = area number
		if a.Layouts > 1 {
			v[floor][0] = uint32(rng.IntN(a.Layouts))
		}
		if a.Entities > 1 {
			v[floor][1] = uint32(rng.IntN(a.Entities))
		}
	}
	return v
}

// FloorLayout says which map a floor of a room uses.
type FloorLayout struct {
	Floor    int    `json:"floor"`
	Area     int    `json:"area"`
	Name     string `json:"name"`
	Layout   int    `json:"layout"`
	Entities int    `json:"entities"`
	Key      string `json:"key"` // data/maps key, e.g. "03-02"
	Scene    string `json:"scene"`
	// Quest is set when a quest is running: quests choose their own layout
	// (map_designate in the script). BoGoma's built-in quests use layout 0;
	// for imported quests layout 0 is assumed.
	Quest bool `json:"quest,omitempty"`
}

func (r *Room) floorLayouts() []FloorLayout {
	var out []FloorLayout
	for floor, a := range mapgeo.Areas {
		v := r.Variations[floor]
		fl := FloorLayout{Floor: floor, Area: a.ID, Name: a.Name, Layout: int(v[0]), Entities: int(v[1])}
		if r.QuestID != "" {
			fl.Layout, fl.Entities, fl.Quest = 0, 0, true
		}
		fl.Key, fl.Scene = mapgeo.Key(a.ID, fl.Layout), a.Scene(fl.Layout)
		out = append(out, fl)
	}
	return out
}
