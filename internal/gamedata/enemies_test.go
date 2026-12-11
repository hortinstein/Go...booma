package gamedata

import (
	"slices"
	"testing"
)

func TestExpand(t *testing.T) {
	cases := []struct {
		e    setEntry
		want []int
	}{
		{setEntry{typ: 0x44, param6: 1}, []int{10}},        // Gobooma
		{setEntry{typ: 0x43, param2: 1}, []int{8}},         // Barbarous Wolf
		{setEntry{typ: 0x63, param6: 2}, []int{18}},        // Guil Shark
		{setEntry{typ: 0x65}, []int{21, 23, 22}},           // Pan Arms, Hidoom, Migium
		{setEntry{typ: 0xA1}, []int{31, 32, 33}},           // Chaos Sorcerer and Bees
		{setEntry{typ: 0x05}, []int{kindNPC}},              // Pioneer 2 NPC
		{setEntry{typ: 0x64, param7: 1}, repeat(20, 5)},    // Pouilly Slime and 4 children
		{setEntry{typ: 0x42, children: 2}, []int{4, 3, 3}}, // Monest with 2 Mothmants
		{setEntry{typ: 0xA7}, append([]int{40}, repeat(38, 4)...)},
	}
	for _, c := range cases {
		if got := expand(c.e); !slices.Equal(got, c.want) {
			t.Errorf("expand(%+v) = %v, want %v", c.e, got, c.want)
		}
	}
	if got := len(expand(setEntry{typ: 0x42})); got != 31 {
		t.Errorf("Monest expands to %d, want 31", got)
	}
}

func TestLocate(t *testing.T) {
	b := &Bestiary{Names: []string{"Unknown", "Hildebear", "", "Mothmant", "Monest", "Rag Rappy"},
		UltimateNames: []string{"Unknown", "Hildelt", "", "Mothvert", "Mothvist", "El Rappy"},
		Sets: map[string][]int{
			SetKey(0, 0, 0): {kindNPC, kindNPC},
			SetKey(1, 0, 2): {5, 4, 3, 3},
			SetKey(2, 0, 1): {1},
		}}
	sets := []FloorSet{{0, 0, 0, 0}, {1, 1, 0, 2}, {2, 2, 0, 1}}
	for _, c := range []struct{ index, floor, kind int }{{0, 1, 5}, {1, 1, 4}, {3, 1, 3}, {4, 2, 1}} {
		f, k, ok := b.Locate(sets, c.index)
		if !ok || f != c.floor || k != c.kind {
			t.Errorf("Locate(%d) = %d %d %v, want floor %d kind %d", c.index, f, k, ok, c.floor, c.kind)
		}
	}
	if _, _, ok := b.Locate(sets, 5); ok {
		t.Error("index past the last floor located")
	}
	b.NPCsCount = true // then Pioneer 2's two NPCs come first
	if f, k, _ := b.Locate(sets, 2); f != 1 || k != 5 {
		t.Errorf("with NPCs counted, index 2 = floor %d kind %d", f, k)
	}
	if b.Name(5, true) != "El Rappy" || b.Name(5, false) != "Rag Rappy" || b.Name(99, false) != "" {
		t.Error("names")
	}
}

func TestDescribe(t *testing.T) {
	c := &Catalog{Items: []Item{{Code: "000100", Kind: "Weapon", Name: "Saber", Image: "w01.png"}, {Code: "030000", Kind: "Tool", Name: "Monomate"},
		{Code: "030200", Kind: "Tool", Name: "Disk:"}},
		Specials: []string{"", "Draw"}, Techniques: []string{"Foie", "Gifoie"}}
	c.byCode = map[string]*Item{}
	for i := range c.Items {
		c.byCode[c.Items[i].Code] = &c.Items[i]
	}
	cases := []struct {
		d            [12]byte
		name, detail string
	}{
		{[12]byte{0, 1, 0, 3, 1, 0, 2, 15}, "Draw Saber", "+3 0/15/0/0|0"},
		{[12]byte{3, 0, 0, 0, 0, 4}, "Monomate", "x4"},
		{[12]byte{3, 2, 4, 0, 1}, "Disk:Gifoie", "Lv.5"},
		{[12]byte{4}, "Meseta", ""},
	}
	for _, x := range cases {
		got := c.Describe(x.d)
		if got.Name != x.name || got.Detail != x.detail {
			t.Errorf("Describe(% x) = %q %q, want %q %q", x.d, got.Name, got.Detail, x.name, x.detail)
		}
	}
	if got := (*Catalog)(nil).Describe([12]byte{1, 2, 5}); got.Kind != "Shield" || got.Name != "Shield 010205" {
		t.Errorf("nil catalog: %+v", got)
	}
}
