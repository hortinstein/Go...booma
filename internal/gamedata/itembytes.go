package gamedata

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Item bytes, explained.
//
// Every item in PSO is 20 bytes wherever it appears: on the floor (6x5F,
// 6x5D), in an inventory (61/98 character data, 6x70) or in a .qst reward.
//
//	data1[12]  what the item is and how it was rolled
//	item_id    u32, unique within the game
//	data2[4]   mags only (and meseta: the amount)
//
// The per-kind layouts follow newserv's "quick item format reference"
// (src/ItemData.hh):
//
//	            data1/0  data1/4  data1/8  data2
//	Weapon:     00ZZZZGG SSNNAABB AABBAABB 00000000
//	Armor:      0101ZZ00 FFTTDDDD EEEE0000 00000000
//	Shield:     0102ZZ00 FFTTDDDD EEEE0000 00000000
//	Unit:       0103ZZ00 FF00RRRR 00000000 00000000
//	Mag:        02ZZLLWW HHHHIIII JJJJKKKK YYQQPPVV
//	Tool:       03ZZZZUU 00CC0000 00000000 00000000
//	Tech disk:  0302&&UU %%CC0000 00000000 00000000
//	Meseta:     04000000 00000000 00000000 MMMMMMMM
//
// (Kill counters in the last bytes are a later-version feature and left out.)

// ItemSize is the size of an item: data1, item id, data2.
const ItemSize = 20

// ByteField is one field of an item's bytes.
type ByteField struct {
	Off   int    `json:"o"`           // byte offset in the 20 bytes
	Len   int    `json:"l"`           // length
	Name  string `json:"n"`           // field name
	Value string `json:"v"`           // decoded value
	Note  string `json:"d,omitempty"` // what it means
	Part  string `json:"p"`           // identity, roll, id, data2, unused
}

// Breakdown is an item's 20 bytes decoded field by field.
type Breakdown struct {
	Hex    string      `json:"hex"`
	Item   Described   `json:"item"`
	ID     uint32      `json:"id"`
	Stats  *ItemStats  `json:"stats,omitempty"`
	Fields []ByteField `json:"fields"`
	Notes  []string    `json:"notes,omitempty"` // things worth knowing about this item
	// Problems are what no unmodified game could produce (legality.go).
	Problems []Problem `json:"problems,omitempty"`
	Verdict  string    `json:"verdict,omitempty"` // "", "suspicious" or "illegal"
	// Weapons: grind and its maximum (0 when the item table is unknown).
	Grind    int `json:"grind,omitempty"`
	MaxGrind int `json:"max_grind,omitempty"`
}

// Attribute names for weapon attribute pairs (data1[6..11]).
var attributeNames = []string{"", "Native", "A.Beast", "Machine", "Dark", "Hit"}

// ParseItemHex reads 20 item bytes written as hex (spaces allowed). 12 or 16
// bytes are accepted too, with the rest zero.
func ParseItemHex(s string) ([ItemSize]byte, error) {
	var out [ItemSize]byte
	s = strings.NewReplacer(" ", "", "\t", "", "\n", "", ":", "", "-", "").Replace(s)
	b, err := hex.DecodeString(s)
	if err != nil {
		return out, errors.New("not hex")
	}
	if len(b) != 12 && len(b) != 16 && len(b) != ItemSize {
		return out, fmt.Errorf("%d bytes: want 12, 16 or 20", len(b))
	}
	copy(out[:], b)
	return out, nil
}

// Explain decodes an item's 20 bytes. A nil catalog still decodes the
// layout, just without names and base stats.
func (c *Catalog) Explain(b [ItemSize]byte) Breakdown {
	var d1 [12]byte
	copy(d1[:], b[:12])
	out := Breakdown{Hex: strings.ToUpper(hex.EncodeToString(b[:])), Item: c.Describe(d1), ID: binary.LittleEndian.Uint32(b[12:16])}
	if c != nil {
		if it := c.item(out.Item.Code); it != nil {
			out.Stats = it.Stats
		}
	}
	f := func(off, n int, part, name, value, note string) {
		out.Fields = append(out.Fields, ByteField{Off: off, Len: n, Name: name, Value: value, Note: note, Part: part})
	}
	u16 := func(off int) int { return int(binary.LittleEndian.Uint16(b[off:])) }
	unused := func(off, n int) {
		zero := true
		for _, x := range b[off : off+n] {
			zero = zero && x == 0
		}
		v := "0"
		if !zero {
			v = strings.ToUpper(hex.EncodeToString(b[off : off+n]))
		}
		f(off, n, "unused", "unused", v, "")
	}
	name := out.Item.Name

	f(0, 1, "identity", "type", fmt.Sprintf("%02X %s", b[0], out.Item.Kind), "00 weapon, 01 armor/shield/unit, 02 mag, 03 tool, 04 meseta")
	switch b[0] {
	case 0x00: // weapon
		f(1, 1, "identity", "class", fmt.Sprintf("%02X", b[1]), "weapon class: saber, sword, dagger, …")
		f(2, 1, "identity", "index", fmt.Sprintf("%02X → %s", b[2], name), "which weapon of that class")
		out.Grind = int(b[3])
		grindNote := "how many times it has been ground. Grinders (tools 030A00/01/02) add +1/+2/+3"
		if out.Stats != nil && out.Stats.MaxGrind > 0 {
			out.MaxGrind = out.Stats.MaxGrind
			grindNote = fmt.Sprintf("%s, up to this weapon's maximum of +%d", grindNote, out.MaxGrind)
		}
		f(3, 1, "roll", "grind", fmt.Sprintf("+%d", b[3]), grindNote)
		sp := int(b[4] & 0x3F)
		spName := "none"
		if sp > 0 {
			spName = fmt.Sprintf("#%d", sp)
			if c != nil && sp < len(c.Specials) {
				spName = fmt.Sprintf("%d %s", sp, c.Specials[sp])
			}
		}
		var flags []string
		if b[4]&0x80 != 0 {
			flags = append(flags, "unidentified (take it to the Tekker)")
		}
		if b[4]&0x40 != 0 {
			flags = append(flags, "wrapped present")
		}
		v := "special " + spName
		if len(flags) > 0 {
			v += "; " + strings.Join(flags, ", ")
		}
		f(4, 1, "roll", "special + flags", v, "low 6 bits: special (Charge, Heat, …); 0x80 unidentified, 0x40 wrapped")
		f(5, 1, "roll", "present color", fmt.Sprintf("%d", b[5]), "colour of the wrapping, if wrapped")
		for k := 0; k < 3; k++ {
			a, val := b[6+2*k], int8(b[7+2*k])
			an := "none"
			if int(a) < len(attributeNames) && a > 0 {
				an = attributeNames[a]
			} else if a != 0 {
				an = fmt.Sprintf("type %d", a)
			}
			f(6+2*k, 1, "roll", fmt.Sprintf("attribute %d type", k+1), fmt.Sprintf("%d %s", a, an), "1 Native, 2 A.Beast, 3 Machine, 4 Dark, 5 Hit")
			f(7+2*k, 1, "roll", fmt.Sprintf("attribute %d amount", k+1), fmt.Sprintf("%d%%", val), "extra damage (or accuracy for Hit) against that kind of enemy")
		}
		if b[4]&0x80 != 0 {
			out.Notes = append(out.Notes, "This weapon is unidentified: the special and attributes are already in the bytes, the Tekker only reveals them (and may change them).")
		}
		if out.MaxGrind > 0 {
			if out.Grind >= out.MaxGrind {
				out.Notes = append(out.Notes, fmt.Sprintf("Fully ground (+%d): grinders do nothing more.", out.MaxGrind))
			} else {
				out.Notes = append(out.Notes, fmt.Sprintf("%d more grind%s possible (+%d of +%d).", out.MaxGrind-out.Grind, plural(out.MaxGrind-out.Grind), out.Grind, out.MaxGrind))
			}
		}
	case 0x01:
		sub := map[byte]string{1: "armor", 2: "shield", 3: "unit"}[b[1]]
		f(1, 1, "identity", "slot", fmt.Sprintf("%02X %s", b[1], sub), "01 armor, 02 shield, 03 unit")
		f(2, 1, "identity", "index", fmt.Sprintf("%02X → %s", b[2], name), "")
		unused(3, 1)
		var fl []string
		if b[4]&0x40 != 0 {
			fl = append(fl, "wrapped")
		}
		f(4, 1, "roll", "flags", cmpOr(strings.Join(fl, ", "), "none"), "0x40 wrapped; low 4 bits: present colour")
		if b[1] == 3 {
			unused(5, 1)
			mod := int16(binary.LittleEndian.Uint16(b[6:]))
			f(6, 2, "roll", "modifier", fmt.Sprintf("%+d", mod), "the +/- on a unit's name, little-endian signed")
			unused(8, 4)
			break
		}
		if b[1] == 1 {
			f(5, 1, "roll", "slots", fmt.Sprintf("%d", b[5]), "unit slots, 0-4")
		} else {
			unused(5, 1)
		}
		defNote, evpNote := "added to the base DFP", "added to the base EVP"
		if s := out.Stats; s != nil {
			defNote = fmt.Sprintf("added to base DFP %d (drops roll 0-%d)", s.DFP, s.DFPRange)
			evpNote = fmt.Sprintf("added to base EVP %d (drops roll 0-%d)", s.EVP, s.EVPRange)
		}
		f(6, 2, "roll", "DEF bonus", fmt.Sprintf("+%d", u16(6)), defNote)
		f(8, 2, "roll", "EVP bonus", fmt.Sprintf("+%d", u16(8)), evpNote)
		unused(10, 2)
	case 0x02: // mag
		f(1, 1, "identity", "kind", fmt.Sprintf("%02X → %s", b[1], name), "which mag (evolves with level)")
		f(2, 1, "roll", "level", fmt.Sprintf("%d", b[2]), "sum of the four stat levels")
		pb, _ := MagPBs(b[3], b[18])
		pbName := func(k int) string {
			if pb[k] < 0 {
				return "empty"
			}
			if pb[k] >= len(PhotonBlasts) {
				return fmt.Sprintf("#%d (no such blast)", pb[k])
			}
			return PhotonBlasts[pb[k]]
		}
		f(3, 1, "roll", "photon blasts", fmt.Sprintf("%02X: centre %s, right %s, left %s", b[3], pbName(0), pbName(1), pbName(2)),
			"bits 0-2 centre, 3-5 right, 6-7 left (counted among the blasts not in the other slots); the flags byte says which slots are used")
		for k, st := range []string{"DEF", "POW", "DEX", "MIND"} {
			v := u16(4 + 2*k)
			f(4+2*k, 2, "roll", st, fmt.Sprintf("%d (level %d, %d%%)", v, v/100, v%100), "stored ×100: level and progress to the next")
		}
		f(16, 1, "data2", "synchro", fmt.Sprintf("%d%%", b[16]), "how well it follows you")
		f(17, 1, "data2", "IQ", fmt.Sprintf("%d", b[17]), "")
		f(18, 1, "data2", "flags", fmt.Sprintf("%02X", b[18]), "photon blast slots used: 1 centre, 2 right, 4 left")
		color := fmt.Sprintf("%d", b[19])
		if int(b[19]) < len(MagColors) {
			color += " " + MagColors[b[19]]
		}
		f(19, 1, "data2", "colour", color, "")
		out.Notes = append(out.Notes, "Mags are the only items that use data2: feeding one changes these bytes, not the item's identity.")
	case 0x03: // tool
		if b[1] == 0x02 {
			f(1, 1, "identity", "group", "02 technique disk", "")
			f(2, 1, "roll", "level", fmt.Sprintf("%d (Lv.%d)", b[2], int(b[2])+1), "stored one lower than shown")
			f(3, 1, "roll", "flags", fmt.Sprintf("%02X", b[3]), "0x40 wrapped")
			f(4, 1, "identity", "technique", fmt.Sprintf("%d → %s", b[4], name), "which technique the disk teaches")
		} else {
			f(1, 1, "identity", "group", fmt.Sprintf("%02X", b[1]), "00 mates, 01 fluids, 03 sol/moon/star atomizers, 0A grinders, 0B materials, …")
			f(2, 1, "identity", "index", fmt.Sprintf("%02X → %s", b[2], name), "")
			f(3, 1, "roll", "flags", fmt.Sprintf("%02X", b[3]), "0x40 wrapped (only for tools that don't stack)")
			unused(4, 1)
			if b[1] == 0x0A {
				out.Notes = append(out.Notes, fmt.Sprintf("A grinder: using it adds +%d to the grind (byte 3) of your equipped weapon, up to that weapon's maximum.", int(b[2])+1))
			}
		}
		f(5, 1, "roll", "stack", fmt.Sprintf("×%d", max(1, int(b[5]))), "how many are in the stack (0 or 1 for single items)")
		unused(6, 6)
	case 0x04:
		unused(1, 11)
		f(16, 4, "data2", "amount", fmt.Sprintf("%d meseta", binary.LittleEndian.Uint32(b[16:])), "the only item whose value lives in data2")
	default:
		f(1, 11, "unused", "data", strings.ToUpper(hex.EncodeToString(b[1:12])), "unknown item type")
	}

	client := (out.ID >> 21) & 0x7FF
	idNote := "unique within the game; the client that created the item numbers it"
	if n := out.ID & 0x1FFFFF; out.ID >= 0x00010000 && out.ID < 0x00810000 && n >= 0x10000 {
		idNote = fmt.Sprintf("0x00010000 + client %d × 0x200000 + %d: made by client %d (drops are numbered by the leader)", client, n-0x10000, client)
	}
	f(12, 4, "id", "item id", fmt.Sprintf("0x%08X", out.ID), idNote)
	if b[0] != 0x02 && b[0] != 0x04 {
		unused(16, 4)
	}
	out.Problems = c.Check(b)
	out.Verdict = Verdict(out.Problems)
	return out
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
