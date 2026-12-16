package recording

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bogoma/internal/protocol"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newRecorder(t *testing.T) (*Recorder, *clock) {
	t.Helper()
	r, err := Open(t.TempDir(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	clk := &clock{t: time.Date(2026, 12, 11, 14, 30, 5, 0, time.UTC)}
	r.SetClock(clk.now)
	return r, clk
}

func readAll(t *testing.T, dir, rel string) []Line {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var out []Line
	if err := Read(root, rel, func(l Line) error { out = append(out, l); return nil }); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestGameRecordingRoundTrip(t *testing.T) {
	r, _ := newRecorder(t)
	r.OpenRoom(Room{ID: 7, Name: "Duo / Forest!", Difficulty: 1})
	rel := r.RoomFile(7)
	if rel != "2026-12-11/143005-7-DuoForest.jsonl" {
		t.Fatalf("file %q", rel)
	}
	if got := r.Live(); got[rel] != 7 {
		t.Fatalf("live %v", got)
	}
	r.Event(7, "join", &Player{Session: 3, Slot: 0, Name: "Nova"}, "")
	hit := protocol.Packet{Command: protocol.CmdGameCommand, Payload: protocol.BuildEnemyHit(4, 30, false)}
	r.Packet(7, 3, protocol.ClientToServer, hit)
	r.Packet(0, 3, protocol.ServerToClient, protocol.Packet{Command: 0x1A, Payload: []byte("hi\x00\x00")})
	r.CloseRoom(7)
	if r.RoomFile(7) != "" {
		t.Fatal("room still open after CloseRoom")
	}
	r.Flush()

	lines := readAll(t, r.Dir(), rel)
	if len(lines) != 4 || lines[0].Event != "open" || lines[1].Event != "join" || lines[3].Event != "close" {
		t.Fatalf("lines %+v", lines)
	}
	if lines[0].Room.Version != Version || lines[0].Room.Name != "Duo / Forest!" {
		t.Fatalf("open line %+v", lines[0].Room)
	}
	p, ok := lines[2].Packet()
	if !ok || lines[2].Dir != "C" || lines[2].S != 3 || p.Command != protocol.CmdGameCommand {
		t.Fatalf("packet line %+v", lines[2])
	}
	if h, ok := protocol.SplitSubcommands(p.Payload)[0].EnemyHit(); !ok || h.EnemyIndex != 4 || h.TotalDamage != 30 {
		t.Fatalf("packet decoded to %+v", h)
	}
	// Packets outside games go to the day's connections file.
	conn := readAll(t, r.Dir(), "2026-12-11/connections.jsonl")
	if len(conn) != 2 || conn[0].Event != "start" || conn[1].Dir != "S" {
		t.Fatalf("connections %+v", conn)
	}
}

func TestReadSkipsTornLine(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "g.jsonl"), []byte(`{"t":1,"ev":"open"}`+"\n"+`{"t":2,"s":1,"d":"C","p":"60`), 0o644)
	if lines := readAll(t, dir, "g.jsonl"); len(lines) != 1 {
		t.Fatalf("lines %+v", lines)
	}
}

func TestNilRecorderIsSafe(t *testing.T) {
	var r *Recorder
	r.OpenRoom(Room{ID: 1})
	r.Packet(1, 1, protocol.ClientToServer, protocol.Packet{})
	r.Event(1, "join", nil, "")
	r.CloseRoom(1)
	r.Flush()
	r.Close()
	if r.Dir() != "" || r.RoomFile(1) != "" || len(r.Live()) != 0 {
		t.Fatal("nil recorder reported state")
	}
	if removed, err := r.Prune(time.Hour, 1); removed != nil || err != nil {
		t.Fatal("nil recorder pruned")
	}
}

func writeAged(t *testing.T, dir, rel string, size int, mod time.Time) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Repeat("x", size)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func names(in []Info) []string {
	var out []string
	for _, i := range in {
		out = append(out, i.File)
	}
	return out
}

func TestPruneByAge(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	writeAged(t, dir, "2026-10-01/100000-1-old.jsonl", 10, now.AddDate(0, 0, -71))
	writeAged(t, dir, "2026-10-01/connections.jsonl", 10, now.AddDate(0, 0, -71))
	writeAged(t, dir, "2026-12-10/100000-2-new.jsonl", 10, now.AddDate(0, 0, -1))
	removed, err := prune(dir, now, 30*24*time.Hour, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 2 {
		t.Fatalf("removed %v", names(removed))
	}
	if _, err := os.Stat(filepath.Join(dir, "2026-10-01")); !os.IsNotExist(err) {
		t.Fatal("empty day directory left behind")
	}
	left, _ := List(dir)
	if len(left) != 1 || left[0].File != "2026-12-10/100000-2-new.jsonl" {
		t.Fatalf("left %v", names(left))
	}
}

func TestPruneBySizeKeepsOpenFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	writeAged(t, dir, "2026-12-08/a.jsonl", 400, now.Add(-72*time.Hour)) // oldest, but still open
	writeAged(t, dir, "2026-12-09/b.jsonl", 400, now.Add(-48*time.Hour))
	writeAged(t, dir, "2026-12-10/c.jsonl", 400, now.Add(-24*time.Hour))
	writeAged(t, dir, "2026-12-11/d.jsonl", 400, now)
	removed, err := prune(dir, now, 0, 1000, map[string]bool{"2026-12-08/a.jsonl": true})
	if err != nil {
		t.Fatal(err)
	}
	// 1600 bytes, limit 1000, a is open: b and c go, a and d stay (800).
	if got := strings.Join(names(removed), ","); got != "2026-12-09/b.jsonl,2026-12-10/c.jsonl" {
		t.Fatalf("removed %s", got)
	}
}

func TestRecorderPruneSparesLiveGame(t *testing.T) {
	r, clk := newRecorder(t)
	r.OpenRoom(Room{ID: 9, Name: "live"})
	r.Packet(0, 1, protocol.ClientToServer, protocol.Packet{Command: 0x93})
	r.Flush()
	clk.t = clk.t.AddDate(0, 0, 90) // everything looks ancient
	removed, err := r.Prune(24*time.Hour, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 0 {
		t.Fatalf("pruned open files: %v", names(removed))
	}
}
