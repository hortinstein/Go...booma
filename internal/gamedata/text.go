package gamedata

import (
	"encoding/binary"
	"errors"
	"fmt"

	"bogoma/internal/crypto"
	"bogoma/internal/prs"
)

// Text is the game's English string table (TEXTENGLISH.PR2): collections
// of strings, each a list the game indexes by number.
type Text [][]string

// Collections of TEXTENGLISH.PR2 on PSO Ver.2 (US).
const (
	textEnemies         = 275 // normal/hard/very hard names, indexed by enemy kind
	textEnemiesUltimate = 276
	textItems           = 277 // item names, indexed by the item tables' name id
	textClasses         = 280
	textTechDescs       = 281 // short technique descriptions
	textItemDescs       = 282 // item descriptions, indexed like textItems
	textTechLong        = 283
	textStory           = 284 // the opening story, one line per entry
)

// parseText decodes a .PR2 file: u32 decompressed size, u32 cipher seed,
// then PRS data encrypted with the PSO (Dreamcast) stream cipher. The
// decompressed file ends with a REL-style footer whose last word points at
// the table of collections; each collection is an array of string offsets.
func parseText(raw []byte) (Text, error) {
	if len(raw) < 16 {
		return nil, errors.New("short text file")
	}
	size := int(binary.LittleEndian.Uint32(raw))
	seed := binary.LittleEndian.Uint32(raw[4:])
	body := append([]byte(nil), raw[8:]...)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	if err := crypto.NewCipher(seed).XOR(body); err != nil {
		return nil, err
	}
	d, err := prs.Decompress(body, size+16)
	if err != nil {
		return nil, fmt.Errorf("text: %w", err)
	}
	if len(d) < size || size < 8 {
		return nil, errors.New("text: short output")
	}
	d = d[:size]
	u32 := func(o int) int {
		if o < 0 || o+4 > len(d) {
			return -1
		}
		return int(binary.LittleEndian.Uint32(d[o:]))
	}
	root := u32(len(d) - 4)
	if root <= 0 || root >= len(d) {
		return nil, errors.New("text: bad root")
	}
	var starts []int
	for o := root; o+4 <= len(d)-4; o += 4 {
		starts = append(starts, u32(o))
	}
	// A collection runs until the next collection's start (they're laid
	// out back to back), or the root table.
	var t Text
	for _, s := range starts {
		end := root
		for _, s2 := range starts {
			if s2 > s && s2 < end {
				end = s2
			}
		}
		var col []string
		for o := s; o >= 0 && o+4 <= end; o += 4 {
			p := u32(o)
			if p < 0 || p >= len(d) {
				break
			}
			col = append(col, latin1(d[p:]))
		}
		t = append(t, col)
	}
	if len(t) <= textClasses || len(t[textItems]) == 0 || t[textItems][0] != "Monomate" {
		return nil, errors.New("text: unexpected layout (not PSO Ver.2 English?)")
	}
	return t, nil
}

// latin1 reads a NUL-terminated ISO 8859-1 string.
func latin1(b []byte) string {
	r := make([]rune, 0, 16)
	for _, c := range b {
		if c == 0 {
			break
		}
		r = append(r, rune(c))
	}
	return string(r)
}

func (t Text) get(col, i int) string {
	if col < len(t) && i >= 0 && i < len(t[col]) {
		return t[col][i]
	}
	return ""
}
