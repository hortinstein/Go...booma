// Package arc reads the archive formats PSO keeps its models in:
//
//   - GSL, an area's bundle (GSL_FOREST01.GSL): a table of 0x30-byte
//     entries {name[0x20], u32 offset in 0x800-byte sectors, u32 size}
//     ended by an empty name.
//   - BML, a model bundle: a 0x40-byte header {u32 0, u32 count, ...}, then
//     count 0x40-byte entries {name[0x20], u32 compressed size, u32 0,
//     u32 size, u32 texture compressed size, u32 texture size}. Data starts
//     at the next 0x800 boundary; each file is PRS compressed, followed by
//     its PVM textures (also PRS) when it has any, each on a 0x20 boundary.
//
// AFS archives are in internal/pvr; PRS in internal/prs.
package arc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"bogoma/internal/prs"
)

// File is one archive member.
type File struct {
	Name string
	Data []byte // as stored (BML members: still compressed)
	Tex  []byte // BML only: the member's compressed PVM, if any

	size, texSize int
}

// GSL lists an area bundle's members.
func GSL(d []byte) ([]File, error) {
	var out []File
	for o := 0; o+0x30 <= len(d); o += 0x30 {
		name := cstr(d[o : o+0x20])
		if name == "" {
			return out, nil
		}
		off := int(binary.LittleEndian.Uint32(d[o+0x20:])) * 0x800
		size := int(binary.LittleEndian.Uint32(d[o+0x24:]))
		if off < 0 || size < 0 || off+size > len(d) {
			return nil, fmt.Errorf("GSL member %s outside archive", name)
		}
		out = append(out, File{Name: name, Data: d[off : off+size]})
	}
	return nil, errors.New("GSL table not terminated")
}

// BML lists a model bundle's members.
func BML(d []byte) ([]File, error) {
	if len(d) < 0x40 {
		return nil, errors.New("short BML")
	}
	n := int(binary.LittleEndian.Uint32(d[4:]))
	if n < 1 || n > 1024 || 0x40+n*0x40 > len(d) {
		return nil, fmt.Errorf("bad BML count %d", n)
	}
	out := make([]File, n)
	off := align(0x40+n*0x40, 0x800)
	for i := range out {
		e := d[0x40+i*0x40:]
		f := File{Name: cstr(e[:0x20])}
		cs := int(binary.LittleEndian.Uint32(e[0x20:]))
		f.size = int(binary.LittleEndian.Uint32(e[0x28:]))
		ts := int(binary.LittleEndian.Uint32(e[0x2C:]))
		f.texSize = int(binary.LittleEndian.Uint32(e[0x30:]))
		if off+cs > len(d) {
			return nil, fmt.Errorf("BML member %s outside archive", f.Name)
		}
		f.Data = d[off : off+cs]
		off = align(off+cs, 0x20)
		if ts > 0 {
			if off+ts > len(d) {
				return nil, fmt.Errorf("BML textures of %s outside archive", f.Name)
			}
			f.Tex = d[off : off+ts]
			off = align(off+ts, 0x20)
		}
		out[i] = f
	}
	return out, nil
}

// Unpack decompresses a BML member's data; TexData its textures (nil if none).
func (f File) Unpack() ([]byte, error) { return prs.Decompress(f.Data, max(f.size, 1)+64) }

func (f File) TexData() ([]byte, error) {
	if len(f.Tex) == 0 {
		return nil, nil
	}
	return prs.Decompress(f.Tex, max(f.texSize, 1)+64)
}

// Find returns the member called name (case-insensitive).
func Find(fs []File, name string) (File, bool) {
	for _, f := range fs {
		if strings.EqualFold(f.Name, name) {
			return f, true
		}
	}
	return File{}, false
}

func cstr(b []byte) string {
	if z := bytes.IndexByte(b, 0); z >= 0 {
		b = b[:z]
	}
	return string(b)
}

func align(n, a int) int { return (n + a - 1) / a * a }

// Size is a BML member's decompressed size.
func (f File) Size() int { return f.size }
