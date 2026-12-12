package quest

import (
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"bogoma/internal/crypto"
	"bogoma/internal/protocol"
)

// .qst files
//
// A .qst is how quests are shared between servers and tools. It is nothing
// more than the packets a server sends to download the quest, stored
// unencrypted one after another: an "open file" command (44 for an online
// quest, A6 for a download quest) for each file, then the "write file"
// commands (13 or A7) carrying it in 0x400-byte chunks, with the chunk index
// in the header's flag byte. So the same code that streams a quest to a
// Dreamcast (server.SendQuestFiles) also describes this file format.
//
// Each PSO version frames those packets its own way, which the first four
// bytes give away (newserv, Quest.cc decode_qst_data):
//
//	DC/GC: 44 ?? 3C 00   header: command u8, flag u8, size u16
//	PC:    3C 00 44 ??   header: size u16, command u8, flag u8
//	BB:    58 00 44 00   8-byte header (not read here)
//
// DC and GC share the header but not the open-file layout: DC has a 1-byte
// type and a 0x11-byte filename at 0x23, PC and GC a 2-byte type and a
// 0x10-byte filename at 0x24. Download quests (A6/A7) are also encrypted
// with the PSO V2 cipher: each file starts with its decompressed size and
// the cipher key, both u32.
//
// BoGoma writes DC v2 online-quest .qst files, the format newserv writes for
// DC_V2.

const (
	qstOpenSize  = 0x3C  // header + 0x38
	qstWriteSize = 0x418 // header + 0x414
	cmdOpenDLQ   = 0xA6
	cmdWriteDLQ  = 0xA7
	maxQSTFile   = 4 << 20 // far above any real quest file
)

// EncodeQST builds a DC v2 .qst from a quest's PRS-compressed files. name is
// the quest's title (sent after "PSO/" in the open-file command); files maps
// filenames (at most 16 characters, e.g. quest58.bin) to their bytes.
func EncodeQST(name string, files map[string][]byte) []byte {
	names := make([]string, 0, len(files))
	for fn := range files {
		names = append(names, fn)
	}
	// .bin before .dat, as servers send them.
	sort.Strings(names)
	b := &protocol.Builder{}
	for _, fn := range names {
		b.U8(protocol.CmdOpenFile).U8(0).U16(qstOpenSize)
		b.Bytes(protocol.OpenFile(name, fn, len(files[fn])))
	}
	for _, fn := range names {
		data := files[fn]
		for off, chunk := 0, 0; off < len(data); off, chunk = off+0x400, chunk+1 {
			end := min(off+0x400, len(data))
			b.U8(protocol.CmdWriteFile).U8(byte(chunk)).U16(qstWriteSize)
			b.Bytes(protocol.WriteFileChunk(fn, data[off:end]))
		}
	}
	return b.B
}

// QST is a decoded .qst file.
type QST struct {
	Name     string            // title from the open-file command, without "PSO/"
	Files    map[string][]byte // filename -> PRS-compressed contents
	Download bool              // a download quest (A6/A7), already decrypted
	Format   string            // "DC", "GC" or "PC"
}

// DecodeQST reads a .qst written for PSO DC, PC or GC.
func DecodeQST(data []byte) (*QST, error) {
	if len(data) < qstOpenSize {
		return nil, errors.New("qst: too short")
	}
	var pc bool
	switch {
	case (data[0] == protocol.CmdOpenFile || data[0] == cmdOpenDLQ) && protocol.U16At(data, 2) == qstOpenSize:
	case protocol.U16At(data, 0) == qstOpenSize && (data[2] == protocol.CmdOpenFile || data[2] == cmdOpenDLQ):
		pc = true
	case protocol.U16At(data, 0) == 0x58:
		return nil, errors.New("qst: this is a Blue Burst quest; BoGoma serves PSO Ver.2 (DC)")
	default:
		return nil, errors.New("qst: not a quest file (no open-file command at the start)")
	}
	// DC's open-file has a 1-byte type; GC's (and PC's) a 2-byte one, so a
	// DC file reads as a huge GC type. newserv uses the same test.
	dcLayout := !pc && protocol.U16At(data, 4+0x22) > 3
	format := map[bool]string{true: "DC", false: "GC"}[dcLayout]
	if pc {
		format = "PC"
	}

	type file struct {
		size   int
		chunks map[int][]byte
	}
	q := &QST{Files: map[string][]byte{}, Format: format}
	files := map[string]*file{}
	var order []string
	inOrder := true // some tools write 0 as every chunk index
	for off := 0; off+4 <= len(data); {
		var cmd, flag byte
		var size int
		if pc {
			size, cmd, flag = int(protocol.U16At(data, off)), data[off+2], data[off+3]
		} else {
			cmd, flag, size = data[off], data[off+1], int(protocol.U16At(data, off+2))
		}
		if size < 4 || off+size > len(data) {
			return nil, fmt.Errorf("qst: command at 0x%X runs past the end of the file", off)
		}
		body := data[off+4 : off+size]
		switch cmd {
		case protocol.CmdOpenFile, cmdOpenDLQ:
			if size != qstOpenSize {
				return nil, fmt.Errorf("qst: open-file command at 0x%X has size 0x%X", off, size)
			}
			q.Download = cmd == cmdOpenDLQ
			name := protocol.TextAt(body, 0, 0x22)
			fn := protocol.TextAt(body, 0x24, 0x10)
			if dcLayout {
				fn = protocol.TextAt(body, 0x23, 0x11)
			}
			if q.Name == "" {
				q.Name = strings.TrimPrefix(name, "PSO/")
			}
			if files[fn] != nil {
				return nil, fmt.Errorf("qst: %s is opened twice", fn)
			}
			fsize := int(protocol.U32At(body, 0x34))
			if fsize > maxQSTFile {
				return nil, fmt.Errorf("qst: %s claims %d bytes", fn, fsize)
			}
			files[fn] = &file{size: fsize, chunks: map[int][]byte{}}
			order = append(order, fn)
		case protocol.CmdWriteFile, cmdWriteDLQ:
			// Some tools include BB's 4 padding bytes in the size.
			if size < qstWriteSize {
				return nil, fmt.Errorf("qst: write-file command at 0x%X has size 0x%X", off, size)
			}
			fn, chunk := protocol.ParseWriteFileChunk(body)
			f := files[fn]
			if f == nil {
				return nil, fmt.Errorf("qst: chunk for %s, which was never opened", fn)
			}
			idx := int(flag)
			if idx != 0 {
				inOrder = false
			}
			if inOrder {
				idx = len(f.chunks)
			}
			if idx*0x400+len(chunk) > f.size {
				return nil, fmt.Errorf("qst: chunk %d of %s goes past its size %d", idx, fn, f.size)
			}
			f.chunks[idx] = chunk
		default:
			return nil, fmt.Errorf("qst: unexpected command %02X at 0x%X", cmd, off)
		}
		off += size
	}
	for _, fn := range order {
		f := files[fn]
		buf := make([]byte, f.size)
		for idx, c := range f.chunks {
			copy(buf[idx*0x400:], c)
		}
		if q.Download {
			var err error
			if buf, err = decryptDLQ(buf); err != nil {
				return nil, fmt.Errorf("qst: %s: %w", fn, err)
			}
		}
		q.Files[fn] = buf
	}
	return q, nil
}

// decryptDLQ undoes download-quest encryption: u32 decompressed size, u32
// key, then PRS data encrypted with the V2 (DC/PC) cipher seeded with key.
func decryptDLQ(b []byte) ([]byte, error) {
	if len(b) < 8 {
		return nil, errors.New("download quest file too short")
	}
	key := protocol.U32At(b, 4)
	n := len(b) - 8
	buf := make([]byte, (n+3)&^3) // the cipher works in 4-byte words
	copy(buf, b[8:])
	if err := crypto.NewCipher(key).Decrypt(buf); err != nil {
		return nil, err
	}
	return buf[:n], nil
}

// Pair returns the .bin and .dat files of a decoded .qst.
func (q *QST) Pair() (bin, dat []byte, err error) {
	for fn, b := range q.Files {
		switch strings.ToLower(path.Ext(fn)) {
		case ".bin":
			bin = b
		case ".dat":
			dat = b
		}
	}
	if bin == nil || dat == nil {
		return nil, nil, errors.New("qst: needs one .bin and one .dat file")
	}
	return bin, dat, nil
}

// ImportQST builds a Quest from a .qst file's contents.
func ImportQST(id string, data []byte) (*Quest, error) {
	q, err := DecodeQST(data)
	if err != nil {
		return nil, err
	}
	bin, dat, err := q.Pair()
	if err != nil {
		return nil, err
	}
	return Import(id, bin, dat)
}

// QST encodes the quest as a DC v2 .qst file.
func (q *Quest) QST() ([]byte, error) {
	f, err := q.Build()
	if err != nil {
		return nil, err
	}
	return EncodeQST(q.Name, map[string][]byte{q.BinFilename(): f.Bin, q.DatFilename(): f.Dat}), nil
}
