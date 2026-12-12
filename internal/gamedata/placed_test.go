package gamedata

import "testing"

// TestPlaced: enemy indexes number across floors in floor order, NPCs take
// indexes, and children share their parent's spot.
func TestPlaced(t *testing.T) {
	b := &Bestiary{NPCsCount: true, Sets: map[string][]int{
		SetKey(0, 0, 0): {kindNPC, kindNPC},
		SetKey(1, 0, 0): {9, 4, 3, 3},
	}, Spots: map[string][]Spot{
		SetKey(1, 0, 0): {{Section: 2, Wave: 1, Pos: [3]float32{1, 0, 2}}, {Section: 3}, {Section: 3}, {Section: 3}},
	}}
	got := b.Placed([]FloorSet{{Floor: 0, Area: 0}, {Floor: 1, Area: 1}})
	if len(got) != 4 || got[0].Index != 2 || got[0].Kind != 9 || got[0].Spot.Section != 2 || got[3].Index != 5 || got[3].Spot.Section != 3 {
		t.Errorf("placed: %+v", got)
	}
	for i, k := range b.Sets[SetKey(1, 0, 0)] {
		if l, kind, ok := b.Locate([]FloorSet{{Floor: 0, Area: 0}, {Floor: 1, Area: 1}}, got[i].Index); !ok || l != 1 || kind != k {
			t.Errorf("Locate disagrees at %d: floor %d kind %d", got[i].Index, l, kind)
		}
	}
	if k := ExpandEntry(0x42, 0, 0, 0, 0, 0); len(k) != 31 || k[0] != 4 {
		t.Errorf("Monest expands to %d", len(k))
	}
}
