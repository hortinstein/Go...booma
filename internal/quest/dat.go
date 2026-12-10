package quest

import (
	"encoding/binary"
	"fmt"
	"math"
)

// The .dat file describes what exists on each floor of a quest: objects
// (warps, doors, player spawn points, trigger collisions...), enemies, and
// wave events. It is a list of sections, each with a 16-byte header:
//
//	u32 type          1 = objects, 2 = enemies, 3 = wave events, 0 = end marker
//	u32 section_size  including this header
//	u32 floor         0 = Pioneer 2, 1 = Forest 1, ...
//	u32 data_size     section_size - 16
//
// The file ends with an all-zero 16-byte section.

const (
	SectionEnd     = 0
	SectionObjects = 1
	SectionEnemies = 2
	SectionEvents  = 3
)

// Vec3 is a float position (relative to the entity's room).
type Vec3 struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
	Z float32 `json:"z"`
}

// Object is a 0x44-byte object set entry.
type Object struct {
	Type    uint16     `json:"type"`
	Group   uint16     `json:"group"`
	Room    uint16     `json:"room"`
	Pos     Vec3       `json:"pos"`
	Angle   [3]uint32  `json:"angle"`
	Params  [3]float32 `json:"fparams"`
	IParams [3]int32   `json:"iparams"`
	Floor   uint16     `json:"-"`
}

// Enemy is a 0x48-byte enemy set entry.
type Enemy struct {
	Type        uint16     `json:"type"`
	NumChildren uint16     `json:"num_children"`
	Room        uint16     `json:"room"`
	Wave        uint16     `json:"wave"`
	Wave2       uint16     `json:"wave2"`
	Pos         Vec3       `json:"pos"`
	Angle       [3]uint32  `json:"angle"`
	Params      [5]float32 `json:"fparams"`
	Param6      int16      `json:"param6"`
	Param7      int16      `json:"param7"`
	Floor       uint16     `json:"-"`
}

// Event is a wave event: when triggered, spawns all enemies of (Room, Wave);
// when they're all dead, runs the action stream at ActionOffset.
type Event struct {
	ID           uint32 `json:"id"`
	Room         uint16 `json:"room"`
	Wave         uint16 `json:"wave"`
	Delay        uint32 `json:"delay"`
	ActionOffset uint32 `json:"action_offset"`
}

// FloorData is everything the .dat says about one floor.
type FloorData struct {
	Floor   int      `json:"floor"`
	Objects []Object `json:"objects"`
	Enemies []Enemy  `json:"enemies"`
	Events  []Event  `json:"events"`
	// Actions is the raw post-wave action stream for this floor's events.
	Actions []byte `json:"actions"`
	// RawSections holds sections we don't model (kept verbatim on re-save).
	RawSections [][]byte `json:"-"`
}

// Post-wave action opcodes used by our generated events.
const (
	ActionStop         = 0x01
	ActionUnlockDoor   = 0x0A
	ActionTriggerEvent = 0x0C
)

func f32(b []byte, off int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b[off:])) }

// ParseDat decodes an uncompressed .dat file.
func ParseDat(data []byte) ([]FloorData, error) {
	floors := map[int]*FloorData{}
	var order []int
	get := func(f int) *FloorData {
		if fd, ok := floors[f]; ok {
			return fd
		}
		fd := &FloorData{Floor: f}
		floors[f] = fd
		order = append(order, f)
		return fd
	}
	le := binary.LittleEndian
	off := 0
	for off+16 <= len(data) {
		typ := le.Uint32(data[off:])
		size := int(le.Uint32(data[off+4:]))
		floor := int(le.Uint32(data[off+8:]))
		dsize := int(le.Uint32(data[off+12:]))
		if typ == SectionEnd && size == 0 {
			break
		}
		if size < 16 || off+size > len(data) || dsize > size-16 {
			return nil, fmt.Errorf("dat: bad section at %#x (type %d size %#x)", off, typ, size)
		}
		body := data[off+16 : off+16+dsize]
		fd := get(floor)
		switch typ {
		case SectionObjects:
			for i := 0; i+0x44 <= len(body); i += 0x44 {
				e := body[i:]
				o := Object{Type: le.Uint16(e), Floor: le.Uint16(e[6:]), Group: le.Uint16(e[0x0A:]), Room: le.Uint16(e[0x0C:]),
					Pos: Vec3{f32(e, 0x10), f32(e, 0x14), f32(e, 0x18)}}
				for k := 0; k < 3; k++ {
					o.Angle[k] = le.Uint32(e[0x1C+4*k:])
					o.Params[k] = f32(e, 0x28+4*k)
					o.IParams[k] = int32(le.Uint32(e[0x34+4*k:]))
				}
				fd.Objects = append(fd.Objects, o)
			}
		case SectionEnemies:
			for i := 0; i+0x48 <= len(body); i += 0x48 {
				e := body[i:]
				en := Enemy{Type: le.Uint16(e), NumChildren: le.Uint16(e[6:]), Floor: le.Uint16(e[8:]), Room: le.Uint16(e[0x0C:]),
					Wave: le.Uint16(e[0x0E:]), Wave2: le.Uint16(e[0x10:]),
					Pos:    Vec3{f32(e, 0x14), f32(e, 0x18), f32(e, 0x1C)},
					Param6: int16(le.Uint16(e[0x40:])), Param7: int16(le.Uint16(e[0x42:]))}
				for k := 0; k < 3; k++ {
					en.Angle[k] = le.Uint32(e[0x20+4*k:])
				}
				for k := 0; k < 5; k++ {
					en.Params[k] = f32(e, 0x2C+4*k)
				}
				fd.Enemies = append(fd.Enemies, en)
			}
		case SectionEvents:
			if len(body) < 16 {
				break
			}
			actOff := int(le.Uint32(body[0:]))
			entOff := int(le.Uint32(body[4:]))
			count := int(le.Uint32(body[8:]))
			if le.Uint32(body[12:]) != 0 { // 'evt2' format (v3+) — keep verbatim
				fd.RawSections = append(fd.RawSections, append([]byte(nil), data[off:off+size]...))
				break
			}
			for i := 0; i < count && entOff+i*0x14+0x14 <= len(body); i++ {
				e := body[entOff+i*0x14:]
				fd.Events = append(fd.Events, Event{ID: le.Uint32(e), Room: le.Uint16(e[8:]), Wave: le.Uint16(e[0x0A:]),
					Delay: le.Uint32(e[0x0C:]), ActionOffset: le.Uint32(e[0x10:])})
			}
			if actOff <= len(body) {
				fd.Actions = append([]byte(nil), body[actOff:]...)
			}
		default:
			fd.RawSections = append(fd.RawSections, append([]byte(nil), data[off:off+size]...))
		}
		off += size
	}
	out := make([]FloorData, 0, len(order))
	for _, f := range order {
		out = append(out, *floors[f])
	}
	return out, nil
}

func putF32(b []byte, v float32) { binary.LittleEndian.PutUint32(b, math.Float32bits(v)) }

func section(typ uint32, floor int, body []byte) []byte {
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	h := make([]byte, 16)
	binary.LittleEndian.PutUint32(h[0:], typ)
	binary.LittleEndian.PutUint32(h[4:], uint32(16+len(body)))
	binary.LittleEndian.PutUint32(h[8:], uint32(floor))
	binary.LittleEndian.PutUint32(h[12:], uint32(len(body)))
	return append(h, body...)
}

// SerializeDat encodes floors back into an uncompressed .dat file.
func SerializeDat(floors []FloorData) []byte {
	le := binary.LittleEndian
	var out []byte
	for _, fd := range floors {
		if len(fd.Objects) > 0 {
			body := make([]byte, 0x44*len(fd.Objects))
			for i, o := range fd.Objects {
				e := body[i*0x44:]
				le.PutUint16(e[0:], o.Type)
				le.PutUint16(e[4:], uint16(i))
				le.PutUint16(e[6:], uint16(fd.Floor))
				le.PutUint16(e[8:], uint16(0x4000+i))
				le.PutUint16(e[0x0A:], o.Group)
				le.PutUint16(e[0x0C:], o.Room)
				putF32(e[0x10:], o.Pos.X)
				putF32(e[0x14:], o.Pos.Y)
				putF32(e[0x18:], o.Pos.Z)
				for k := 0; k < 3; k++ {
					le.PutUint32(e[0x1C+4*k:], o.Angle[k])
					putF32(e[0x28+4*k:], o.Params[k])
					le.PutUint32(e[0x34+4*k:], uint32(o.IParams[k]))
				}
			}
			out = append(out, section(SectionObjects, fd.Floor, body)...)
		}
		if len(fd.Enemies) > 0 {
			body := make([]byte, 0x48*len(fd.Enemies))
			for i, en := range fd.Enemies {
				e := body[i*0x48:]
				le.PutUint16(e[0:], en.Type)
				le.PutUint16(e[6:], en.NumChildren)
				le.PutUint16(e[8:], uint16(fd.Floor))
				le.PutUint16(e[0x0C:], en.Room)
				le.PutUint16(e[0x0E:], en.Wave)
				le.PutUint16(e[0x10:], en.Wave2)
				putF32(e[0x14:], en.Pos.X)
				putF32(e[0x18:], en.Pos.Y)
				putF32(e[0x1C:], en.Pos.Z)
				for k := 0; k < 3; k++ {
					le.PutUint32(e[0x20+4*k:], en.Angle[k])
				}
				for k := 0; k < 5; k++ {
					putF32(e[0x2C+4*k:], en.Params[k])
				}
				le.PutUint16(e[0x40:], uint16(en.Param6))
				le.PutUint16(e[0x42:], uint16(en.Param7))
			}
			out = append(out, section(SectionEnemies, fd.Floor, body)...)
		}
		if len(fd.Events) > 0 {
			entOff := 16
			actOff := entOff + 0x14*len(fd.Events)
			body := make([]byte, actOff)
			le.PutUint32(body[0:], uint32(actOff))
			le.PutUint32(body[4:], uint32(entOff))
			le.PutUint32(body[8:], uint32(len(fd.Events)))
			for i, ev := range fd.Events {
				e := body[entOff+i*0x14:]
				le.PutUint32(e[0:], ev.ID)
				le.PutUint16(e[6:], 1) // event_type 1 = normal wave
				le.PutUint16(e[8:], ev.Room)
				le.PutUint16(e[0x0A:], ev.Wave)
				le.PutUint32(e[0x0C:], ev.Delay)
				le.PutUint32(e[0x10:], ev.ActionOffset)
			}
			actions := fd.Actions
			if len(actions) == 0 {
				actions = []byte{ActionStop}
			}
			body = append(body, actions...)
			out = append(out, section(SectionEvents, fd.Floor, body)...)
		}
		for _, raw := range fd.RawSections {
			out = append(out, raw...)
		}
	}
	return append(out, make([]byte, 16)...)
}

// EnemyNames maps Episode 1 Forest/Cave enemy base types to names. The full
// tables live in newserv's Map.cc; this covers what the editor offers.
var EnemyNames = map[uint16]string{
	0x0040: "Hildebear",
	0x0041: "Rag Rappy",
	0x0042: "Monest (Mothmant nest)",
	0x0043: "Savage Wolf",
	0x0044: "Booma",
	0x0060: "Grass Assassin",
	0x0061: "Poison Lily",
	0x0062: "Nano Dragon",
	0x0063: "Evil Shark",
	0x0064: "Pofuilly Slime",
	0x0065: "Pan Arms",
}

// EnemyName returns a display name; Booma-type enemies use param6 for the
// variant (0 Booma, 1 Gobooma, 2 Gigobooma) and wolves param2 (>=1 Barbarous).
func EnemyName(e Enemy) string {
	switch e.Type {
	case 0x0044:
		return [...]string{"Booma", "Gobooma", "Gigobooma"}[clamp(int(e.Param6), 0, 2)]
	case 0x0043:
		if e.Params[1] >= 1 {
			return "Barbarous Wolf"
		}
	}
	if n, ok := EnemyNames[e.Type]; ok {
		return n
	}
	return fmt.Sprintf("Enemy %04X", e.Type)
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ObjectNames for the object types BoGoma generates or commonly shows.
var ObjectNames = map[uint16]string{
	0x0000: "Player spawn (TObjPlayerSet)",
	0x0002: "Area warp (TObjAreaWarpForest)",
	0x0003: "Map warp",
	0x0008: "Event trigger (TObjEvtCollision)",
	0x0009: "Collision",
	0x0040: "Shop",
	0x0041: "Luker",
	0x0042: "BGM collision",
	0x0043: "Ragol warp (TObjCityMainWarp)",
	0x0044: "City area warp",
	0x0046: "Shop door",
	0x0047: "Hunter's Guild door",
	0x0048: "Warp door",
	0x0049: "Medical Center door",
}
