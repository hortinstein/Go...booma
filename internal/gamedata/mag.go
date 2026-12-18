package gamedata

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Mags: 02ZZLLWW HHHHIIII JJJJKKKK YYQQPPVV (see itembytes.go).
//
//	ZZ    which mag (the item table's mag list; it changes as the mag evolves)
//	LL    level: always the sum of the four stat levels
//	WW    photon blasts: bits 0-2 the centre one, bits 3-5 the right one,
//	      bits 6-7 the left one, counted among the blasts the other two
//	      slots don't use
//	HHHH… DEF, POW, DEX, MIND, each stored ×100 (level and percent to the next)
//	YY    synchro, QQ IQ
//	PP    flags: 1 centre slot used, 2 right, 4 left
//	VV    colour
//
// The photon-blast and flag layout follows newserv's ItemData.cc
// (mag_photon_blast_for_slot, add_mag_photon_blast); the colour names its
// ItemNameIndex.

// PhotonBlasts are the six photon blasts by number.
var PhotonBlasts = []string{"Farlla", "Estlla", "Golla", "Pilla", "Leilla", "Mylla & Youlla"}

// MagColors are the mag colours by number (data2[3]).
var MagColors = []string{"Red", "Blue", "Yellow", "Green", "Purple", "Black", "White", "Cyan",
	"Brown", "Orange", "Slate blue", "Olive", "Turquoise", "Fuchsia", "Grey", "Cream", "Pink", "Dark green"}

// MagSlots names the photon-blast slots in data1[3] order.
var MagSlots = []string{"centre", "right", "left"}

// Limits a mag can reach in an unmodified game.
const (
	maxMagLevel   = 200
	maxMagSynchro = 120
	maxMagIQ      = 200
)

// MagSpec is a mag's stats for Build. PB holds the photon blast in the
// centre, right and left slots, -1 for an empty slot.
type MagSpec struct {
	DEF     int    `json:"def"` // levels
	POW     int    `json:"pow"`
	DEX     int    `json:"dex"`
	MIND    int    `json:"mind"`
	Synchro int    `json:"synchro"`
	IQ      int    `json:"iq"`
	PB      [3]int `json:"pb"`
	Color   int    `json:"color"`
}

// MagPBs decodes the photon blasts in each slot from data1[3] and the flags
// in data2[2]: -1 for an empty slot. ok is false when the bytes name a blast
// that can't be (a number above 5, or two slots with the same blast).
func MagPBs(pbByte, flags byte) (pb [3]int, ok bool) {
	pb = [3]int{-1, -1, -1}
	ok = true
	if flags&1 != 0 {
		pb[0] = int(pbByte & 7)
	}
	if flags&2 != 0 {
		pb[1] = int(pbByte >> 3 & 7)
	}
	for _, p := range pb[:2] {
		if p > 5 {
			ok = false
		}
	}
	if pb[0] >= 0 && pb[0] == pb[1] {
		ok = false
	}
	if flags&4 != 0 {
		n := int(pbByte >> 6)
		for p := 0; p < len(PhotonBlasts); p++ {
			if p == pb[0] || p == pb[1] {
				continue
			}
			if n == 0 {
				pb[2] = p
				break
			}
			n--
		}
		if pb[2] < 0 {
			ok = false
		}
	}
	return pb, ok
}

// encodeMagPBs is MagPBs backwards.
func encodeMagPBs(pb [3]int) (pbByte, flags byte, err error) {
	seen := map[int]bool{}
	for k, p := range pb {
		if p < -1 || p >= len(PhotonBlasts) {
			return 0, 0, fmt.Errorf("photon blast %d in the %s slot is not 0-%d", p, MagSlots[k], len(PhotonBlasts)-1)
		}
		if p >= 0 {
			if seen[p] {
				return 0, 0, fmt.Errorf("%s is in two slots", PhotonBlasts[p])
			}
			seen[p] = true
		}
	}
	if pb[0] >= 0 {
		pbByte |= byte(pb[0])
		flags |= 1
	}
	if pb[1] >= 0 {
		pbByte |= byte(pb[1]) << 3
		flags |= 2
	}
	if pb[2] >= 0 {
		n := 0
		for p := 0; p < pb[2]; p++ {
			if p != pb[0] && p != pb[1] {
				n++
			}
		}
		if n > 3 {
			// Two bits count four choices: with the centre and right slots
			// empty, the left one can't hold the fifth or sixth blast.
			return 0, 0, fmt.Errorf("%s can't go in the left slot unless the centre or right slot holds a blast before it", PhotonBlasts[pb[2]])
		}
		pbByte |= byte(n) << 6
		flags |= 4
	}
	return pbByte, flags, nil
}

// buildMag makes a mag: data1 and data2.
func (c *Catalog) buildMag(code string, d [12]byte, m *MagSpec) (Built, error) {
	if m == nil {
		m = &MagSpec{PB: [3]int{-1, -1, -1}}
	}
	if c != nil && c.item(code) == nil {
		return Built{}, fmt.Errorf("no mag %s in the catalog", code)
	}
	var warn []string
	sum := 0
	for k, v := range []int{m.DEF, m.POW, m.DEX, m.MIND} {
		name := magStats[k]
		if v < 0 || v > maxMagLevel {
			return Built{}, fmt.Errorf("%s level %d: give 0-%d", name, v, maxMagLevel)
		}
		binary.LittleEndian.PutUint16(d[4+2*k:], uint16(v*100))
		sum += v
	}
	if sum > maxMagLevel {
		return Built{}, fmt.Errorf("the levels add up to %d: a mag stops at %d", sum, maxMagLevel)
	}
	d[2] = byte(sum)
	if m.Synchro < 0 || m.Synchro > maxMagSynchro {
		return Built{}, fmt.Errorf("synchro %d%%: give 0-%d", m.Synchro, maxMagSynchro)
	}
	if m.IQ < 0 || m.IQ > maxMagIQ {
		return Built{}, fmt.Errorf("IQ %d: give 0-%d", m.IQ, maxMagIQ)
	}
	if m.Color < 0 || m.Color >= len(MagColors) {
		return Built{}, fmt.Errorf("colour %d is not 0-%d", m.Color, len(MagColors)-1)
	}
	pbByte, flags, err := encodeMagPBs(m.PB)
	if err != nil {
		return Built{}, err
	}
	d[3] = pbByte
	d2 := [4]byte{byte(m.Synchro), byte(m.IQ), flags, byte(m.Color)}
	if (flags&2 != 0 && flags&1 == 0) || (flags&4 != 0 && flags&3 != 3) {
		warn = append(warn, "The game fills the centre slot first, then the right, then the left: a mag can't learn blasts in this order.")
	}
	if flags != 0 && sum < 50 {
		warn = append(warn, "A mag learns its first photon blast as it evolves, at level 50 at the earliest: this one has one early.")
	}
	warn = append(warn, "Synchro, IQ, photon-blast slots and colour live in data2. On a real Ver.2 console data2 came back as zeros after pickup, so expect those to reset.")
	out := Built{Data1: d, Hex: strings.ToUpper(hex.EncodeToString(d[:])), Data2: d2, Hex2: strings.ToUpper(hex.EncodeToString(d2[:])), Item: c.Describe(d), Warnings: warn}
	return out, nil
}

var magStats = []string{"DEF", "POW", "DEX", "MIND"}

// errNoMag is Build's answer to mag fields on another kind of item.
var errNoMag = errors.New("mag stats only apply to mags")

// ---------------------------------------------------------------------------
// Feeding. Each mag names one of eight feed tables in the item table
// (ITEMPMT); a table says, for each of the 11 items a mag eats, how its DEF,
// POW, DEX, MIND, IQ and synchro change. Layout from newserv's
// ItemParameterTable.cc (MagFeedResult, 8 bytes of signed changes). The
// Mags tab's feeding simulator applies them the way newserv's Items.cc
// (apply_mag_feed_result) does.

// MagFoods are the items a mag eats, in feed table order.
var MagFoods = []struct {
	Code, Name string
}{
	{"030000", "Monomate"}, {"030001", "Dimate"}, {"030002", "Trimate"},
	{"030100", "Monofluid"}, {"030101", "Difluid"}, {"030102", "Trifluid"},
	{"030600", "Antidote"}, {"030601", "Antiparalysis"},
	{"030300", "Sol Atomizer"}, {"030400", "Moon Atomizer"}, {"030500", "Star Atomizer"},
}

// MagFeed is the change one item makes. Stats move in hundredths of a level:
// +50 DEF is half a level of DEF.
type MagFeed struct {
	DEF     int `json:"def"`
	POW     int `json:"pow"`
	DEX     int `json:"dex"`
	MIND    int `json:"mind"`
	IQ      int `json:"iq"`
	Synchro int `json:"synchro"`
}

const magFeedTables = 8

func parseMagFeed(pmt []byte, at int) [][]MagFeed {
	if at <= 0 || at+4*magFeedTables > len(pmt) {
		return nil
	}
	out := make([][]MagFeed, 0, magFeedTables)
	for t := 0; t < magFeedTables; t++ {
		o := int(binary.LittleEndian.Uint32(pmt[at+4*t:]))
		if o <= 0 || o+8*len(MagFoods) > len(pmt) {
			return nil
		}
		row := make([]MagFeed, len(MagFoods))
		for i := range row {
			b := pmt[o+8*i:]
			row[i] = MagFeed{DEF: int(int8(b[0])), POW: int(int8(b[1])), DEX: int(int8(b[2])), MIND: int(int8(b[3])),
				IQ: int(int8(b[4])), Synchro: int(int8(b[5]))}
		}
		out = append(out, row)
	}
	return out
}
