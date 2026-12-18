package gamedata

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Making items: the reverse of Explain. A BuildSpec names a catalog item
// and the rolls to give it (grind, special, attributes, slots, bonuses,
// stack size…); Build checks them against what the game allows and writes
// the 12 data1 bytes (see the layouts at the top of itembytes.go).

// Attr is one weapon attribute: Type 1 Native, 2 A.Beast, 3 Machine,
// 4 Dark, 5 Hit; Amount in percent.
type Attr struct {
	Type   int `json:"type"`
	Amount int `json:"amount"`
}

// BuildSpec describes an item to make. Only the fields for the item's kind
// count; the rest must be zero.
type BuildSpec struct {
	Code string `json:"code"` // catalog code: 000100 Saber, 010100 Frame, 030000 Monomate; "0302" for technique disks

	// Weapons
	Grind        int     `json:"grind,omitempty"`
	Special      int     `json:"special,omitempty"` // index into Catalog.Specials
	Attrs        [3]Attr `json:"attrs,omitzero"`
	Unidentified bool    `json:"unidentified,omitempty"` // the Tekker has to reveal it

	// Armor (slots) and armor/shields (bonuses)
	Slots int `json:"slots,omitempty"`
	DEF   int `json:"def,omitempty"`
	EVP   int `json:"evp,omitempty"`

	// Units
	Modifier int `json:"modifier,omitempty"` // the +/- in a unit's name

	// Tools
	Count int `json:"count,omitempty"` // stack size, 1-10

	// Technique disks
	Tech  int `json:"tech,omitempty"`  // index into Catalog.Techniques
	Level int `json:"level,omitempty"` // 1-30, as shown

	Wrapped bool `json:"wrapped,omitempty"` // a present: unwrapped by using it

	// Mags: stats, photon blasts and colour
	Mag *MagSpec `json:"mag,omitempty"`
}

// Built is a made item.
type Built struct {
	Data1    [12]byte  `json:"-"`
	Hex      string    `json:"hex"` // data1, upper-case hex
	Data2    [4]byte   `json:"-"`
	Hex2     string    `json:"hex2,omitempty"` // data2 (mags only)
	Item     Described `json:"item"`
	Warnings []string  `json:"warnings,omitempty"` // allowed, but worth knowing
}

// Limits the builder enforces when the item table doesn't say better.
const (
	MaxAttrPercent = 100
	MaxToolStack   = 10
	MaxDiskLevel   = 30
	maxGrindAny    = 100
	maxBonusAny    = 255
	maxUnitMod     = 2
)

// Build makes the item s describes. A nil catalog only knows the layouts,
// so names and limits from the item table are skipped.
func (c *Catalog) Build(s BuildSpec) (Built, error) {
	var d [12]byte
	var warn []string
	code := strings.ToUpper(strings.TrimSpace(s.Code))
	raw, err := hex.DecodeString(code)
	if err != nil || len(raw) < 2 || len(raw) > 3 {
		return Built{}, fmt.Errorf("item code %q: want 4-6 hex digits", s.Code)
	}
	copy(d[:], raw)
	switch d[0] {
	case 0x02:
		if s.Grind != 0 || s.Special != 0 || s.Attrs != [3]Attr{} || s.Unidentified || s.Slots != 0 || s.DEF != 0 || s.EVP != 0 ||
			s.Modifier != 0 || s.Count != 0 || s.Tech != 0 || s.Level != 0 || s.Wrapped {
			return Built{}, errors.New("a mag takes only its stats, photon blasts and colour")
		}
		return c.buildMag(code[:4], d, s.Mag)
	case 0x04:
		return Built{}, errors.New("meseta isn't built: bots drop it as \"500 meseta\"")
	}
	if s.Mag != nil {
		return Built{}, errNoMag
	}
	var it *Item
	if c != nil {
		it = c.item(padTo6(code))
		if it == nil && !(d[0] == 0x03 && d[1] == 0x02) {
			return Built{}, fmt.Errorf("no item %s in the catalog", code)
		}
	}
	var st *ItemStats
	if it != nil {
		st = it.Stats
	}
	zero := func(name string, v int) error {
		if v != 0 {
			return fmt.Errorf("%s doesn't apply to this kind of item", name)
		}
		return nil
	}
	notFor := func(names map[string]int) error {
		for n, v := range names {
			if err := zero(n, v); err != nil {
				return err
			}
		}
		return nil
	}
	if s.Unidentified && d[0] != 0x00 {
		return Built{}, errors.New("only weapons can be unidentified")
	}

	switch d[0] {
	case 0x00: // weapon
		if err := notFor(map[string]int{"slots": s.Slots, "DEF": s.DEF, "EVP": s.EVP, "modifier": s.Modifier, "count": s.Count, "technique": s.Tech, "level": s.Level}); err != nil {
			return Built{}, err
		}
		maxG := maxGrindAny
		if st != nil && st.MaxGrind > 0 {
			maxG = st.MaxGrind
		}
		if s.Grind < 0 || s.Grind > maxG {
			return Built{}, fmt.Errorf("grind +%d: this weapon goes up to +%d", s.Grind, maxG)
		}
		d[3] = byte(s.Grind)
		nSpec := 41
		if c != nil && len(c.Specials) > 0 {
			nSpec = len(c.Specials)
		}
		if s.Special < 0 || s.Special >= nSpec {
			return Built{}, fmt.Errorf("special %d is not 0-%d", s.Special, nSpec-1)
		}
		d[4] = byte(s.Special)
		if s.Unidentified {
			d[4] |= 0x80
		}
		if s.Wrapped {
			d[4] |= 0x40
		}
		seen := map[int]bool{}
		k := 0
		for _, a := range s.Attrs {
			if a.Type == 0 {
				if a.Amount != 0 {
					return Built{}, errors.New("an attribute amount needs a type")
				}
				continue
			}
			if a.Type < 1 || a.Type > 5 {
				return Built{}, fmt.Errorf("attribute type %d is not 1-5 (Native, A.Beast, Machine, Dark, Hit)", a.Type)
			}
			if seen[a.Type] {
				return Built{}, fmt.Errorf("%s is given twice", attributeNames[a.Type])
			}
			seen[a.Type] = true
			if a.Amount < -MaxAttrPercent || a.Amount > MaxAttrPercent || a.Amount == 0 {
				return Built{}, fmt.Errorf("%s %d%%: give -%d to %d, not 0", attributeNames[a.Type], a.Amount, MaxAttrPercent, MaxAttrPercent)
			}
			if a.Amount < 0 {
				warn = append(warn, fmt.Sprintf("%s %d%% is a penalty.", attributeNames[a.Type], a.Amount))
			}
			d[6+2*k], d[7+2*k] = byte(a.Type), byte(int8(a.Amount))
			k++
		}
		if k == 3 {
			warn = append(warn, "A third attribute takes bytes 10-11, where a bot writes its tag: this weapon won't be tagged.")
		}
		if s.Unidentified {
			warn = append(warn, "Unidentified: the player sees ???? until the Tekker reveals it.")
		}
	case 0x01: // armor, shield, unit
		if err := notFor(map[string]int{"grind": s.Grind, "special": s.Special, "count": s.Count, "technique": s.Tech, "level": s.Level}); err != nil {
			return Built{}, err
		}
		if s.Attrs != [3]Attr{} {
			return Built{}, errors.New("only weapons have attributes")
		}
		if s.Wrapped {
			d[4] |= 0x40
		}
		switch d[1] {
		case 0x03: // unit
			if err := notFor(map[string]int{"slots": s.Slots, "DEF": s.DEF, "EVP": s.EVP}); err != nil {
				return Built{}, err
			}
			if s.Modifier < -maxUnitMod || s.Modifier > maxUnitMod {
				return Built{}, fmt.Errorf("unit modifier %+d: give -%d to +%d (--, -, none, +, ++)", s.Modifier, maxUnitMod, maxUnitMod)
			}
			binary.LittleEndian.PutUint16(d[6:], uint16(int16(s.Modifier)))
		case 0x01, 0x02:
			if err := zero("modifier", s.Modifier); err != nil {
				return Built{}, err
			}
			if d[1] == 0x02 && s.Slots != 0 {
				return Built{}, errors.New("shields have no unit slots")
			}
			if s.Slots < 0 || s.Slots > 4 {
				return Built{}, fmt.Errorf("%d slots: armor has 0-4", s.Slots)
			}
			d[5] = byte(s.Slots)
			for _, b := range []struct {
				name     string
				v, limit int
				off      int
			}{{"DEF", s.DEF, rangeOf(st, true), 6}, {"EVP", s.EVP, rangeOf(st, false), 8}} {
				if b.v < 0 || b.v > maxBonusAny {
					return Built{}, fmt.Errorf("%s bonus %d: give 0-%d", b.name, b.v, maxBonusAny)
				}
				if b.limit >= 0 && b.v > b.limit {
					warn = append(warn, fmt.Sprintf("%s +%d is more than a drop can roll (0-%d).", b.name, b.v, b.limit))
				}
				binary.LittleEndian.PutUint16(d[b.off:], uint16(b.v))
			}
		default:
			return Built{}, fmt.Errorf("item code %s: 01 is followed by 01 armor, 02 shield or 03 unit", code)
		}
	case 0x03:
		if err := notFor(map[string]int{"grind": s.Grind, "special": s.Special, "slots": s.Slots, "DEF": s.DEF, "EVP": s.EVP, "modifier": s.Modifier}); err != nil {
			return Built{}, err
		}
		if s.Attrs != [3]Attr{} {
			return Built{}, errors.New("only weapons have attributes")
		}
		if d[1] == 0x02 { // technique disk
			if err := zero("count", s.Count); err != nil {
				return Built{}, err
			}
			nTech := 19
			if c != nil && len(c.Techniques) > 0 {
				nTech = len(c.Techniques)
			}
			if s.Tech < 0 || s.Tech >= nTech {
				return Built{}, fmt.Errorf("technique %d is not 0-%d", s.Tech, nTech-1)
			}
			if s.Level < 1 || s.Level > MaxDiskLevel {
				return Built{}, fmt.Errorf("disk level %d: give 1-%d", s.Level, MaxDiskLevel)
			}
			d[2], d[4] = byte(s.Level-1), byte(s.Tech)
			d[5] = 1
			if s.Wrapped {
				d[3] |= 0x40
			}
			break
		}
		if err := notFor(map[string]int{"technique": s.Tech, "level": s.Level}); err != nil {
			return Built{}, err
		}
		n := max(s.Count, 1)
		if n > MaxToolStack {
			return Built{}, fmt.Errorf("x%d: tools stack to %d", n, MaxToolStack)
		}
		if s.Wrapped && n > 1 {
			return Built{}, errors.New("a stack can't be wrapped: make it x1")
		}
		d[5] = byte(n)
		if s.Wrapped {
			d[3] |= 0x40
		}
	default:
		return Built{}, fmt.Errorf("item type %02X is not 00-04", d[0])
	}
	if s.Wrapped {
		warn = append(warn, "Wrapped as a present: the player unwraps it by using it.")
	}
	out := Built{Data1: d, Hex: strings.ToUpper(hex.EncodeToString(d[:])), Item: c.Describe(d)}
	out.Warnings = warn
	return out, nil
}

// rangeOf is how much DEF (or EVP) bonus a dropped armor can roll, -1 when
// the item table isn't known.
func rangeOf(st *ItemStats, def bool) int {
	if st == nil || (st.DFPRange == 0 && st.EVPRange == 0) {
		return -1
	}
	if def {
		return st.DFPRange
	}
	return st.EVPRange
}

func padTo6(c string) string {
	for len(c) < 6 {
		c += "00"
	}
	return c
}
