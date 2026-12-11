package dashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"bogoma/internal/mapgeo"
)

// Map backgrounds for the match view.
//
// BoGoma ships no map artwork: area maps come from the game, so they live in
// the git-ignored data/maps/. cmd/extract renders them from the operator's
// own disc with exact fits; any other image can be lined up by hand in the
// match view's calibrate mode. Fits are saved in data/maps/maps.json keyed
// by area and layout ("03-02" = Cave 1 layout 2, see mapgeo.Key), because
// each game picks its layouts (64 command). Plain floor-number keys from
// older files still load.

// MapFit is mapgeo.Fit: where a map image sits in world coordinates.
type MapFit = mapgeo.Fit

type mapStore struct {
	mu  sync.Mutex
	dir string
}

var mapImageExt = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif", ".svg": "image/svg+xml"}

// imageName accepts a bare file name with an image extension: no paths.
func imageName(name string) (string, bool) {
	if name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\`) {
		return "", false
	}
	ct, ok := mapImageExt[strings.ToLower(filepath.Ext(name))]
	return ct, ok
}

func (m *mapStore) load() (map[string]MapFit, error) {
	fits := map[string]MapFit{}
	b, err := os.ReadFile(filepath.Join(m.dir, "maps.json"))
	if errors.Is(err, os.ErrNotExist) {
		return fits, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &fits); err != nil {
		return nil, fmt.Errorf("maps.json: %w", err)
	}
	return fits, nil
}

func (m *mapStore) images() []string {
	ents, _ := os.ReadDir(m.dir)
	var out []string
	for _, e := range ents {
		if _, ok := imageName(e.Name()); ok && e.Type().IsRegular() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// GET /api/maps: the directory, its images and the saved fits.
func (d *Dashboard) listMaps(w http.ResponseWriter, r *http.Request) {
	if d.maps.dir == "" {
		writeJSON(w, http.StatusOK, map[string]any{"dir": "", "images": []string{}, "fits": map[string]MapFit{}})
		return
	}
	d.maps.mu.Lock()
	fits, err := d.maps.load()
	d.maps.mu.Unlock()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	imgs := d.maps.images()
	if imgs == nil {
		imgs = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"dir": d.maps.dir, "images": imgs, "fits": fits})
}

// PUT /api/maps/{key}: save one area layout's fit ("03-02"); an empty image
// removes it.
func (d *Dashboard) putMap(w http.ResponseWriter, r *http.Request) {
	if d.maps.dir == "" {
		writeErr(w, http.StatusNotFound, fmt.Errorf("no map directory configured"))
		return
	}
	key, ok := mapKey(r.PathValue("key"))
	if !ok {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("map key must be area-layout like 03-02"))
		return
	}
	var fit MapFit
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&fit); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if fit.Image != "" {
		if _, ok := imageName(fit.Image); !ok {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("image must be a file name in %s", d.maps.dir))
			return
		}
		for _, v := range []float64{fit.X, fit.Z, fit.Scale, fit.Opacity} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				writeErr(w, http.StatusBadRequest, fmt.Errorf("numbers must be finite"))
				return
			}
		}
		if fit.Scale <= 0 || fit.Rotate%90 != 0 {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("scale must be > 0 and rotate a multiple of 90"))
			return
		}
		fit.Rotate = ((fit.Rotate % 360) + 360) % 360
		fit.Opacity = math.Min(math.Max(fit.Opacity, 0.05), 1)
	}
	d.maps.mu.Lock()
	defer d.maps.mu.Unlock()
	fits, err := d.maps.load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	fit.Source = "" // a hand calibration: cmd/extract won't overwrite it
	if fit.Image == "" {
		delete(fits, key)
	} else {
		fits[key] = fit
	}
	b, _ := json.MarshalIndent(fits, "", "  ")
	if err := os.MkdirAll(d.maps.dir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	tmp := filepath.Join(d.maps.dir, ".maps.json.tmp")
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := os.Rename(tmp, filepath.Join(d.maps.dir, "maps.json")); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, fits)
}

// GET /maps/{file}: one image from the map directory.
func (d *Dashboard) mapImage(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	ct, ok := imageName(name)
	if !ok || d.maps.dir == "" {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(d.maps.dir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if ct == "image/svg+xml" {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	}
	http.ServeContent(w, r, name, st.ModTime(), f)
}

// mapKey normalises "3-2" / "03-02" to "03-02"; a plain floor number is
// accepted as layout 0 of that area.
func mapKey(k string) (string, bool) {
	a, l, found := strings.Cut(k, "-")
	if !found {
		l = "0"
	}
	area, err1 := strconv.ParseUint(a, 16, 8)
	layout, err2 := strconv.ParseUint(l, 16, 8)
	if err1 != nil || err2 != nil {
		return "", false
	}
	return mapgeo.Key(int(area), int(layout)), true
}
