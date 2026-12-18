package bots

import (
	"path/filepath"
	"strings"
	"testing"

	"bogoma/internal/gamedata"
)

func TestParseScript(t *testing.T) {
	steps, err := ParseScript("# hello\nsay Hi there\nwait 2.5\nmove 10 -20\ngoto nearest\nface 90\ndrop Saber +3 for Bogo\ndrop Monomate x2\nfollow nearest\nhome\nstop\n")
	if err != nil {
		t.Fatal(err)
	}
	ops := []string{}
	for _, s := range steps {
		ops = append(ops, s.Op)
	}
	if got := strings.Join(ops, ","); got != "say,wait,move,goto,face,drop,drop,follow,home,stop" {
		t.Fatalf("ops %s", got)
	}
	if steps[0].Line != 2 || steps[0].Text != "Hi there" || steps[1].Num[0] != 2.5 || steps[2].Num[1] != -20 {
		t.Errorf("parsed %+v", steps[:3])
	}
	if steps[5].Item != "Saber +3" || steps[5].Text != "Bogo" || steps[6].Text != "nearest" {
		t.Errorf("drops %+v %+v", steps[5], steps[6])
	}
	for _, bad := range []string{"jump", "wait", "wait soon", "move 1", "say", "goto", "drop"} {
		if _, err := ParseScript(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestParseItem(t *testing.T) {
	for _, c := range []struct {
		spec string
		hex  [12]byte
		name string
	}{
		{"Saber", [12]byte{0, 1, 0}, "Saber"},
		{"saber +5", [12]byte{0, 1, 0, 5}, "Saber +5"},
		{"Monomate x3", [12]byte{3, 0, 0, 0, 0, 3}, "Monomate x3"},
		{"trimate", [12]byte{3, 0, 2, 0, 0, 1}, "Trimate"},
		{"Frame", [12]byte{1, 1, 0}, "Frame"},
		{"000105", [12]byte{0, 1, 5}, "Weapon 000105"},
		{"#000100 +3", [12]byte{0, 1, 0, 3}, "Saber +3"},
		{"#030000 x4", [12]byte{3, 0, 0, 0, 0, 4}, "Monomate x4"},
	} {
		it, err := ParseItem(c.spec, nil)
		if err != nil {
			t.Errorf("%s: %v", c.spec, err)
			continue
		}
		if it.Data1 != c.hex || it.Name != c.name {
			t.Errorf("%s: % X %q", c.spec, it.Data1, it.Name)
		}
	}
	// Catalog codes pick one of several items that share a name.
	cat := &gamedata.Catalog{Items: []gamedata.Item{{Code: "001001", Kind: "Weapon", Name: "AGITO"}, {Code: "001002", Kind: "Weapon", Name: "AGITO"}}}
	if it, err := ParseItem("#001002 +1", cat); err != nil || it.Data1 != [12]byte{0, 0x10, 2, 1} || it.Name != "AGITO +1" {
		t.Errorf("#001002: % X %q %v", it.Data1, it.Name, err)
	}
	m, err := ParseItem("500 meseta", nil)
	if err != nil || m.Meseta != 500 || m.Data1[0] != 4 {
		t.Errorf("meseta: %+v %v", m, err)
	}
	for _, bad := range []string{"", "Excalibur", "Mono", "Saber x2", "Monomate +1", "Monomate x11", "05000000", "0 meseta", "Mon", "#0302", "#ZZ", "#0099"} {
		if _, err := ParseItem(bad, nil); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestTags(t *testing.T) {
	saber := [12]byte{0, 1, 0, 3}
	if !SetTag(&saber, 7) || saber[11] != 7 {
		t.Fatalf("tag % X", saber)
	}
	if tag, ok := ReadTag(saber); !ok || tag != 7 {
		t.Errorf("read %d %v", tag, ok)
	}
	if _, ok := ReadTag([12]byte{0, 1, 0, 3}); ok {
		t.Error("untagged weapon read as tagged")
	}
	threeAttrs := [12]byte{0, 1, 0, 0, 0, 0, 1, 10, 2, 10, 3, 10}
	if SetTag(&threeAttrs, 7) {
		t.Error("tagged over a third attribute")
	}
	if _, ok := ReadTag(threeAttrs); ok {
		t.Error("a third attribute read as a tag")
	}
	frame := [12]byte{1, 1}
	if SetTag(&frame, 7) {
		t.Error("tagged armor")
	}
}

func TestRules(t *testing.T) {
	r := Rule{Match: "gift | present"}
	if !r.Matches("Can I have a GIFT?") || !r.Matches("present pls") || r.Matches("hello") || r.Matches("gifted") {
		t.Error("match")
	}
	if (Rule{Match: "hi"}).Matches("this and that") || !(Rule{Match: "hi"}).Matches("Hi!") || !(Rule{Match: "thank you"}).Matches("oh, Thank  you.") {
		t.Error("word match")
	}
	if !(Rule{Match: "*"}).Matches("anything") {
		t.Error("* should match")
	}
	if got := Fill("Hi {name}, {bot} has {item}", "Bogo", "Gifty", "a Saber"); got != "Hi Bogo, Gifty has a Saber" {
		t.Error(got)
	}
}

func TestStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bots.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Put(Example())
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != "gifty" || a.Tag != 1 {
		t.Fatalf("created %+v", a)
	}
	b := Example()
	if _, err := s.Put(b); err == nil {
		t.Error("duplicate name accepted")
	}
	b.Name = "Gifty Two"
	if b, err = s.Put(b); err != nil || b.ID != "gifty-two" || b.Tag != 2 {
		t.Fatalf("second %+v %v", b, err)
	}
	bad := Example()
	bad.Name, bad.Script = "Broken", "dance"
	if _, err := s.Put(bad); err == nil {
		t.Error("bad script accepted")
	}
	bad.Script, bad.Rules = "", []Rule{{Match: "x", Drop: "Excalibur"}}
	if _, err := s.Put(bad); err == nil {
		t.Error("bad drop accepted")
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s2.List()) != 2 {
		t.Fatalf("reloaded %d", len(s2.List()))
	}
	if d, ok := s2.ByTag(2); !ok || d.Name != "Gifty Two" {
		t.Errorf("by tag: %+v", d)
	}
}

func TestLookClamped(t *testing.T) {
	d := Example()
	d.Class = 4 // RAcast: no hair or costumes
	d.Look.Hair, d.Look.Costume, d.Look.Head = 6, 3, 8
	if err := d.Validate(nil); err != nil {
		t.Fatal(err)
	}
	if d.Look.Hair != 0 || d.Look.Costume != 0 || d.Look.Head != 3 || d.Look.ClassFlags != 0x51 {
		t.Errorf("look not fitted to RAcast: %+v", *d.Look)
	}
}

func TestLibrary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bot_items.json")
	lib, err := OpenLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	it, err := lib.Put(CustomItem{Label: "Gifty's Blade", Spec: gamedata.BuildSpec{Code: "000100", Grind: 7, Attrs: [3]gamedata.Attr{{Type: 4, Amount: 40}}}})
	if err != nil {
		t.Fatal(err)
	}
	if it.ID != "gifty-s-blade" || it.Hex != "000100070000042800000000" {
		t.Fatalf("saved %+v", it)
	}
	if _, err := lib.Put(CustomItem{Label: "gifty's blade", Spec: gamedata.BuildSpec{Code: "000100"}}); err == nil {
		t.Error("duplicate label accepted")
	}
	if _, err := lib.Put(CustomItem{Label: "Too much", Spec: gamedata.BuildSpec{Code: "000100", Grind: 999}}); err == nil {
		t.Error("bad roll accepted")
	}

	store, _ := Open("")
	store.Library, _ = OpenLibrary(path) // reloaded from disk
	got, err := store.Resolve("@gifty-s-blade", nil)
	if err != nil || got.Name != "Gifty's Blade" || got.Data1 != [12]byte{0, 1, 0, 7, 0, 0, 4, 40} || !Taggable(got.Data1) {
		t.Fatalf("resolve: %+v %v", got, err)
	}
	if _, err := store.Resolve("@nope", nil); err == nil {
		t.Error("unknown @item resolved")
	}
	d := Example()
	d.Rules[1].Drop = "@gifty-s-blade"
	d.Script = "drop @gifty-s-blade for nearest\nwait 5"
	if _, err := store.Put(d); err != nil {
		t.Fatal(err)
	}
	d2 := Example()
	d2.Name, d2.Rules[1].Drop = "Other", "@missing"
	if _, err := store.Put(d2); err == nil {
		t.Error("bot with a missing @item saved")
	}
	if u := store.UsesItem("gifty-s-blade"); len(u) != 1 || u[0] != "Gifty" {
		t.Errorf("uses: %v", u)
	}
	if err := store.Library.Delete("gifty-s-blade"); err != nil || len(store.Library.List()) != 0 {
		t.Errorf("delete: %v", err)
	}
}

func TestMagBytes(t *testing.T) {
	// 16 bytes: data1 and data2; 20: the whole item, ID ignored.
	for _, h := range []string{"02019682F401102794110000 78C80703", "02019682F401102794110000 00010000 78C80703"} {
		it, err := ParseItem(h, nil)
		if err != nil || it.Data1[2] != 0x96 || it.Data2 != [4]byte{0x78, 0xC8, 7, 3} {
			t.Errorf("%s: %+v %v", h, it, err)
		}
	}
	if _, err := ParseItem("02019682F401102794110000AABB", nil); err == nil {
		t.Error("14 bytes accepted")
	}
	lib, _ := OpenLibrary("")
	saved, err := lib.Put(CustomItem{Label: "Golden Varuna", Spec: gamedata.BuildSpec{Code: "0201",
		Mag: &gamedata.MagSpec{POW: 50, Synchro: 80, IQ: 30, PB: [3]int{2, -1, -1}, Color: 2}}})
	if err != nil {
		t.Fatal(err)
	}
	it, err := saved.item()
	if err != nil || it.Data1[0] != 2 || it.Data2 != [4]byte{80, 30, 1, 2} {
		t.Errorf("library mag: %+v %v", it, err)
	}
}
