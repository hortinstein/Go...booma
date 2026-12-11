// Package disc reads files from a Dreamcast disc image the operator owns, so
// tools can extract game data locally (map geometry for the dashboard). It
// never writes to the image, and nothing it reads is meant to be committed:
// disc images and anything extracted from them stay git-ignored.
//
// Supported: DiscJuggler .cdi, .gdi (track list + raw track files) and plain
// .iso/.bin images whose data track holds an ISO 9660 filesystem. The data
// track is found by its primary volume descriptor, so the exact container
// layout doesn't matter. CHD is compressed and not supported: convert it to
// GDI first (chdman extractcd).
package disc

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// sectorFormat is how 2048 bytes of user data sit in each stored sector.
type sectorFormat struct {
	size  int64 // stored bytes per sector
	inset int64 // offset of the user data inside a stored sector
}

var formats = []sectorFormat{
	{2048, 0},  // cooked
	{2336, 8},  // Mode 2 without sync/header (CDI)
	{2352, 24}, // raw Mode 2 Form 1
	{2352, 16}, // raw Mode 1 (GD-ROM high-density area)
}

// Image is an open disc image with its data track located.
type Image struct {
	f      *os.File
	start  int64 // file offset of the data track's first sector
	fmt    sectorFormat
	base   int64 // absolute LBA of the track's first sector
	end    int64 // file offset where this track ends (or file size)
	Volume string
	root   entry
}

type entry struct {
	name string
	lba  int64
	size int64
	dir  bool
}

// Open locates the ISO 9660 filesystem in a disc image.
func Open(path string) (*Image, error) {
	if strings.EqualFold(filepath.Ext(path), ".chd") {
		return nil, errors.New("CHD images are compressed: convert to GDI first (chdman extractcd -i in.chd -o out.gdi)")
	}
	if strings.EqualFold(filepath.Ext(path), ".gdi") {
		return openGDI(path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	img, err := scan(f)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return img, nil
}

func (img *Image) Close() error { return img.f.Close() }

// openGDI reads the track list and opens the last data track: on a GD-ROM
// that's the high-density area holding the game's filesystem.
func openGDI(path string) (*Image, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n")
	type track struct {
		lba  int64
		data bool
		size int64
		file string
	}
	var tracks []track
	for _, ln := range lines[1:] {
		fs := strings.Fields(ln)
		if len(fs) < 6 {
			continue
		}
		lba, err1 := strconv.ParseInt(fs[1], 10, 64)
		typ, err2 := strconv.Atoi(fs[2])
		size, err3 := strconv.ParseInt(fs[3], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		name := strings.Trim(strings.Join(fs[4:len(fs)-1], " "), `"`)
		tracks = append(tracks, track{lba, typ == 4, size, name})
	}
	for i := len(tracks) - 1; i >= 0; i-- {
		t := tracks[i]
		if !t.data {
			continue
		}
		f, err := os.Open(filepath.Join(filepath.Dir(path), filepath.Base(t.file)))
		if err != nil {
			return nil, err
		}
		inset := int64(0)
		if t.size == 2352 {
			inset = 16
		}
		st, _ := f.Stat()
		img := &Image{f: f, start: 0, fmt: sectorFormat{t.size, inset}, base: t.lba, end: st.Size()}
		if err := img.readPVD(); err != nil {
			f.Close()
			return nil, fmt.Errorf("%s: %w", t.file, err)
		}
		return img, nil
	}
	return nil, errors.New("no data track in GDI")
}

var pvdMagic = []byte("\x01CD001\x01")

// scan finds every primary volume descriptor in the file and keeps the last
// one that yields a readable root directory: on a multi-session CDI the game
// is in the last session.
func scan(f *os.File) (*Image, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	var hits []int64
	r := bufio.NewReaderSize(f, 1<<20)
	const chunk = 1 << 20
	buf := make([]byte, chunk+len(pvdMagic))
	var off int64
	carry := 0
	for {
		n, err := io.ReadFull(r, buf[carry:carry+chunk])
		data := buf[:carry+n]
		for i := 0; ; {
			j := bytes.Index(data[i:], pvdMagic)
			if j < 0 {
				break
			}
			hits = append(hits, off-int64(carry)+int64(i+j))
			i += j + 1
		}
		if err != nil {
			break
		}
		off += int64(n)
		carry = copy(buf, data[len(data)-len(pvdMagic)+1:])
	}
	var lastErr error = errors.New("no ISO 9660 volume descriptor found")
	for k := len(hits) - 1; k >= 0; k-- {
		for _, sf := range formats {
			start := hits[k] - sf.inset - 16*sf.size
			if start < 0 {
				continue
			}
			img := &Image{f: f, start: start, fmt: sf, end: st.Size()}
			if err := img.readPVD(); err != nil {
				lastErr = err
				continue
			}
			return img, nil
		}
	}
	return nil, lastErr
}

// sector reads the user data of track-relative sector n.
func (img *Image) sector(n int64) ([]byte, error) {
	off := img.start + n*img.fmt.size + img.fmt.inset
	if n < 0 || off+2048 > img.end {
		return nil, fmt.Errorf("sector %d outside the image", n)
	}
	b := make([]byte, 2048)
	if _, err := img.f.ReadAt(b, off); err != nil {
		return nil, err
	}
	return b, nil
}

// readPVD validates the descriptor at sector 16 and works out the track's
// base LBA: directory records hold absolute LBAs, and the root directory
// is found by scanning the sectors after the descriptors for a record that
// points at itself.
func (img *Image) readPVD() error {
	pvd, err := img.sector(16)
	if err != nil {
		return err
	}
	if !bytes.Equal(pvd[:7], pvdMagic) {
		return errors.New("no volume descriptor at sector 16")
	}
	rootLBA := int64(binary.LittleEndian.Uint32(pvd[156+2:]))
	rootSize := int64(binary.LittleEndian.Uint32(pvd[156+10:]))
	img.Volume = strings.TrimSpace(strings.TrimRight(string(pvd[40:72]), "\x00"))
	if img.base == 0 {
		found := false
		for s := int64(17); s < 512; s++ {
			d, err := img.sector(s)
			if err != nil {
				break
			}
			// "." record: length 34, name length 1, name 0x00, extent = itself.
			if d[0] == 34 && d[32] == 1 && d[33] == 0 && int64(binary.LittleEndian.Uint32(d[2:])) == rootLBA {
				img.base = rootLBA - s
				found = true
				break
			}
		}
		if !found {
			return errors.New("root directory not found")
		}
	}
	if rootLBA-img.base < 0 || rootSize <= 0 || rootSize > 1<<24 {
		return errors.New("implausible root directory")
	}
	img.root = entry{name: "/", lba: rootLBA, size: rootSize, dir: true}
	_, err = img.list(img.root)
	return err
}

func (img *Image) read(lba, size int64) ([]byte, error) {
	if size < 0 || size > 1<<30 {
		return nil, fmt.Errorf("implausible file size %d", size)
	}
	out := make([]byte, 0, size)
	for n := lba - img.base; int64(len(out)) < size; n++ {
		s, err := img.sector(n)
		if err != nil {
			return nil, err
		}
		out = append(out, s...)
	}
	return out[:size], nil
}

func (img *Image) list(dir entry) ([]entry, error) {
	d, err := img.read(dir.lba, dir.size)
	if err != nil {
		return nil, err
	}
	var out []entry
	for i := 0; i < len(d); {
		l := int(d[i])
		if l == 0 {
			i = (i/2048 + 1) * 2048
			continue
		}
		if l < 34 || i+l > len(d) || 33+int(d[i+32]) > l {
			return nil, fmt.Errorf("bad directory record in %s", dir.name)
		}
		rec := d[i : i+l]
		name := string(rec[33 : 33+int(rec[32])])
		i += l
		if name == "\x00" || name == "\x01" {
			continue
		}
		if k := strings.IndexByte(name, ';'); k >= 0 {
			name = name[:k]
		}
		out = append(out, entry{name: name, lba: int64(binary.LittleEndian.Uint32(rec[2:])),
			size: int64(binary.LittleEndian.Uint32(rec[10:])), dir: rec[25]&2 != 0})
	}
	return out, nil
}

func (img *Image) lookup(path string) (entry, error) {
	cur := img.root
	for _, part := range strings.Split(strings.Trim(path, "/"), "/") {
		if part == "" {
			continue
		}
		ents, err := img.list(cur)
		if err != nil {
			return entry{}, err
		}
		found := false
		for _, e := range ents {
			if strings.EqualFold(e.name, part) {
				cur, found = e, true
				break
			}
		}
		if !found {
			return entry{}, fmt.Errorf("%s: %w", path, os.ErrNotExist)
		}
	}
	return cur, nil
}

// ReadDir lists a directory's names (case as stored, usually upper case).
func (img *Image) ReadDir(path string) ([]string, error) {
	e, err := img.lookup(path)
	if err != nil {
		return nil, err
	}
	if !e.dir {
		return nil, fmt.Errorf("%s is not a directory", path)
	}
	ents, err := img.list(e)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(ents))
	for i, x := range ents {
		names[i] = x.name
	}
	sort.Strings(names)
	return names, nil
}

// ReadFile returns a file's contents; path matching ignores case.
func (img *Image) ReadFile(path string) ([]byte, error) {
	e, err := img.lookup(path)
	if err != nil {
		return nil, err
	}
	if e.dir {
		return nil, fmt.Errorf("%s is a directory", path)
	}
	return img.read(e.lba, e.size)
}
