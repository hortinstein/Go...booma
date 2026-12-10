package quest

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"bogoma/internal/protocol"
)

// The .bin file is the quest's script plus metadata. On DC (v1 and v2):
//
//	0x000 u32 text_offset        = 0x1D4 (where bytecode starts)
//	0x004 u32 label_table_offset (array of u32 code offsets, one per label)
//	0x008 u32 size               (whole file)
//	0x00C u16 unknown (0xFFFF), u16 unknown (0xFFFF)
//	0x010 u8  language, u8 unknown
//	0x012 u16 quest_number
//	0x014 char name[0x20]
//	0x034 char short_description[0x80]
//	0x0B4 char long_description[0x120]
//	0x1D4 bytecode...
//	      label table...
//
// Both files are PRS-compressed when sent to the client.

const (
	binHeaderSize = 0x1D4
	nameLen       = 0x20
	shortLen      = 0x80
	longLen       = 0x120
)

// Header is the decoded metadata of a .bin file.
type Header struct {
	Number   uint16
	Language byte
	Name     string
	Short    string
	Long     string
}

// ParseBin splits a decompressed .bin into header, code and label table.
func ParseBin(data []byte) (Header, []byte, []uint32, error) {
	if len(data) < binHeaderSize {
		return Header{}, nil, nil, fmt.Errorf("bin: too short (%d bytes)", len(data))
	}
	le := binary.LittleEndian
	textOff := int(le.Uint32(data[0:]))
	labelOff := int(le.Uint32(data[4:]))
	size := int(le.Uint32(data[8:]))
	if size > len(data) || size == 0 {
		size = len(data)
	}
	if textOff < binHeaderSize || labelOff < textOff || labelOff > size {
		return Header{}, nil, nil, fmt.Errorf("bin: bad offsets (text %#x labels %#x size %#x); not a DC v1/v2 quest?", textOff, labelOff, size)
	}
	h := Header{
		Language: data[0x10],
		Number:   le.Uint16(data[0x12:]),
		Name:     protocol.StripColor(protocol.DecodeText(data[0x14 : 0x14+nameLen])),
		Short:    protocol.DecodeText(data[0x34 : 0x34+shortLen]),
		Long:     protocol.DecodeText(data[0xB4 : 0xB4+longLen]),
	}
	code := append([]byte(nil), data[textOff:labelOff]...)
	var labels []uint32
	for off := labelOff; off+4 <= size; off += 4 {
		labels = append(labels, le.Uint32(data[off:]))
	}
	return h, code, labels, nil
}

// BuildBin assembles a .bin file from header, code and labels.
func BuildBin(h Header, code []byte, labels []uint32) []byte {
	b := &protocol.Builder{}
	labelOff := binHeaderSize + len(code)
	b.U32(binHeaderSize).U32(uint32(labelOff)).U32(uint32(labelOff + 4*len(labels)))
	b.U16(0xFFFF).U16(0xFFFF).U8(h.Language).U8(0).U16(h.Number)
	b.Text(protocol.AddColor(h.Name), nameLen).Text(protocol.AddColor(h.Short), shortLen).Text(protocol.AddColor(h.Long), longLen)
	b.Bytes(code)
	for _, l := range labels {
		b.U32(l)
	}
	return b.B
}

// ---------------------------------------------------------------------------
// A tiny assembler for the DC v2 quest VM.
//
// On v1/v2 every argument is encoded inline after the opcode (v3 moved most of
// them to an argument stack). Encodings: register = 1 byte, int = 4 bytes LE,
// 16-bit label = 2 bytes, 32-bit label = 4 bytes, string = NUL-terminated.
// Labels are numbers; the label table maps each number to a code offset, so
// jumps never contain raw offsets. That indirection is what lets us edit
// strings in imported quests: only the label table needs fixing up.

// Opcodes used by BoGoma's generated quests (numbers from newserv's
// QuestScript.cc opcode table, v2 encodings).
const (
	opNop             = 0x00
	opRet             = 0x01
	opLetI            = 0x09 // leti reg, i32
	opSet             = 0x10 // set reg (flag register = 1)
	opMessage         = 0x50 // message i32 npc, string
	opWindowMsg       = 0x5A // window_msg string
	opAddMsg          = 0x5B // add_msg string
	opMesEnd          = 0x5C
	opWinEnd          = 0x5E
	opSetMainWarp     = 0x93 // set_mainwarp i32 floor
	opSetFloorHandler = 0x95 // set_floor_handler i32 floor, l32 label (v2)
	opMapDesignate    = 0xC4 // map_designate reg (uses reg..reg+3)
)

type asm struct {
	code   []byte
	labels map[int]int
}

func newAsm() *asm { return &asm{labels: map[int]int{}} }

func (a *asm) label(n int) { a.labels[n] = len(a.code) }
func (a *asm) op(o byte)   { a.code = append(a.code, o) }
func (a *asm) u8(v byte)   { a.code = append(a.code, v) }
func (a *asm) i32(v int32) { a.code = binary.LittleEndian.AppendUint32(a.code, uint32(v)) }
func (a *asm) str(s string) {
	a.code = append(append(a.code, protocol.EncodeText(protocol.AddColor(s))...), 0)
}
func (a *asm) leti(r byte, v int32) {
	a.op(opLetI)
	a.u8(r)
	a.i32(v)
}

func (a *asm) table() []uint32 {
	max := -1
	for n := range a.labels {
		if n > max {
			max = n
		}
	}
	t := make([]uint32, max+1)
	for i := range t {
		if off, ok := a.labels[i]; ok {
			t[i] = uint32(off)
		} else {
			t[i] = 0xFFFFFFFF
		}
	}
	return t
}

// generateScript produces the bytecode for a BoGoma starter quest:
//
//	start:            register floor handlers, designate Pioneer 2 + Forest 1, ret
//	on_pioneer2:      set_mainwarp 1; show briefing dialogue; ret
//	on_forest1:       show arrival dialogue; ret
func generateScript(dialogue []string) ([]byte, []uint32) {
	const (
		lStart   = 0
		lCity    = 1
		lForest1 = 2
		rArg     = 60 // r60..r63 hold map_designate's 4 arguments
	)
	a := newAsm()
	line := func(i int) string {
		if i < len(dialogue) {
			return dialogue[i]
		}
		return ""
	}

	a.label(lStart)
	a.op(opSetFloorHandler)
	a.i32(0)
	a.i32(lCity)
	a.op(opSetFloorHandler)
	a.i32(1)
	a.i32(lForest1)
	for _, floor := range []int32{0, 1} {
		a.leti(rArg, floor) // floor
		a.leti(rArg+1, 0)   // map type
		a.leti(rArg+2, 0)   // layout variation (matches the 0 we send in 64)
		a.leti(rArg+3, 0)   // unused
		a.op(opMapDesignate)
		a.u8(rArg)
	}
	a.op(opRet)

	window := func(text string) {
		if text == "" {
			return
		}
		a.op(opWindowMsg)
		a.str(text)
		a.op(opWinEnd)
	}

	a.label(lCity)
	a.op(opSetMainWarp)
	a.i32(1) // the Ragol warp takes players to Forest 1
	window(line(0))
	a.op(opRet)

	a.label(lForest1)
	window(line(1))
	a.op(opRet)

	return a.code, a.table()
}

// ---------------------------------------------------------------------------
// Dialogue extraction for imported quests.
//
// A full disassembler needs the complete opcode table, which is out of scope
// here. Instead we look for the opcodes that carry text (message, window_msg,
// add_msg) followed by a printable NUL-terminated string. This is a heuristic,
// so the editor shows each candidate with its offset.

// ScriptString is one editable string found in bytecode.
type ScriptString struct {
	Offset int    `json:"offset"` // offset of the first character in code
	Length int    `json:"length"` // bytes, excluding NUL
	Opcode byte   `json:"opcode"`
	Text   string `json:"text"`
}

func printable(b []byte) bool {
	for _, c := range b {
		if c < 0x20 && c != '\n' && c != '\t' {
			return false
		}
	}
	return true
}

// FindStrings scans bytecode for text arguments.
func FindStrings(code []byte) []ScriptString {
	var out []ScriptString
	for i := 0; i < len(code); i++ {
		op := code[i]
		start := -1
		switch op {
		case opWindowMsg, opAddMsg:
			start = i + 1
		case opMessage:
			start = i + 5
		}
		if start < 0 || start >= len(code) {
			continue
		}
		end := bytes.IndexByte(code[start:], 0)
		if end < 2 || !printable(code[start:start+end]) {
			continue
		}
		s := code[start : start+end]
		out = append(out, ScriptString{Offset: start, Length: end, Opcode: op, Text: protocol.DecodeText(s)})
		i = start + end
	}
	return out
}

// ReplaceStrings rewrites strings in code (matched by Offset) and fixes up the
// label table so every label after an edited string moves by the size change.
func ReplaceStrings(code []byte, labels []uint32, edits map[int]string) ([]byte, []uint32) {
	found := FindStrings(code)
	out := make([]byte, 0, len(code))
	newLabels := append([]uint32(nil), labels...)
	prev := 0
	for _, s := range found {
		text, ok := edits[s.Offset]
		if !ok {
			continue
		}
		enc := protocol.EncodeText(text)
		out = append(out, code[prev:s.Offset]...)
		out = append(out, enc...)
		delta := len(enc) - s.Length
		for i, l := range labels {
			if l != 0xFFFFFFFF && int(l) > s.Offset {
				newLabels[i] = uint32(int(newLabels[i]) + delta)
			}
		}
		prev = s.Offset + s.Length
	}
	out = append(out, code[prev:]...)
	return out, newLabels
}
