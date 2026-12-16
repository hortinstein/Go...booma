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
}

// DoorTypes are the object types parsed as doors (false) and the consoles
// that open them (true). Only Forest's are checked, on Forest 1 with a real
// client: TObjDoor 0x0080 and its console 0x0081, both with the switch
// flag in parameter 4's low byte; pressing A at the console opened the
// door. Other areas' doors are other types and are not placed yet.
var DoorTypes = map[uint16]bool{0x0080: false, 0x0081: true}

// objFile is the SET/ file holding an area layout's objects.
func objFile(enemyFile string) string { return strings.TrimSuffix(enemyFile, "E.DAT") + "O.DAT" }

// parseDoors reads the doors from an object set file: 0x44-byte entries,
// type at 0x00, section at 0x0C, position at 0x10, parameter 4 at 0x34.
func parseDoors(d []byte) []Door {
	var out []Door
	f := func(o int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(d[o:])) }
	for o := 0; o+0x44 <= len(d); o += 0x44 {
		console, ok := DoorTypes[binary.LittleEndian.Uint16(d[o:])]
		if !ok {
			continue
		}
		out = append(out, Door{Section: int(binary.LittleEndian.Uint16(d[o+0x0C:])),
			Pos:     [3]float32{f(o + 0x10), f(o + 0x14), f(o + 0x18)},
			Flag:    int(binary.LittleEndian.Uint32(d[o+0x34:]) & 0xFF),
			Console: console})
	}
	return out
}
