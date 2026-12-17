package protocol

import (
	"encoding/binary"
	"math"
)

// LookLimits is how many of each appearance part a class has on PSO Ver.1
// and Ver.2 (newserv's v1_v2_class_maxes). A count of 0 means the class has
// no such part and the value must be 0.
type LookLimits struct {
	Costumes int `json:"costumes"`
	Skins    int `json:"skins"`
	Faces    int `json:"faces"`
	Heads    int `json:"heads"` // androids only
	Hairs    int `json:"hairs"` // not androids
}

// ClassLookLimits is indexed by class (ClassNames order).
var ClassLookLimits = []LookLimits{
	{9, 4, 5, 0, 7},  // HUmar
	{9, 4, 5, 0, 10}, // HUnewearl
	{0, 9, 0, 5, 0},  // HUcast
	{9, 4, 5, 0, 7},  // RAmar
	{0, 9, 0, 5, 0},  // RAcast
	{0, 9, 0, 5, 0},  // RAcaseal
	{9, 4, 5, 0, 10}, // FOmarl
	{9, 4, 5, 0, 7},  // FOnewm
	{9, 4, 5, 0, 10}, // FOnewearl
}

// classFlags is the visual config's class_flags word for each class
// (newserv class_flags_for_class); a wrong value sets a validation flag.
var classFlags = []uint32{0x25, 0x2A, 0x31, 0x45, 0x51, 0x52, 0x86, 0x89, 0x8A}

// Clamp fits a look to what class can wear, the way newserv does before a
// v1/v2 client sees it: each part wraps around its count, missing parts are
// 0, colours are 0-255, proportions 0-1 and a zero name colour is white.
func (a Appearance) Clamp(class int) Appearance {
	if class < 0 || class >= len(ClassLookLimits) {
		class = 0
	}
	m := ClassLookLimits[class]
	wrap := func(v uint16, n int) uint16 {
		if n == 0 {
			return 0
		}
		return uint16(int(v) % n)
	}
	a.Costume, a.Skin, a.Face = wrap(a.Costume, m.Costumes), wrap(a.Skin, m.Skins), wrap(a.Face, m.Faces)
	a.Head, a.Hair = wrap(a.Head, m.Heads), wrap(a.Hair, m.Hairs)
	for i := range a.HairRGB {
		a.HairRGB[i] = min(a.HairRGB[i], 255)
	}
	a.ProportionX, a.ProportionY = clamp01(a.ProportionX), clamp01(a.ProportionY)
	if a.NameColor == 0 {
		a.NameColor = 0xFFFFFFFF
	}
	a.ClassFlags = classFlags[class]
	return a
}

// SetLook writes a look into a 0x41C character block (see NewCharacterRaw)
// for the class already in it: clamped, with the right class flags and a
// name colour checksum a v1/v2 client accepts.
func SetLook(raw []byte, look Appearance) {
	if len(raw) < CharacterRawSize {
		return
	}
	look = look.Clamp(int(raw[offClass]))
	sh := offVisual + 0x10
	le := binary.LittleEndian
	le.PutUint32(raw[sh+0x08:], look.NameColor)
	le.PutUint32(raw[sh+0x1C:], NameColorChecksum(look.NameColor, 0x5A, 0xA5))
	le.PutUint32(raw[sh+0x24:], look.ClassFlags)
	le.PutUint16(raw[sh+0x28:], look.Costume)
	le.PutUint16(raw[sh+0x2A:], look.Skin)
	le.PutUint16(raw[sh+0x2C:], look.Face)
	le.PutUint16(raw[sh+0x2E:], look.Head)
	le.PutUint16(raw[sh+0x30:], look.Hair)
	le.PutUint16(raw[sh+0x32:], look.HairRGB[0])
	le.PutUint16(raw[sh+0x34:], look.HairRGB[1])
	le.PutUint16(raw[sh+0x36:], look.HairRGB[2])
	le.PutUint32(raw[offProportionX:], math.Float32bits(look.ProportionX))
	le.PutUint32(raw[offProportionY:], math.Float32bits(look.ProportionY))
}

// NameColorChecksum is the value v1/v2 check before using a custom name
// colour (newserv compute_name_color_checksum). x and y are any nonzero
// bytes; the client only checks the colour bits.
func NameColorChecksum(argb uint32, x, y byte) uint32 {
	v := ((argb << 15) & 0x007C0000) | ((argb >> 6) & 0x0003E000) | ((argb >> 3) & 0x00001F00)
	mask := uint32(x)<<24 | uint32(y)<<16 | uint32(x)<<8 | uint32(y)
	return v ^ mask
}
