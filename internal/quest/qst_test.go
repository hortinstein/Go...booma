package quest

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bogoma/internal/crypto"
	"bogoma/internal/protocol"
)

func TestQSTRoundTrip(t *testing.T) {
	for _, q := range Builtins() {
		data, err := q.QST()
		if err != nil {
			t.Fatal(err)
		}
		// DC framing: 44, flag 0, size 0x3C.
		if !bytes.HasPrefix(data, []byte{0x44, 0x00, 0x3C, 0x00}) {
			t.Fatalf("%s: starts % X", q.ID, data[:4])
		}
		d, err := DecodeQST(data)
		if err != nil {
			t.Fatal(err)
		}
		if d.Format != "DC" || d.Download || d.Name != q.Name || len(d.Files) != 2 {
			t.Fatalf("%s: decoded %s %v %q %d files", q.ID, d.Format, d.Download, d.Name, len(d.Files))
		}
		f, _ := q.Build()
		if !bytes.Equal(d.Files[q.BinFilename()], f.Bin) || !bytes.Equal(d.Files[q.DatFilename()], f.Dat) {
			t.Fatalf("%s: files differ after the round trip", q.ID)
		}
		back, err := ImportQST(q.ID, data)
		if err != nil {
			t.Fatal(err)
		}
		if back.Name != q.Name || back.EnemyCount() != q.EnemyCount() {
			t.Fatalf("%s: reimported %q with %d enemies", q.ID, back.Name, back.EnemyCount())
		}
	}
}

// qstPacket frames one command for format "DC" (also GC) or "PC".
func qstPacket(format string, cmd, flag byte, body []byte) []byte {
	b := &protocol.Builder{}
	if format == "PC" {
		b.U16(uint16(len(body) + 4)).U8(cmd).U8(flag)
	} else {
		b.U8(cmd).U8(flag).U16(uint16(len(body) + 4))
	}
	return b.Bytes(body).B
}

// gcOpen is the PC/GC open-file layout: name[0x22], u16 type, filename[0x10], u32 size.
func gcOpen(name, fn string, size int) []byte {
	return (&protocol.Builder{}).Text("PSO/"+name, 0x22).U16(0).Text(fn, 0x10).U32(uint32(size)).B
}

func TestDecodeQSTOtherFormats(t *testing.T) {
	bin := bytes.Repeat([]byte{1, 2, 3}, 0x300) // 0x900 bytes: three chunks
	dat := []byte("dat file")
	for _, format := range []string{"GC", "PC"} {
		var data []byte
		data = append(data, qstPacket(format, 0x44, 0, gcOpen("Hunt", "q1.bin", len(bin)))...)
		data = append(data, qstPacket(format, 0x44, 0, gcOpen("Hunt", "q1.dat", len(dat)))...)
		// Chunks out of order, to check the index in the flag is used.
		data = append(data, qstPacket(format, 0x13, 2, protocol.WriteFileChunk("q1.bin", bin[0x800:]))...)
		data = append(data, qstPacket(format, 0x13, 0, protocol.WriteFileChunk("q1.bin", bin[:0x400]))...)
		data = append(data, qstPacket(format, 0x13, 1, protocol.WriteFileChunk("q1.bin", bin[0x400:0x800]))...)
		data = append(data, qstPacket(format, 0x13, 0, protocol.WriteFileChunk("q1.dat", dat))...)
		d, err := DecodeQST(data)
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if d.Format != format || d.Name != "Hunt" || !bytes.Equal(d.Files["q1.bin"], bin) || !bytes.Equal(d.Files["q1.dat"], dat) {
			t.Fatalf("%s: decoded %s %q", format, d.Format, d.Name)
		}
	}
}

func TestDecodeQSTUnindexedChunks(t *testing.T) {
	bin := bytes.Repeat([]byte{7}, 0x500)
	var data []byte
	data = append(data, qstPacket("DC", 0x44, 0, protocol.OpenFile("Old", "a.bin", len(bin)))...)
	data = append(data, qstPacket("DC", 0x13, 0, protocol.WriteFileChunk("a.bin", bin[:0x400]))...)
	data = append(data, qstPacket("DC", 0x13, 0, protocol.WriteFileChunk("a.bin", bin[0x400:]))...)
	d, err := DecodeQST(data)
	if err != nil || !bytes.Equal(d.Files["a.bin"], bin) {
		t.Fatalf("err %v, got %d bytes", err, len(d.Files["a.bin"]))
	}
}

func TestDecodeQSTDownloadQuest(t *testing.T) {
	plain := []byte("PRS data of a download quest!") // 29 bytes: not a multiple of 4
	const key = 0x1234ABCD
	enc := make([]byte, 32)
	copy(enc, plain)
	if err := crypto.NewCipher(key).Encrypt(enc); err != nil {
		t.Fatal(err)
	}
	file := (&protocol.Builder{}).U32(1000).U32(key).Bytes(enc[:len(plain)]).B
	var data []byte
	data = append(data, qstPacket("DC", 0xA6, 0, protocol.OpenFile("DL", "d.bin", len(file)))...)
	data = append(data, qstPacket("DC", 0xA7, 0, protocol.WriteFileChunk("d.bin", file))...)
	d, err := DecodeQST(data)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Download || !bytes.Equal(d.Files["d.bin"], plain) {
		t.Fatalf("download %v, got %q", d.Download, d.Files["d.bin"])
	}
}

func TestDecodeQSTRejects(t *testing.T) {
	bb := make([]byte, 0x60)
	bb[0], bb[2] = 0x58, 0x44
	for name, data := range map[string][]byte{
		"empty":      nil,
		"blue burst": bb,
		"garbage":    bytes.Repeat([]byte{0xEE}, 0x80),
		"huge file":  qstPacket("DC", 0x44, 0, protocol.OpenFile("X", "x.bin", 1<<30)),
	} {
		if _, err := DecodeQST(data); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := DecodeQST(bb); err == nil || !strings.Contains(err.Error(), "Blue Burst") {
		t.Errorf("blue burst error %v", err)
	}
}

func TestCatalogLoadsQSTFiles(t *testing.T) {
	dir := t.TempDir()
	data, err := Builtins()[1].QST()
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "q-pack.qst"), data, 0o644)
	c, errs := NewCatalog(dir)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	q, ok := c.Get("q-pack")
	if !ok || q.Source != "imported:q-pack.qst" || q.Name != Builtins()[1].Name {
		t.Fatalf("got %+v", q)
	}
}

func FuzzDecodeQST(f *testing.F) {
	if data, err := Builtins()[0].QST(); err == nil {
		f.Add(data)
	}
	f.Add(qstPacket("PC", 0x44, 0, gcOpen("x", "x.bin", 4)))
	f.Fuzz(func(t *testing.T, data []byte) {
		DecodeQST(data) // must not panic
	})
}
