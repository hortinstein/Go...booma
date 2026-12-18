package gamedata

import (
	"strings"
	"testing"
)

func checkCatalog() *Catalog {
	c := &Catalog{Items: []Item{
		{Code: "000100", Kind: "Weapon", Name: "Saber", Stats: &ItemStats{MaxGrind: 35}},
		{Code: "010100", Kind: "Armor", Name: "Frame", Stats: &ItemStats{DFP: 5, EVP: 5, DFPRange: 2, EVPRange: 2}},
		{Code: "010200", Kind: "Shield", Name: "Barrier", Stats: &ItemStats{DFPRange: 2, EVPRange: 2}},
		{Code: "010300", Kind: "Unit", Name: "Knight/Power"},
		{Code: "030000", Kind: "Tool", Name: "Monomate"},
	}, Specials: []string{"", "Draw", "Drain"}, Techniques: []string{"Foie", "Reverser", "Anti"}}
	c.index()
	return c
}

func TestCheck(t *testing.T) {
	c := checkCatalog()
	for _, tc := range []struct {
		name, hex string
		verdict   string
		want      string // part of the first problem's text
	}{
		{"clean Saber +3 Native 20% Hit 10%", "000100038200011405 0A0000 07006100 00000000", "", ""},
		{"bot-tagged Saber", "000100000000000000 00002A 07006100 00000000", "", ""},
		{"grind past max", "000100240000000000 000000 07006100 00000000", Illegal, "stops at +35"},
		{"attribute over 100", "000100000000017800 000000 07006100 00000000", Illegal, "120%"},
		{"same attribute twice", "000100000000011401 140000 07006100 00000000", Illegal, "twice"},
		{"odd attribute", "000100000000011300 000000 07006100 00000000", Suspicious, "multiple of 5"},
		{"special out of range", "000100000500000000 000000 07006100 00000000", Illegal, "Special 5"},
		{"not on the disc", "00017F000000000000 000000 07006100 00000000", Illegal, "isn't in this disc"},
		{"armor bonus over range", "010100000004090000 000000 07006100 00000000", Illegal, "DEF bonus +9"},
		{"shield with slots", "010200000002000000 000000 07006100 00000000", Illegal, "shields have none"},
		{"unit modifier", "010300000000050000 000000 07006100 00000000", Illegal, "+5"},
		{"mag level mismatch", "02000500F40164000000 0000 07006100 0A050100", Illegal, "add up to 6"},
		{"mag synchro", "02000500F40100000000 0000 07006100 C8050100", Illegal, "Synchro 200"},
		{"tool stack", "03000000000B00000000 0000 07006100 00000000", Illegal, "stack of 11"},
		{"Reverser Lv.5", "03020400010000000000 0000 07006100 00000000", Illegal, "Reverser only goes to Lv.1"},
		{"Foie Lv.30 is fine", "03021D00000000000000 0000 07006100 00000000", "", ""},
		{"meseta pile", "04000000000000000000 0000 07006100 40420F00", Illegal, "1000000 meseta"},
		{"no such type", "05000000000000000000 0000 07006100 00000000", Illegal, "type 05"},
	} {
		b, err := ParseItemHex(tc.hex)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		ps := c.Check(b)
		if v := Verdict(ps); v != tc.verdict {
			t.Errorf("%s: verdict %q, want %q: %+v", tc.name, v, tc.verdict, ps)
			continue
		}
		if tc.want != "" && !strings.Contains(ps[0].Text, tc.want) {
			t.Errorf("%s: %q lacks %q", tc.name, ps[0].Text, tc.want)
		}
		// Explain carries the same verdict, and problems name real fields.
		x := c.Explain(b)
		if x.Verdict != tc.verdict {
			t.Errorf("%s: Explain verdict %q", tc.name, x.Verdict)
		}
		names := map[string]bool{}
		for _, f := range x.Fields {
			names[f.Name] = true
		}
		for _, p := range ps {
			if !names[p.Field] {
				t.Errorf("%s: problem field %q is not a breakdown field", tc.name, p.Field)
			}
		}
	}
}

// Without disc data only the layouts are checked: a Saber +200 is still
// impossible, an unknown code isn't flagged.
func TestCheckWithoutCatalog(t *testing.T) {
	var c *Catalog
	b, _ := ParseItemHex("00017FC8000000000000000007006100")
	ps := c.Check(b)
	if Verdict(ps) != Illegal || len(ps) != 1 || !strings.Contains(ps[0].Text, "+200") {
		t.Fatalf("%+v", ps)
	}
}
