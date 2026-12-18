package gamedata

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// Item legality: can the game have made these 20 bytes?
//
// In PSO Ver.2 the leader's client rolls every drop and the server only
// forwards it, so a cheater's client can announce any item it likes (the
// PSO history tab tells that story). Build checks a spec before an item is
// made; Check is the other direction: it looks at bytes the server saw and
// says what no unmodified game could have produced. It uses the same
// limits as Build, plus the item table from the disc when it was
// extracted (a weapon's maximum grind, an armor's bonus ranges, which
// item codes exist).
//
// Two levels:
//
//	illegal     the game can't make this (grind past the maximum, an
//	            attribute over 100%, a code that isn't on the disc)
//	suspicious  possible, but not from an ordinary drop (an attribute that
//	            isn't a multiple of 5)

// Problem levels.
const (
	Illegal    = "illegal"
	Suspicious = "suspicious"
)

// Problem is one thing wrong with an item.
type Problem struct {
	Level string `json:"level"` // Illegal or Suspicious
	Field string `json:"field"` // the field it is about, as named in Explain
	Text  string `json:"text"`
}

// Game-wide limits not covered by Build's.
const (
	maxMeseta = 999999
	attrStep  = 5 // drops roll attributes in steps of 5%
)

// Technique disks some techniques can't go past.
var techMaxLevel = map[string]int{"Reverser": 1, "Ryuker": 1, "Anti": 7}

// Check lists what is wrong with an item, worst first; nil when nothing is.
// A nil catalog checks only what the layouts alone allow.
func (c *Catalog) Check(b [ItemSize]byte) []Problem {
	var out []Problem
	add := func(level, field, format string, a ...any) {
		out = append(out, Problem{Level: level, Field: field, Text: fmt.Sprintf(format, a...)})
	}
	var st *ItemStats
	code := fmt.Sprintf("%02X%02X%02X", b[0], b[1], b[2])
	if c != nil && b[0] <= 0x03 && !(b[0] == 0x03 && b[1] == 0x02) && b[0] != 0x02 {
		it := c.item(code)
		if it == nil {
			add(Illegal, "index", "Item code %s isn't in this disc's item table: no Ver.2 game can make it.", code)
		} else {
			st = it.Stats
		}
	}

	switch b[0] {
	case 0x00: // weapon
		if st != nil && st.MaxGrind > 0 && int(b[3]) > st.MaxGrind {
			add(Illegal, "grind", "Ground to +%d, but this weapon stops at +%d.", b[3], st.MaxGrind)
		} else if st == nil && int(b[3]) > maxGrindAny {
			add(Illegal, "grind", "Ground to +%d: no weapon goes past +%d.", b[3], maxGrindAny)
		}
		nSpec := 41
		if c != nil && len(c.Specials) > 0 {
			nSpec = len(c.Specials)
		}
		if sp := int(b[4] & 0x3F); sp >= nSpec {
			add(Illegal, "special + flags", "Special %d doesn't exist (0-%d).", sp, nSpec-1)
		}
		seen := map[byte]bool{}
		for k := 0; k < 3; k++ {
			t, v := b[6+2*k], int(int8(b[7+2*k]))
			field := fmt.Sprintf("attribute %d type", k+1)
			if t == 0 {
				// Byte 11 with no third attribute is where a server bot
				// writes its tag; anywhere else an amount needs a type.
				if v != 0 && k < 2 {
					add(Suspicious, fmt.Sprintf("attribute %d amount", k+1), "%d%% with no attribute type.", v)
				}
				continue
			}
			if t > 5 {
				add(Illegal, field, "Attribute type %d doesn't exist (1-5).", t)
				continue
			}
			name := attributeNames[t]
			if seen[t] {
				add(Illegal, field, "%s appears twice: the game never rolls the same attribute twice.", name)
			}
			seen[t] = true
			switch {
			case v > MaxAttrPercent:
				add(Illegal, fmt.Sprintf("attribute %d amount", k+1), "%s %d%%: attributes stop at %d%%.", name, v, MaxAttrPercent)
			case v <= 0:
				add(Illegal, fmt.Sprintf("attribute %d amount", k+1), "%s %d%%: drops only roll positive attributes.", name, v)
			case v%attrStep != 0:
				add(Suspicious, fmt.Sprintf("attribute %d amount", k+1), "%s %d%% isn't a multiple of %d%%, which every drop rolls.", name, v, attrStep)
			}
		}
	case 0x01:
		switch b[1] {
		case 0x01, 0x02:
			slots := int(b[5])
			if b[1] == 0x02 && slots != 0 {
				add(Illegal, "unused", "A shield with %d unit slots: shields have none.", slots)
			} else if slots > 4 {
				add(Illegal, "slots", "%d unit slots: armor has at most 4.", slots)
			}
			for _, x := range []struct {
				name  string
				v     int
				limit int
			}{{"DEF bonus", int(binary.LittleEndian.Uint16(b[6:])), rangeOf(st, true)}, {"EVP bonus", int(binary.LittleEndian.Uint16(b[8:])), rangeOf(st, false)}} {
				if x.limit >= 0 && x.v > x.limit {
					add(Illegal, x.name, "%s +%d: this item rolls 0-%d, and nothing raises it later.", x.name, x.v, x.limit)
				} else if x.v > maxBonusAny {
					add(Illegal, x.name, "%s +%d is impossible.", x.name, x.v)
				}
			}
		case 0x03:
			if m := int(int16(binary.LittleEndian.Uint16(b[6:]))); m < -maxUnitMod || m > maxUnitMod {
				add(Illegal, "modifier", "Unit modifier %+d: units go from -%d to +%d.", m, maxUnitMod, maxUnitMod)
			}
		default:
			add(Illegal, "slot", "01 %02X: the second byte must be 01 armor, 02 shield or 03 unit.", b[1])
		}
	case 0x02: // mag
		sum := 0
		for k, name := range []string{"DEF", "POW", "DEX", "MIND"} {
			v := int(binary.LittleEndian.Uint16(b[4+2*k:]))
			sum += v / 100
			if v/100 > maxMagLevel {
				add(Illegal, name, "%s level %d: a mag stops at %d in total.", name, v/100, maxMagLevel)
			}
		}
		if int(b[2]) > maxMagLevel {
			add(Illegal, "level", "Mag level %d: mags stop at %d.", b[2], maxMagLevel)
		}
		if sum != int(b[2]) {
			add(Illegal, "level", "Level %d, but its stats add up to %d: the game always keeps them equal.", b[2], sum)
		}
		if b[16] > maxMagSynchro {
			add(Illegal, "synchro", "Synchro %d%%: it stops at %d%%.", b[16], maxMagSynchro)
		}
		if b[17] > maxMagIQ {
			add(Illegal, "IQ", "IQ %d: it stops at %d.", b[17], maxMagIQ)
		}
		if _, ok := MagPBs(b[3], b[18]); !ok {
			add(Illegal, "photon blasts", "Photon blasts %02X with flags %02X name a blast that doesn't exist, or one blast twice.", b[3], b[18])
		}
		if b[18]&^7 != 0 {
			add(Suspicious, "flags", "Flags %02X: only the three slot bits (1, 2, 4) are known.", b[18])
		}
		if int(b[19]) >= len(MagColors) {
			add(Suspicious, "colour", "Colour %d: the game has %d (0-%d).", b[19], len(MagColors), len(MagColors)-1)
		}
	case 0x03:
		if b[1] == 0x02 { // technique disk
			lv := int(b[2]) + 1
			nTech := 19
			if c != nil && len(c.Techniques) > 0 {
				nTech = len(c.Techniques)
			}
			switch {
			case int(b[4]) >= nTech:
				add(Illegal, "technique", "Technique %d doesn't exist (0-%d).", b[4], nTech-1)
			case lv > MaxDiskLevel:
				add(Illegal, "level", "Disk level %d: disks stop at %d.", lv, MaxDiskLevel)
			case c != nil && int(b[4]) < len(c.Techniques):
				if m, ok := techMaxLevel[c.Techniques[b[4]]]; ok && lv > m {
					add(Illegal, "level", "%s Lv.%d: %s only goes to Lv.%d.", c.Techniques[b[4]], lv, c.Techniques[b[4]], m)
				}
			}
			break
		}
		if n := int(b[5]); n > MaxToolStack {
			add(Illegal, "stack", "A stack of %d: tools stack to %d.", n, MaxToolStack)
		}
	case 0x04:
		if n := binary.LittleEndian.Uint32(b[16:]); n > maxMeseta {
			add(Illegal, "amount", "%d meseta in one pile: more than anyone can carry (%d).", n, maxMeseta)
		}
	default:
		add(Illegal, "type", "Item type %02X doesn't exist (00-04).", b[0])
	}
	// Illegal first, keeping each level's order.
	var sorted []Problem
	for _, lv := range []string{Illegal, Suspicious} {
		for _, p := range out {
			if p.Level == lv {
				sorted = append(sorted, p)
			}
		}
	}
	return sorted
}

// Verdict sums problems up in a few words: "", "suspicious" or "illegal".
func Verdict(ps []Problem) string {
	v := ""
	for _, p := range ps {
		if p.Level == Illegal {
			return Illegal
		}
		v = Suspicious
	}
	return v
}

// ProblemText joins problems into one line, for logs.
func ProblemText(ps []Problem) string {
	var s []string
	for _, p := range ps {
		s = append(s, p.Text)
	}
	return strings.Join(s, " ")
}
