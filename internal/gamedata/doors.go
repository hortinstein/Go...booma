package gamedata

import (
	"encoding/binary"
	"math"
	"strings"
)

// Door is a door placed on a floor: where it stands (relative to its
// section, as for Spot) and the switch flag that opens it. PSO's field
// doors start locked; the game sets the flag when a console is used or a
// room's waves are cleared.
type Door struct {
	Section int        `json:"section"`
	Pos     [3]float32 `json:"pos"`
	Flag    int        `json:"flag"`
	Console bool       `json:"console,omitempty"` // the console that sets Flag, not a door
	// A laser fence (TObjLaserFence 0x0082) rather than a door: a bar
	// across a way, opened by its switch flag like a door, which the
	// game's wave events set (Forest 1's fence flags have no console).
	// Rot is its turn about the vertical axis in radians; Size its
	// length parameter (0, 1, 2 or 4).
	Fence bool    `json:"fence,omitempty"`
	Rot   float64 `json:"rot,omitempty"`
	Size  float32 `json:"size,omitempty"`
}

// DoorTypes are the object types parsed as doors (false) and the consoles
// that open them (true). Only Forest's are checked, on Forest 1 with a real
// client: TObjDoor 0x0080 and its console 0x0081, both with the switch
// flag in parameter 4's low byte; pressing A at the console opened the
// door. Other areas' doors are other types and are not placed yet.
var DoorTypes = map[uint16]bool{0x0080: false, 0x0081: true, fenceType: false}

const fenceType = 0x0082

// objFile is the SET/ file holding an area layout's objects.
func objFile(enemyFile string) string { return strings.TrimSuffix(enemyFile, "E.DAT") + "O.DAT" }

// parseDoors reads the doors from an object set file: 0x44-byte entries,
// type at 0x00, section at 0x0C, position at 0x10, parameter 4 at 0x34.
func parseDoors(d []byte) []Door {
	var out []Door
	f := func(o int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(d[o:])) }
	for o := 0; o+0x44 <= len(d); o += 0x44 {
		t := binary.LittleEndian.Uint16(d[o:])
		console, ok := DoorTypes[t]
		if !ok {
			continue
		}
		dr := Door{Section: int(binary.LittleEndian.Uint16(d[o+0x0C:])),
			Pos:     [3]float32{f(o + 0x10), f(o + 0x14), f(o + 0x18)},
			Flag:    int(binary.LittleEndian.Uint32(d[o+0x34:]) & 0xFF),
			Console: console}
		if t == fenceType {
			// Rotation is a 16-bit angle (0x10000 a full turn) at 0x20;
			// the fence's length parameter is the float at 0x28.
			dr.Fence = true
			dr.Rot = float64(int32(binary.LittleEndian.Uint32(d[o+0x20:]))) / 0x10000 * 2 * math.Pi
			dr.Size = f(o + 0x28)
		}
		out = append(out, dr)
	}
	return out
}
