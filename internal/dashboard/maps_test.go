package dashboard

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"bogoma/internal/config"
	"bogoma/internal/quest"
	"bogoma/internal/world"
)

func TestMapsCalibrationAndImages(t *testing.T) {
	dir := t.TempDir()
	maps := filepath.Join(dir, "maps")
	cat, _ := quest.NewCatalog(t.TempDir())
	d := New(config.NewMemory(config.Default()), world.New(8), cat)
	d.SetMapsDir(maps)
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)

	put := func(floor string, body any) int {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/maps/"+floor, bytes.NewReader(b))
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	get := func(path string) (int, []byte, string) {
		r, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, b, r.Header.Get("Content-Type")
	}

	// Missing directory: empty list, not an error.
	var list struct {
		Images []string          `json:"images"`
		Fits   map[string]MapFit `json:"fits"`
	}
	getJSON(t, srv.URL+"/api/maps", &list)
	if len(list.Images) != 0 || len(list.Fits) != 0 {
		t.Fatalf("empty dir: %+v", list)
	}

	os.MkdirAll(maps, 0o755)
	png := []byte("\x89PNG\r\n\x1a\nfake")
	os.WriteFile(filepath.Join(maps, "forest1.png"), png, 0o644)
	os.WriteFile(filepath.Join(maps, "notes.txt"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "secret.png"), []byte("outside"), 0o644)

	getJSON(t, srv.URL+"/api/maps", &list)
	if len(list.Images) != 1 || list.Images[0] != "forest1.png" {
		t.Fatalf("images %v", list.Images)
	}
	if code, body, ct := get("/maps/forest1.png"); code != 200 || !bytes.Equal(body, png) || ct != "image/png" {
		t.Fatalf("image: %d %q %s", code, body, ct)
	}
	for _, bad := range []string{"/maps/notes.txt", "/maps/..%2Fsecret.png", "/maps/%2E%2E%2Fsecret.png", "/maps/missing.png"} {
		if code, body, _ := get(bad); code != 404 || bytes.Contains(body, []byte("outside")) {
			t.Errorf("%s: %d %q", bad, code, body)
		}
	}

	if c := put("1", MapFit{Image: "../secret.png", Scale: 1}); c != 400 {
		t.Errorf("traversal image accepted: %d", c)
	}
	if c := put("1", MapFit{Image: "forest1.png", Scale: 0}); c != 400 {
		t.Errorf("zero scale accepted: %d", c)
	}
	if c := put("zz", MapFit{Image: "forest1.png", Scale: 1}); c != 400 {
		t.Errorf("bad floor accepted: %d", c)
	}
	if c := put("3-2", MapFit{Image: "forest1.png", X: -300, Z: -200, Scale: 0.75, Rotate: -90, Opacity: 2, Source: "disc"}); c != 200 {
		t.Fatalf("save: %d", c)
	}
	getJSON(t, srv.URL+"/api/maps", &list)
	f := list.Fits["03-02"]
	if f.Source != "" {
		t.Errorf("hand calibration kept source %q", f.Source)
	}
	if f.Image != "forest1.png" || f.X != -300 || f.Scale != 0.75 || f.Rotate != 270 || f.Opacity != 1 {
		t.Fatalf("saved fit %+v", f)
	}
	if c := put("03-02", MapFit{}); c != 200 {
		t.Fatalf("remove: %d", c)
	}
	list.Fits = nil
	getJSON(t, srv.URL+"/api/maps", &list)
	if len(list.Fits) != 0 {
		t.Fatalf("not removed: %+v", list.Fits)
	}
}
