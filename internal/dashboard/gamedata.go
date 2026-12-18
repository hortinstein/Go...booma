package dashboard

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"bogoma/internal/bots"
	"bogoma/internal/gamedata"
	"bogoma/internal/stats"
	"bogoma/internal/world"
)

// SetStats gives the dashboard the persistent player statistics and the
// data directory holding extracted pictures (items/, enemies/).
func (d *Dashboard) SetStats(s *stats.Store, dataDir string) { d.stats, d.dataDir = s, dataDir }

// SetCatalog and SetBestiary supply the disc's item and enemy data; safe to
// call while serving.
func (d *Dashboard) SetCatalog(c *gamedata.Catalog)   { d.catalog.Store(c) }
func (d *Dashboard) SetBestiary(b *gamedata.Bestiary) { d.bestiary.Store(b) }

// SetLoot supplies the disc's drop tables (Items tab); safe while serving.
func (d *Dashboard) SetLoot(l *gamedata.Loot) { d.loot.Store(l) }

// GET /api/loot: drop tables for every difficulty and Section ID.
func (d *Dashboard) lootTables(w http.ResponseWriter, r *http.Request) {
	l := d.loot.Load()
	if l == nil {
		writeJSON(w, http.StatusOK, map[string]any{"available": false})
		return
	}
	// Enemy names by kind (the tables' enemy index), normal and Ultimate.
	names, ult := map[int]string{}, map[int]string{}
	if b := d.bestiary.Load(); b != nil {
		for k := 1; k < len(b.Names); k++ {
			if b.Names[k] != "" {
				names[k], ult[k] = b.Names[k], b.Name(k, true)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "loot": l, "enemy_names": names, "ultimate_names": ult})
}

// GET /api/items: the item catalog, with how many characters have held each.
func (d *Dashboard) itemCatalog(w http.ResponseWriter, r *http.Request) {
	c := d.catalog.Load()
	out := map[string]any{"available": c != nil, "items": []gamedata.Item{}, "holders": map[string]int{}}
	if c != nil {
		out["items"], out["boxes"] = c.Items, c.Boxes
		out["specials"], out["techniques"] = c.Specials, c.Techniques
		if c.MagFeed != nil {
			out["mag_feed"] = c.MagFeed
		}
	}
	if d.stats != nil {
		out["holders"] = d.stats.Totals().ItemHolders
	}
	writeJSON(w, http.StatusOK, out)
}

// explainItem decodes 20 item bytes (?hex=) field by field, naming the item
// from the disc's tables when they were extracted.
func (d *Dashboard) explainItem(w http.ResponseWriter, r *http.Request) {
	b, err := gamedata.ParseItemHex(r.URL.Query().Get("hex"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, d.catalog.Load().Explain(b))
}

// buildItem makes an item from a catalog code and its rolls without saving
// it (the item workshop's preview): POST /api/items/build {BuildSpec}.
func (d *Dashboard) buildItem(w http.ResponseWriter, r *http.Request) {
	var spec gamedata.BuildSpec
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&spec); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	cat := d.catalog.Load()
	b, err := cat.Build(spec)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var raw [gamedata.ItemSize]byte
	copy(raw[:], b.Data1[:])
	copy(raw[16:], b.Data2[:])
	writeJSON(w, http.StatusOK, map[string]any{"built": b, "breakdown": cat.Explain(raw), "taggable": bots.Taggable(b.Data1)})
}

// dropLog lists the items that recently appeared on floors, newest first.
func (d *Dashboard) dropLog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"available": d.catalog.Load() != nil, "drops": d.World.RecentDrops()})
}

// lootReport serves the drop-table report extraction writes (every
// difficulty and Section ID as a page, or as CSV). Data extracted before
// the report existed gets one written on first ask.
func (d *Dashboard) lootReport(w http.ResponseWriter, r *http.Request) {
	if d.loot.Load() == nil || d.dataDir == "" {
		http.Error(w, "No drop tables: start the server with -disc path/to/your/pso.cdi to extract them from your disc.", http.StatusNotFound)
		return
	}
	name := filepath.Base(r.URL.Path)
	path := filepath.Join(d.dataDir, "items", name)
	if _, err := os.Stat(path); err != nil {
		if err := gamedata.WriteLootReport(d.dataDir); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if name == gamedata.LootReportCSV {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	} else {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(b)
}

// EnemyEntry is one bestiary row.
type EnemyEntry struct {
	Kind        int      `json:"kind"`
	Name        string   `json:"name"`
	Ultimate    string   `json:"ultimate_name"`
	Image       string   `json:"image,omitempty"`
	Areas       []string `json:"areas"`
	Kills       int      `json:"kills"`
	Encountered int      `json:"encountered"`
	// Stats are HP, ATP… on Normal, Hard, Very Hard and Ultimate (from the
	// disc's battle parameters; nil before game data version 6).
	Stats *[4]gamedata.EnemyStats `json:"stats,omitempty"`
}

// GET /api/enemies: every enemy kind on the disc's maps, with kill counts
// across all characters.
func (d *Dashboard) enemyList(w http.ResponseWriter, r *http.Request) {
	b := d.bestiary.Load()
	out := map[string]any{"available": b != nil, "enemies": []EnemyEntry{}}
	if b == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	var t stats.Totals
	if d.stats != nil {
		t = d.stats.Totals()
	}
	es, _ := gamedata.LoadEnemyStats(d.dataDir)
	var list []EnemyEntry
	for k := 1; k < len(b.Names); k++ {
		if len(b.Areas[k]) == 0 && b.Images[k] == "" {
			continue // not placed on any map and nothing to show
		}
		e := EnemyEntry{Kind: k, Name: b.Names[k], Ultimate: b.Name(k, true), Image: b.Images[k], Areas: b.Areas[k]}
		if e.Areas == nil {
			e.Areas = []string{}
		}
		if es != nil {
			if s, ok := es.Stats[k]; ok {
				e.Stats = &s
			}
		}
		e.Kills = t.Kills[e.Name] + t.Kills[e.Ultimate]
		e.Encountered = t.Encountered[e.Name] + t.Encountered[e.Ultimate]
		if e.Ultimate == e.Name {
			e.Kills, e.Encountered = t.Kills[e.Name], t.Encountered[e.Name]
		}
		list = append(list, e)
	}
	out["enemies"] = list
	writeJSON(w, http.StatusOK, out)
}

// GET /api/stats: every character's profile (without inventories).
func (d *Dashboard) statsList(w http.ResponseWriter, r *http.Request) {
	if d.stats == nil {
		writeJSON(w, http.StatusOK, []stats.Profile{})
		return
	}
	ps := d.stats.Profiles()
	for i := range ps {
		ps[i].Inventory = nil
	}
	writeJSON(w, http.StatusOK, ps)
}

// GET /api/stats/{gc}?log=N: one profile with its last N log events.
func (d *Dashboard) statsDetail(w http.ResponseWriter, r *http.Request) {
	gc, err := strconv.ParseUint(r.PathValue("gc"), 10, 32)
	if err != nil || d.stats == nil {
		writeErr(w, http.StatusNotFound, fmt.Errorf("no such character"))
		return
	}
	p, ok := d.stats.Profile(uint32(gc))
	if !ok {
		writeErr(w, http.StatusNotFound, fmt.Errorf("no stats for guild card %d", gc))
		return
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("log"))
	if n <= 0 || n > 5000 {
		n = 200
	}
	log, err := d.stats.Log(uint32(gc), n)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	type kv struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	kills := []kv{}
	for k, v := range p.Kills {
		kills = append(kills, kv{k, v})
	}
	sort.Slice(kills, func(i, j int) bool {
		return kills[i].Count > kills[j].Count || kills[i].Count == kills[j].Count && kills[i].Name < kills[j].Name
	})
	writeJSON(w, http.StatusOK, map[string]any{"profile": p, "log": log, "kills": kills})
}

// GET /gamedata/{dir}/{file}: an extracted picture (items/ or enemies/).
func (d *Dashboard) gameImage(w http.ResponseWriter, r *http.Request) {
	dir, name := r.PathValue("dir"), r.PathValue("file")
	if (dir != "items" && dir != "enemies" && dir != "ui") || d.dataDir == "" || filepath.Ext(name) != ".png" {
		http.NotFound(w, r)
		return
	}
	if _, ok := imageName(name); !ok {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(filepath.Join(d.dataDir, dir))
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
	b, err := io.ReadAll(io.LimitReader(f, 4<<20))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "max-age=3600")
	w.Write(b)
}

// discFile serves a JSON file extracted from the disc, or {"available":
// false} when this data directory has none (an older extraction, or no disc).
func (d *Dashboard) discFile(load func(string) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if d.dataDir == "" {
			writeJSON(w, http.StatusOK, map[string]any{"available": false})
			return
		}
		v, err := load(d.dataDir)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"available": false})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"available": true, "data": v})
	}
}

// GET /api/checks: reports the server's checks flagged (world/checks.go).
func (d *Dashboard) checks(w http.ResponseWriter, r *http.Request) {
	flags := d.World.Flags()
	if flags == nil {
		flags = []world.Flag{}
	}
	writeJSON(w, http.StatusOK, flags)
}
