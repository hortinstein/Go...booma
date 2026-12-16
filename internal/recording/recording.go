// Package recording saves every packet the server handles to disk, so any
// game can be rebuilt and studied later (see internal/history).
//
// Files are JSON lines under data/sessions/<YYYY-MM-DD>/:
//
//	<HHMMSS>-<room id>-<name>.jsonl  one per game, from creation to the last player leaving
//	connections.jsonl                everything outside games (login, ship and block menus, lobbies)
//
// A game file starts with an "open" line describing the room. Then come
// "join" and "leave" lines and one line per packet:
//
//	{"t":1733949011234,"s":3,"d":"C","p":"6000140040..."}
//
// t is Unix time in milliseconds, s the session (connection) number, d the
// direction (C: client to server, S: server to client) and p the packet as
// framed (4-byte header, then the payload) in hex. Everything a client sends
// is kept. Of what the server sends, only its own packets are kept. Packets
// it forwards from one client to the others are already recorded once, as
// the sender's C line, and who received them follows from the room's
// members.
//
// Access keys, serial numbers, hardware IDs and e-mail addresses in login
// packets are overwritten before they reach the disk (protocol.Redact).
package recording

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"bogoma/internal/protocol"
)

// Version is written in each game file's open line.
const Version = 1

// Line is one line of a recording.
type Line struct {
	T      int64   `json:"t"`            // Unix milliseconds
	Event  string  `json:"ev,omitempty"` // start, open, join, leave, quest, close; empty for a packet
	S      int     `json:"s,omitempty"`  // session
	Dir    string  `json:"d,omitempty"`  // C or S
	Hex    string  `json:"p,omitempty"`  // header + payload
	Room   *Room   `json:"room,omitempty"`
	Player *Player `json:"player,omitempty"`
	Text   string  `json:"text,omitempty"`
}

// Time is the line's time.
func (l Line) Time() time.Time { return time.UnixMilli(l.T) }

// Packet decodes a packet line.
func (l Line) Packet() (protocol.Packet, bool) {
	b, err := hex.DecodeString(l.Hex)
	if err != nil || len(b) < protocol.HeaderSize {
		return protocol.Packet{}, false
	}
	return protocol.Packet{Command: b[0], Flag: b[1], Payload: b[protocol.HeaderSize:]}, true
}

// Room describes a game when its recording starts.
type Room struct {
	Version    int                 `json:"version"`
	ID         uint32              `json:"id"`
	Name       string              `json:"name"`
	Ship       int                 `json:"ship"`
	Block      int                 `json:"block"`
	Difficulty byte                `json:"difficulty"`
	SectionID  byte                `json:"section_id"`
	Seed       uint32              `json:"seed"`
	Variations protocol.Variations `json:"variations"`
	Created    time.Time           `json:"created"`
}

// Player describes a player joining or leaving a game.
type Player struct {
	Session   int    `json:"session"`
	Slot      int    `json:"slot"`
	GuildCard uint32 `json:"guild_card"`
	Name      string `json:"name"`
	Class     string `json:"class,omitempty"`
	SectionID string `json:"section_id,omitempty"`
	Level     int    `json:"level,omitempty"`
	Bot       bool   `json:"bot,omitempty"`
}

type file struct {
	f    *os.File
	w    *bufio.Writer
	rel  string
	name string
}

// Recorder writes recordings. All its methods may be called on a nil
// Recorder, which records nothing.
type Recorder struct {
	dir   string
	now   func() time.Time
	mu    sync.Mutex
	rooms map[uint32]*file
	conn  *file
	day   string // date of conn
	stop  chan struct{}
	done  chan struct{}
}

// Open starts recording into dir. Buffered lines reach the disk at least
// every flush interval.
func Open(dir string, flush time.Duration) (*Recorder, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	r := &Recorder{dir: dir, now: time.Now, rooms: map[uint32]*file{}, stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(r.done)
		t := time.NewTicker(flush)
		defer t.Stop()
		for {
			select {
			case <-r.stop:
				return
			case <-t.C:
				r.Flush()
			}
		}
	}()
	return r, nil
}

// Dir is the directory recordings are written to.
func (r *Recorder) Dir() string {
	if r == nil {
		return ""
	}
	return r.dir
}

func (r *Recorder) create(rel string) (*file, error) {
	p := filepath.Join(r.dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	return &file{f: f, w: bufio.NewWriterSize(f, 64<<10), rel: filepath.ToSlash(rel)}, nil
}

func (f *file) write(l Line) {
	b, _ := json.Marshal(l)
	f.w.Write(b)
	f.w.WriteByte('\n')
}

func (f *file) close() {
	f.w.Flush()
	f.f.Close()
}

// safeName keeps letters and digits of a game name for its file name.
func safeName(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c < 128 && (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			b.WriteRune(c)
		}
	}
	if b.Len() == 0 {
		return "game"
	}
	return b.String()
}

// OpenRoom starts a game's recording.
func (r *Recorder) OpenRoom(room Room) {
	if r == nil {
		return
	}
	now := r.now()
	room.Version = Version
	rel := filepath.Join(now.Format("2006-01-02"), fmt.Sprintf("%s-%d-%s.jsonl", now.Format("150405"), room.ID, safeName(room.Name)))
	r.mu.Lock()
	defer r.mu.Unlock()
	f, err := r.create(rel)
	if err != nil {
		log.Printf("recording: %v", err)
		return
	}
	f.name = room.Name
	f.write(Line{T: now.UnixMilli(), Event: "open", Room: &room})
	r.rooms[room.ID] = f
}

// Event adds a join, leave, quest or other note to a game's recording.
func (r *Recorder) Event(room uint32, ev string, p *Player, text string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if f := r.rooms[room]; f != nil {
		f.write(Line{T: r.now().UnixMilli(), Event: ev, Player: p, Text: text})
	}
}

// CloseRoom ends a game's recording.
func (r *Recorder) CloseRoom(room uint32) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if f := r.rooms[room]; f != nil {
		f.write(Line{T: r.now().UnixMilli(), Event: "close"})
		f.close()
		delete(r.rooms, room)
	}
}

// Packet records one packet that crossed session's connection. room is
// the game the player is in, or 0 (the packet goes to connections.jsonl).
func (r *Recorder) Packet(room uint32, session int, dir protocol.Direction, p protocol.Packet) {
	if r == nil {
		return
	}
	d := "C"
	if dir == protocol.ServerToClient {
		d = "S"
	}
	l := Line{S: session, Dir: d, Hex: hex.EncodeToString(protocol.Redact(dir, p, true))}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	l.T = now.UnixMilli()
	if f := r.rooms[room]; room != 0 && f != nil {
		f.write(l)
		return
	}
	if day := now.Format("2006-01-02"); r.conn == nil || r.day != day {
		if r.conn != nil {
			r.conn.close()
		}
		f, err := r.create(filepath.Join(day, "connections.jsonl"))
		if err != nil {
			r.conn = nil
			return
		}
		f.write(Line{T: l.T, Event: "start"})
		r.conn, r.day = f, day
	}
	r.conn.write(l)
}

// Flush writes buffered lines to disk.
func (r *Recorder) Flush() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, f := range r.rooms {
		f.w.Flush()
	}
	if r.conn != nil {
		r.conn.w.Flush()
	}
}

// Live maps the files being written for open games to their room IDs.
func (r *Recorder) Live() map[string]uint32 {
	out := map[string]uint32{}
	if r == nil {
		return out
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, f := range r.rooms {
		out[f.rel] = id
	}
	return out
}

// RoomFile is the recording of a game still open ("" if none).
func (r *Recorder) RoomFile(room uint32) string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if f := r.rooms[room]; f != nil {
		return f.rel
	}
	return ""
}

// Close ends every recording (games still open get a close line).
func (r *Recorder) Close() {
	if r == nil {
		return
	}
	close(r.stop)
	<-r.done
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, f := range r.rooms {
		f.write(Line{T: r.now().UnixMilli(), Event: "close", Text: "server stopped"})
		f.close()
		delete(r.rooms, id)
	}
	if r.conn != nil {
		r.conn.close()
		r.conn = nil
	}
}

// Read calls fn for each line of a recording. A torn last line (the server
// stopped mid-write) is skipped.
func Read(root *os.Root, rel string, fn func(Line) error) error {
	f, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var l Line
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		if err := fn(l); err != nil {
			return err
		}
	}
	return sc.Err()
}

// Info is a recording file on disk.
type Info struct {
	File     string    `json:"file"` // relative to the recordings directory, with slashes
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	Game     bool      `json:"game"` // a game recording (not connections.jsonl)
}

// List returns every recording under dir, newest first.
func List(dir string) ([]Info, error) {
	var out []Info
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == dir && os.IsNotExist(err) {
				return filepath.SkipAll
			}
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".jsonl") {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		out = append(out, Info{File: rel, Size: st.Size(), Modified: st.ModTime(), Game: !strings.HasSuffix(rel, "/connections.jsonl")})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].File > out[j].File })
	return out, err
}

// SetClock replaces the clock (tests).
func (r *Recorder) SetClock(now func() time.Time) {
	r.mu.Lock()
	r.now = now
	r.mu.Unlock()
}

// Prune deletes old recordings: those last written more than keep ago
// (keep <= 0: no age limit), then the oldest ones while all of them
// together take more than maxBytes (maxBytes <= 0: no size limit). Files
// still being written (open games and today's connections.jsonl) are never
// deleted, and day directories left empty are removed. It returns what was
// deleted.
func (r *Recorder) Prune(keep time.Duration, maxBytes int64) ([]Info, error) {
	if r == nil {
		return nil, nil
	}
	r.mu.Lock()
	open := map[string]bool{}
	for _, f := range r.rooms {
		open[f.rel] = true
	}
	if r.conn != nil {
		open[r.conn.rel] = true
	}
	now := r.now()
	r.mu.Unlock()
	return prune(r.dir, now, keep, maxBytes, open)
}

func prune(dir string, now time.Time, keep time.Duration, maxBytes int64, open map[string]bool) ([]Info, error) {
	all, err := List(dir)
	if err != nil {
		return nil, err
	}
	// Oldest first: by modification time, then name.
	sort.Slice(all, func(i, j int) bool {
		if !all[i].Modified.Equal(all[j].Modified) {
			return all[i].Modified.Before(all[j].Modified)
		}
		return all[i].File < all[j].File
	})
	var total int64
	for _, in := range all {
		total += in.Size
	}
	var removed []Info
	var firstErr error
	for _, in := range all {
		tooOld := keep > 0 && now.Sub(in.Modified) > keep
		tooBig := maxBytes > 0 && total > maxBytes
		if !tooOld && !tooBig {
			continue
		}
		if open[in.File] {
			continue
		}
		if err := os.Remove(filepath.Join(dir, filepath.FromSlash(in.File))); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		total -= in.Size
		removed = append(removed, in)
	}
	// Remove day directories that are now empty.
	if ents, err := os.ReadDir(dir); err == nil {
		for _, e := range ents {
			if e.IsDir() {
				os.Remove(filepath.Join(dir, e.Name())) // fails unless empty
			}
		}
	}
	return removed, firstErr
}
