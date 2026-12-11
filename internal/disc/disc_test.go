package disc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// buildISO makes a tiny ISO 9660 volume: PVD at 16, root dir at 18 (absolute
// LBA base+18) holding SUB/ (19) and HELLO.TXT (20); SUB/ holds DEEP.BIN (21).
func buildISO(base int64) [][]byte {
	sec := make([][]byte, 24)
	for i := range sec {
		sec[i] = make([]byte, 2048)
	}
	rec := func(name string, lba, size int64, dir bool) []byte {
		r := make([]byte, 33+len(name)+(1-len(name)%2))
		r[0] = byte(len(r))
		binary.LittleEndian.PutUint32(r[2:], uint32(lba))
		binary.LittleEndian.PutUint32(r[10:], uint32(size))
		if dir {
			r[25] = 2
		}
		r[32] = byte(len(name))
		copy(r[33:], name)
		return r
	}
	dir := func(self, parent int64, ents ...[]byte) []byte {
		b := append(rec("\x00", self, 2048, true), rec("\x01", parent, 2048, true)...)
		for _, e := range ents {
			b = append(b, e...)
		}
		return b
	}
	copy(sec[16], pvdMagic)
	copy(sec[16][40:], "TESTVOL")
	copy(sec[16][156:], rec("\x00", base+18, 2048, true))
	copy(sec[18], dir(base+18, base+18, rec("HELLO.TXT;1", base+20, 5, false), rec("SUB", base+19, 2048, true)))
	copy(sec[19], dir(base+19, base+18, rec("DEEP.BIN;1", base+21, 3000, false)))
	copy(sec[20], "hello")
	for i := 0; i < 3000; i++ {
		if i < 2048 {
			sec[21][i] = byte(i)
		} else {
			sec[22][i-2048] = byte(i)
		}
	}
	return sec
}

func write(t *testing.T, sec [][]byte, sf sectorFormat, lead int) string {
	t.Helper()
	var b bytes.Buffer
	b.Write(make([]byte, lead)) // e.g. a first session before the data track
	for _, s := range sec {
		b.Write(make([]byte, sf.inset))
		b.Write(s)
		b.Write(make([]byte, sf.size-sf.inset-2048))
	}
	p := filepath.Join(t.TempDir(), "img.cdi")
	if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestOpenFormats(t *testing.T) {
	for _, sf := range formats {
		for _, base := range []int64{0, 45000, 105000} {
			img, err := Open(write(t, buildISO(base), sf, 12345))
			if err != nil {
				t.Fatalf("%+v base %d: %v", sf, base, err)
			}
			if img.Volume != "TESTVOL" || img.base != base {
				t.Errorf("%+v: volume %q base %d", sf, img.Volume, img.base)
			}
			names, err := img.ReadDir("/")
			if err != nil || len(names) != 2 || names[0] != "HELLO.TXT" || names[1] != "SUB" {
				t.Fatalf("%+v: root %v %v", sf, names, err)
			}
			if b, err := img.ReadFile("hello.txt"); err != nil || string(b) != "hello" {
				t.Errorf("%+v: hello %q %v", sf, b, err)
			}
			b, err := img.ReadFile("/sub/deep.bin")
			if err != nil || len(b) != 3000 || b[2999] != byte(2999%256) || b[2048] != 0 {
				t.Errorf("%+v: deep %d %v", sf, len(b), err)
			}
			if _, err := img.ReadFile("nope"); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("missing file: %v", err)
			}
			img.Close()
		}
	}
}

func TestOpenRejectsGarbage(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.iso")
	os.WriteFile(p, bytes.Repeat([]byte("\x01CD001\x01junk"), 5000), 0o644)
	if _, err := Open(p); err == nil {
		t.Fatal("garbage accepted")
	}
	if _, err := Open("x.chd"); err == nil {
		t.Fatal("chd accepted")
	}
}

// With BOGOMA_DISC pointing at a real image, check the PSO directories.
func TestRealDisc(t *testing.T) {
	path := os.Getenv("BOGOMA_DISC")
	if path == "" {
		t.Skip("set BOGOMA_DISC to a disc image to run")
	}
	img, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer img.Close()
	names, err := img.ReadDir("PSO/SCENE")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("volume %q, %d scene files", img.Volume, len(names))
	if b, err := img.ReadFile("PSO/SCENE/MAP_FOREST01C.REL"); err != nil || len(b) < 0x20 {
		t.Fatalf("forest collision: %d %v", len(b), err)
	}
}
