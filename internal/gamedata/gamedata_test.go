package gamedata

import (
	"os"
	"path/filepath"
	"testing"
)

func touch(t *testing.T, path string, n int) {
	t.Helper()
	if err := os.WriteFile(path, make([]byte, n), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFindDisc(t *testing.T) {
	dir := t.TempDir()
	if FindDisc(dir) != "" || FindDisc(filepath.Join(dir, "missing")) != "" {
		t.Error("found a disc in an empty or missing directory")
	}
	touch(t, filepath.Join(dir, "notes.txt"), 1)
	touch(t, filepath.Join(dir, "PSO.CDI"), 1)
	if got := FindDisc(dir); got != filepath.Join(dir, "PSO.CDI") {
		t.Errorf("FindDisc = %q", got)
	}
	touch(t, filepath.Join(dir, "other.gdi"), 1)
	if got := FindDisc(dir); got != "" {
		t.Errorf("two images: FindDisc = %q, want none (ambiguous)", got)
	}
}

func TestExtractRejectsNonDisc(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "junk.cdi")
	touch(t, img, 64<<10)
	if _, err := Extract(img, filepath.Join(dir, "data"), Options{}); err == nil {
		t.Error("junk image extracted")
	}
	if _, ok := ReadStamp(filepath.Join(dir, "data")); ok {
		t.Error("stamp written for a failed extraction")
	}
}

func TestEnsureSkipsCurrentData(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "pso.cdi")
	touch(t, img, 4096)
	data := filepath.Join(dir, "data")
	os.MkdirAll(data, 0o755)
	if err := saveJSON(filepath.Join(data, "disc.json"), Stamp{Version: Version, Disc: "pso.cdi", Size: 4096}); err != nil {
		t.Fatal(err)
	}
	ran, err := Ensure(img, data, nil)
	if ran || err != nil {
		t.Fatalf("current data: ran %v err %v", ran, err)
	}
	// Another version (or another disc) is redone; this junk image fails.
	saveJSON(filepath.Join(data, "disc.json"), Stamp{Version: Version - 1, Disc: "pso.cdi", Size: 4096})
	if ran, err := Ensure(img, data, nil); ran || err == nil {
		t.Fatalf("old version: ran %v err %v, want a failed re-extraction", ran, err)
	}
	if _, err := Ensure(filepath.Join(dir, "missing.cdi"), data, nil); err == nil {
		t.Error("missing image accepted")
	}
}

// TestRealDisc extracts everything from a real disc (set BOGOMA_DISC).
func TestRealDisc(t *testing.T) {
	path := os.Getenv("BOGOMA_DISC")
	if path == "" {
		t.Skip("BOGOMA_DISC not set")
	}
	data := t.TempDir()
	var lines int
	ran, err := Ensure(path, data, func(string, ...any) { lines++ })
	if err != nil || !ran {
		t.Fatalf("ran %v err %v", ran, err)
	}
	st, ok := ReadStamp(data)
	if !ok || st.Maps != 31 || st.Models < 100 || st.Volume == "" {
		t.Fatalf("stamp %+v", st)
	}
	for _, f := range []string{"maps/01-00.svg", "maps/maps.json", "maps/sections.json", "models/PLATEX.AFS", "models/PLABDY00.NJ"} {
		if _, err := os.Stat(filepath.Join(data, f)); err != nil {
			t.Error(err)
		}
	}
	if ran, err := Ensure(path, data, nil); ran || err != nil {
		t.Errorf("second Ensure: ran %v err %v, want a no-op", ran, err)
	}
	if lines == 0 {
		t.Error("no progress logged")
	}
}
