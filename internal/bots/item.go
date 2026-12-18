package bots

import (
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"bogoma/internal/gamedata"
)

// Item is an item a bot can drop: the 12 data1 bytes that identify it,
// data2 for mags, and the amount for meseta.
type Item struct {
	Data1  [12]byte
	Data2  [4]byte // mags: synchro, IQ, photon-blast slots, colour
	Meseta int
	Name   string // as the bot says it ("Saber +3", "500 Meseta")
}

// ParseItem reads an item description:
//
//	Saber            an item by name (the disc's names when the disc was
//	Saber +5         extracted, else a short built-in list); +N grinds a
//	Monomate x5      weapon, xN stacks a tool (1-10)
//	500 meseta       a pile of meseta
//	000105           raw data1 bytes in hex (up to 12 bytes, zero padded);
//	                 16 bytes are data1 and data2, 20 the whole item (the
//	                 item ID in bytes 12-15 is ignored: the server numbers it)
//	#000100 +5       a catalog item by code (names repeat; the dashboard's
//	                 item picker writes these)
//
// Mags by name are refused: their bytes encode stats that are easy to get
// wrong (make one in the dashboard's Mags tab, or give the raw hex).
func ParseItem(spec string, cat *gamedata.Catalog) (Item, error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return Item{}, fmt.Errorf("no item given")
	}
	low := strings.ToLower(s)
	if m := mesetaRe.FindStringSubmatch(low); m != nil {
		n, _ := strconv.Atoi(m[1] + m[2])
		if n < 1 || n > 999999 {
			return Item{}, fmt.Errorf("meseta must be 1-999999")
		}
		it := Item{Meseta: n, Name: fmt.Sprintf("%d Meseta", n)}
		it.Data1[0] = 0x04
		return it, nil
	}
	if h := strings.ReplaceAll(s, " ", ""); hexRe.MatchString(h) && len(h)%2 == 0 {
		b, _ := hex.DecodeString(h)
		var it Item
		switch len(b) {
		case 16:
			copy(it.Data2[:], b[12:])
		case 20:
			copy(it.Data2[:], b[16:])
		default:
			if len(b) > 12 {
				return Item{}, fmt.Errorf("%s: give up to 12 bytes (data1), 16 (data1 and data2) or 20 (the whole item)", s)
			}
		}
		copy(it.Data1[:], b)
		if it.Data1[0] > 0x04 {
			return Item{}, fmt.Errorf("%s: the first byte must be 00-04 (weapon, armor, mag, tool, meseta)", s)
		}
		it.Name = cat.Describe(it.Data1).Name
		if it.Data1[0] == 0x04 {
			return Item{}, fmt.Errorf("write meseta as \"500 meseta\"")
		}
		return it, nil
	}

	// name [+grind] [xcount]
	grind, count := 0, 0
	if m := countRe.FindStringSubmatch(s); m != nil {
		count, _ = strconv.Atoi(m[1])
		s = strings.TrimSpace(s[:len(s)-len(m[0])])
	}
	if m := grindRe.FindStringSubmatch(s); m != nil {
		grind, _ = strconv.Atoi(m[1])
		s = strings.TrimSpace(s[:len(s)-len(m[0])])
	}
	var code, name string
	var err error
	if c, ok := strings.CutPrefix(s, "#"); ok {
		code, name, err = byCode(c, cat)
	} else {
		code, name, err = lookup(s, cat)
	}
	if err != nil {
		return Item{}, err
	}
	b, _ := hex.DecodeString(code)
	var it Item
	copy(it.Data1[:], b)
	switch it.Data1[0] {
	case 0x00:
		if count > 0 {
			return Item{}, fmt.Errorf("%s is a weapon: it doesn't stack", name)
		}
		if grind > 100 {
			return Item{}, fmt.Errorf("grind +%d is too high", grind)
		}
		it.Data1[3] = byte(grind)
	case 0x02:
		return Item{}, fmt.Errorf("%s is a mag: make it in the Mags tab or give its raw bytes in hex", name)
	case 0x03:
		if grind > 0 {
			return Item{}, fmt.Errorf("%s is a tool: it can't be ground", name)
		}
		if count > 10 {
			return Item{}, fmt.Errorf("tools stack to 10")
		}
		if count < 1 {
			count = 1
		}
		it.Data1[5] = byte(count)
	default:
		if grind > 0 || count > 0 {
			return Item{}, fmt.Errorf("%s takes no +grind or xcount", name)
		}
	}
	it.Name = name
	if grind > 0 {
		it.Name += fmt.Sprintf(" +%d", grind)
	}
	if count > 1 {
		it.Name += fmt.Sprintf(" x%d", count)
	}
	return it, nil
}

var (
	mesetaRe = regexp.MustCompile(`^(?:(\d+)\s*meseta|meseta\s*(\d+))$`)
	hexRe    = regexp.MustCompile(`^[0-9a-fA-F]{6,40}$`)
	grindRe  = regexp.MustCompile(`\s*\+(\d+)$`)
	countRe  = regexp.MustCompile(`(?i)\s*x(\d+)$`)
)

// builtinItems names common items when no disc data is loaded. The codes
// are the first three bytes of the item data (see gamedata.Item.Code).
var builtinItems = [][2]string{
	{"000100", "Saber"}, {"000200", "Sword"}, {"000300", "Dagger"}, {"000400", "Partisan"},
	{"000500", "Slicer"}, {"000600", "Handgun"}, {"000700", "Rifle"}, {"000800", "Mechgun"},
	{"000900", "Shot"}, {"000A00", "Cane"}, {"000B00", "Rod"}, {"000C00", "Wand"},
	{"010100", "Frame"}, {"010200", "Barrier"},
	{"030000", "Monomate"}, {"030001", "Dimate"}, {"030002", "Trimate"},
	{"030100", "Monofluid"}, {"030101", "Difluid"}, {"030102", "Trifluid"},
	{"030300", "Sol Atomizer"}, {"030400", "Moon Atomizer"}, {"030500", "Star Atomizer"},
	{"030600", "Antidote"}, {"030601", "Antiparalysis"}, {"030700", "Telepipe"},
	{"030800", "Trap Vision"}, {"030900", "Scape Doll"},
}

// lookup finds an item by name: an exact match, else the only item whose
// name starts with s.
func lookup(s string, cat *gamedata.Catalog) (code, name string, err error) {
	type entry struct{ code, name string }
	var all []entry
	if cat != nil {
		for _, it := range cat.Items {
			if it.Name != "" && !strings.HasPrefix(it.Code, "0302") {
				all = append(all, entry{it.Code, it.Name})
			}
		}
	}
	if len(all) == 0 {
		for _, b := range builtinItems {
			all = append(all, entry{b[0], b[1]})
		}
	}
	want := strings.ToLower(s)
	var prefix []entry
	for _, e := range all {
		n := strings.ToLower(e.name)
		if n == want {
			return padCode(e.code), e.name, nil
		}
		if strings.HasPrefix(n, want) {
			prefix = append(prefix, e)
		}
	}
	switch len(prefix) {
	case 1:
		return padCode(prefix[0].code), prefix[0].name, nil
	case 0:
		hint := ""
		if cat == nil {
			hint = " (without disc data only common items have names; give the hex code)"
		}
		return "", "", fmt.Errorf("no item called %q%s", s, hint)
	}
	var names []string
	for i, e := range prefix {
		if i == 5 {
			names = append(names, "…")
			break
		}
		names = append(names, e.name)
	}
	return "", "", fmt.Errorf("%q could be %s", s, strings.Join(names, ", "))
}

// byCode takes a catalog code ("#000100", how the dashboard's item picker
// names items, since several share a name) and finds its name.
func byCode(c string, cat *gamedata.Catalog) (code, name string, err error) {
	c = strings.ToUpper(strings.TrimSpace(c))
	if len(c) < 4 || len(c) > 6 || len(c)%2 != 0 || !hexRe.MatchString(padCode(c)) {
		return "", "", fmt.Errorf("#%s: an item code is 4-6 hex digits", c)
	}
	if strings.HasPrefix(c, "0302") {
		return "", "", fmt.Errorf("technique disks can't be dropped by code; give their hex bytes")
	}
	if cat != nil {
		for _, it := range cat.Items {
			if strings.EqualFold(it.Code, c) && it.Name != "" {
				return padCode(c), it.Name, nil
			}
		}
	}
	for _, b := range builtinItems {
		if b[0] == padCode(c) {
			return b[0], b[1], nil
		}
	}
	if cat == nil {
		return "", "", fmt.Errorf("no item #%s (without disc data only common items are known)", c)
	}
	return "", "", fmt.Errorf("no item #%s in the catalog", c)
}

// padCode turns a catalog code into data1 bytes: mags are "02ii", the rest
// three bytes.
func padCode(c string) string {
	for len(c) < 6 {
		c += "00"
	}
	return c
}

// ---------------------------------------------------------------------------
// Tags: marking the items a bot drops

// Every item is 20 bytes: data1 (12 bytes, what it is), an item ID and
// data2 (4 bytes). Checked on a real PSO Ver.2 client (2026-12), picking
// items up and saving them to the memory card:
//
//   - data2 is not kept at all: inventory and memory card hold zeros
//     there, even for mags. A mark in data2 vanishes on pickup.
//   - item IDs are renumbered when the holder next joins a game.
//   - weapon byte 5 (the present colour on later versions) and armor byte
//     3 are kept, but the game then shows the item as "????" and won't
//     equip it.
//   - armor bytes 10-11 (the kill counter on later versions) are cleared.
//   - weapon byte 11, the amount of the third attribute when its type
//     (byte 10) is 0, is kept through pickup and saving, and the weapon
//     still shows and equips normally.
//
// So a bot marks only weapons, in byte 11, which leaves room for the
// bot's tag and nothing else (no drop number). The weapon must not have a
// third attribute; bots' own drops never do.

// Taggable reports whether an item has room for a tag.
func Taggable(d1 [12]byte) bool { return d1[0] == 0x00 && d1[10] == 0 && d1[11] == 0 }

// SetTag marks a weapon with a bot's tag.
func SetTag(d1 *[12]byte, tag byte) bool {
	if tag == 0 || !Taggable(*d1) {
		return false
	}
	d1[11] = tag
	return true
}

// ReadTag returns the bot tag in a weapon's data1.
func ReadTag(d1 [12]byte) (tag byte, ok bool) {
	if d1[0] != 0x00 || d1[10] != 0 || d1[11] == 0 {
		return 0, false
	}
	return d1[11], true
}
