package gamedata

import (
	"strings"
	"testing"
)

func field(t *testing.T, b Breakdown, name string) ByteField {
	t.Helper()
	for _, f := range b.Fields {
		if f.Name == name {
			return f
		}
	}
	t.Fatalf("no field %q in %+v", name, b.Fields)
	return ByteField{}
}

func TestExplainWeapon(t *testing.T) {
	c := &Catalog{Items: []Item{{Code: "000100", Kind: "Weapon", Name: "Saber", Stats: &ItemStats{ATPMin: 40, ATPMax: 55, MaxGrind: 35}}},
		Specials: []string{"", "Draw", "Drain"}}
	c.index()
	// Saber +3, special 2 (Drain), unidentified; Native 20%, Hit 10%; item 0x00610007; no data2.
	b, err := ParseItemHex("00 01 00 03 82 00 01 14 05 0A 00 00  07 00 61 00  00 00 00 00")
	if err != nil {
		t.Fatal(err)
	}
	x := c.Explain(b)
	if x.Item.Name != "Drain Saber" || x.Grind != 3 || x.MaxGrind != 35 {
		t.Errorf("item %+v grind %d/%d", x.Item, x.Grind, x.MaxGrind)
	}
	if f := field(t, x, "special + flags"); !strings.Contains(f.Value, "Drain") || !strings.Contains(f.Value, "unidentified") {
		t.Errorf("special %+v", f)
	}
	if f := field(t, x, "attribute 1 amount"); f.Value != "20%" {
		t.Errorf("attr %+v", f)
	}
	if f := field(t, x, "item id"); !strings.Contains(f.Note, "client 3") || !strings.Contains(f.Note, "+ 7") {
		t.Errorf("id %+v", f)
	}
	// Every byte is covered exactly once.
	var seen [ItemSize]int
	for _, f := range x.Fields {
		for i := f.Off; i < f.Off+f.Len; i++ {
			seen[i]++
		}
	}
	for i, n := range seen {
		if n != 1 {
			t.Errorf("byte %d covered %d times", i, n)
		}
	}
}

func TestExplainKinds(t *testing.T) {
	for _, tc := range []struct{ hex, field, want string }{
		{"010100000002050003000000", "slots", "2"},
		{"010100000002050003000000", "DEF bonus", "+5"},
		{"010302000000050000000000", "modifier", "+5"},
		{"030A0100000100000000000000000000", "stack", "×1"},
		{"030200000400000000000000", "technique", "4"},
		{"02050A00F401000000000000 00000100 1E2A0103", "synchro", "30%"},
		{"040000000000000000000000 00000000 78000000", "amount", "120 meseta"},
	} {
		b, err := ParseItemHex(tc.hex)
		if err != nil {
			t.Fatal(tc.hex, err)
		}
		x := (*Catalog)(nil).Explain(b)
		if f := field(t, x, tc.field); !strings.HasPrefix(f.Value, tc.want) {
			t.Errorf("%s %s = %q, want %q", tc.hex, tc.field, f.Value, tc.want)
		}
		var seen [ItemSize]int
		for _, f := range x.Fields {
			for i := f.Off; i < f.Off+f.Len; i++ {
				seen[i]++
			}
		}
		for i, n := range seen {
			if n != 1 {
				t.Errorf("%s: byte %d covered %d times", tc.hex, i, n)
			}
		}
	}
	if _, err := ParseItemHex("zz"); err == nil {
		t.Error("bad hex accepted")
	}
}
