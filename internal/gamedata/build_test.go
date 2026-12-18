package gamedata

import (
	"strings"
	"testing"
)

func buildCatalog() *Catalog {
	return &Catalog{
		Items: []Item{
			{Code: "000100", Kind: "Weapon", Name: "Saber", Stats: &ItemStats{MaxGrind: 35}},
			{Code: "010100", Kind: "Armor", Name: "Frame", Stats: &ItemStats{DFP: 5, EVP: 5, DFPRange: 2, EVPRange: 2}},
			{Code: "010200", Kind: "Shield", Name: "Barrier"},
			{Code: "010300", Kind: "Unit", Name: "Knight/Power"},
			{Code: "030000", Kind: "Tool", Name: "Monomate"},
			{Code: "030200", Kind: "Tool", Name: "Disk:"},
			{Code: "0201", Kind: "Mag", Name: "Varuna"},
		},
		Specials:   []string{"", "Draw", "Drain", "Fill"},
		Techniques: []string{"Foie", "Gifoie", "Rafoie"},
	}
}

func TestBuild(t *testing.T) {
	c := buildCatalog()
	for _, tc := range []struct {
		spec BuildSpec
		hex  string
		name string
		warn string
	}{
		{BuildSpec{Code: "000100", Grind: 10, Special: 2, Attrs: [3]Attr{{1, 30}, {5, 15}}}, "0001000A0200011E050F0000", "Drain Saber +10 30/0/0/0|15", ""},
		{BuildSpec{Code: "000100", Attrs: [3]Attr{{1, 10}, {2, 10}, {3, -5}}}, "000100000000010A020A03FB", "Saber 10/10/-5/0|0", "won't be tagged"},
		{BuildSpec{Code: "000100", Unidentified: true}, "000100008000000000000000", "Saber", "Tekker"},
		{BuildSpec{Code: "010100", Slots: 4, DEF: 2, EVP: 9}, "010100000004020009000000", "Frame 4 slots", "more than a drop can roll"},
		{BuildSpec{Code: "010200", DEF: 7, Wrapped: true}, "010200004000070000000000", "Barrier", "present"},
		{BuildSpec{Code: "010300", Modifier: -2}, "010300000000FEFF00000000", "Knight/Power", ""},
		{BuildSpec{Code: "030000", Count: 7}, "030000000007000000000000", "Monomate x7", ""},
		{BuildSpec{Code: "0302", Tech: 2, Level: 15}, "03020E000201000000000000", "Disk:Rafoie Lv.15", ""},
	} {
		b, err := c.Build(tc.spec)
		if err != nil {
			t.Errorf("%+v: %v", tc.spec, err)
			continue
		}
		name := strings.TrimSpace(b.Item.Name + " " + b.Item.Detail)
		if b.Hex != tc.hex || name != tc.name {
			t.Errorf("%+v: %s %q, want %s %q", tc.spec, b.Hex, name, tc.hex, tc.name)
		}
		if got := strings.Join(b.Warnings, " "); (tc.warn == "") != (got == "") || !strings.Contains(got, tc.warn) {
			t.Errorf("%+v: warnings %q, want %q", tc.spec, got, tc.warn)
		}
	}
	for _, bad := range []BuildSpec{
		{Code: "000100", Grind: 36},
		{Code: "000100", Special: 4},
		{Code: "000100", Attrs: [3]Attr{{1, 10}, {1, 20}}},
		{Code: "000100", Attrs: [3]Attr{{6, 10}}},
		{Code: "000100", Attrs: [3]Attr{{2, 101}}},
		{Code: "000100", Attrs: [3]Attr{{0, 10}}},
		{Code: "000100", Count: 2},
		{Code: "010100", Slots: 5},
		{Code: "010200", Slots: 1},
		{Code: "010100", DEF: 300},
		{Code: "010300", Modifier: 3},
		{Code: "010100", Unidentified: true},
		{Code: "030000", Count: 11},
		{Code: "030000", Count: 3, Wrapped: true},
		{Code: "0302", Tech: 3, Level: 1},
		{Code: "0302", Tech: 0, Level: 31},
		{Code: "0201", Grind: 1},
		{Code: "0299"},
		{Code: "0201", Mag: &MagSpec{DEF: 100, POW: 101, PB: [3]int{-1, -1, -1}}},
		{Code: "0201", Mag: &MagSpec{PB: [3]int{1, 1, -1}}},
		{Code: "0201", Mag: &MagSpec{Synchro: 121, PB: [3]int{-1, -1, -1}}},
		{Code: "0201", Mag: &MagSpec{Color: 18, PB: [3]int{-1, -1, -1}}},
		{Code: "0201", Mag: &MagSpec{PB: [3]int{-1, -1, 5}}},
		{Code: "000100", Mag: &MagSpec{}},
		{Code: "04"},
		{Code: "009900"},
		{Code: "zz"},
	} {
		if _, err := c.Build(bad); err == nil {
			t.Errorf("%+v: no error", bad)
		}
	}
	// Without a catalog the layouts still work, with generic limits.
	if b, err := (*Catalog)(nil).Build(BuildSpec{Code: "000100", Grind: 50}); err != nil || b.Hex != "000100320000000000000000" {
		t.Errorf("nil catalog: %+v %v", b, err)
	}
	// What Build writes, Explain reads back.
	b, _ := c.Build(BuildSpec{Code: "000100", Grind: 5, Special: 1, Attrs: [3]Attr{{4, 25}}})
	var raw [ItemSize]byte
	copy(raw[:], b.Data1[:])
	if ex := c.Explain(raw); ex.Grind != 5 || ex.Item.Name != "Draw Saber" {
		t.Errorf("explain: %+v", ex.Item)
	}
}

func TestBuildMag(t *testing.T) {
	c := buildCatalog()
	m := &MagSpec{DEF: 5, POW: 100, DEX: 45, MIND: 0, Synchro: 120, IQ: 200, PB: [3]int{2, 0, 4}, Color: 3}
	b, err := c.Build(BuildSpec{Code: "0201", Mag: m})
	if err != nil {
		t.Fatal(err)
	}
	// level 150 = 0x96; centre Golla (2), right Farlla (0) << 3, left Leilla:
	// the unused blasts are 1, 3, 4, 5, so Leilla is the third (2 << 6).
	if b.Hex != "02019682F401102794110000" || b.Hex2 != "78C80703" {
		t.Errorf("got %s %s", b.Hex, b.Hex2)
	}
	if b.Item.Name != "Varuna" {
		t.Errorf("name %q", b.Item.Name)
	}
	var raw [ItemSize]byte
	copy(raw[:], b.Data1[:])
	copy(raw[16:], b.Data2[:])
	if pb, ok := MagPBs(raw[3], raw[18]); !ok || pb != m.PB {
		t.Errorf("photon blasts read back %v %v", pb, ok)
	}
	if p := c.Check(raw); len(p) != 0 {
		t.Errorf("a built mag is flagged: %v", p)
	}
	// Every slot combination round-trips.
	for c0 := -1; c0 < 6; c0++ {
		for c1 := -1; c1 < 6; c1++ {
			for c2 := -1; c2 < 6; c2++ {
				pb := [3]int{c0, c1, c2}
				w, f, err := encodeMagPBs(pb)
				if err != nil {
					continue
				}
				if got, ok := MagPBs(w, f); !ok || got != pb {
					t.Errorf("%v → %02X %02X → %v %v", pb, w, f, got, ok)
				}
			}
		}
	}
}
