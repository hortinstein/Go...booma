package dashboard

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"bogoma/internal/analytics"
	"bogoma/internal/history"
	"bogoma/internal/recording"
)

// The Analysis pages: risk scores from the server's checks, heatmaps and
// routes on the floor plans, and a query console, all over the recorded
// games (internal/analytics).

// maxAnalysisGames bounds how many recordings (newest first) are rebuilt and
// kept in memory for analysis.
const maxAnalysisGames = 300

type historyCache struct {
	mu sync.Mutex
	m  map[string]cachedHistory
}

type cachedHistory struct {
	size int64
	mod  time.Time
	h    *history.History
}

// histories rebuilds the recorded games, newest first, reusing earlier
// rebuilds of files that haven't changed. It also returns the recordings'
// root and game file names, for reading packets.
func (d *Dashboard) histories() ([]*history.History, *os.Root, []string) {
	dir := d.sessionsDir()
	if dir == "" {
		return nil, nil, nil
	}
	d.World.Recorder.Flush()
	files, err := recording.List(dir)
	if err != nil {
		return nil, nil, nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, nil
	}
	var games []recording.Info
	for _, f := range files {
		if f.Game {
			games = append(games, f)
		}
	}
	if len(games) > maxAnalysisGames {
		games = games[:maxAnalysisGames]
	}
	d.hist.mu.Lock()
	defer d.hist.mu.Unlock()
	if d.hist.m == nil {
		d.hist.m = map[string]cachedHistory{}
	}
	keep := map[string]bool{}
	var hs []*history.History
	var names []string
	for _, f := range games {
		keep[f.File] = true
		c, ok := d.hist.m[f.File]
		if !ok || c.size != f.Size || !c.mod.Equal(f.Modified) {
			h, err := history.Load(root, f.File, d.historyData())
			if err != nil {
				h = nil
			}
			c = cachedHistory{size: f.Size, mod: f.Modified, h: h}
			d.hist.m[f.File] = c
		}
		if c.h != nil {
			hs = append(hs, c.h)
			names = append(names, f.File)
		}
	}
	for k := range d.hist.m {
		if !keep[k] {
			delete(d.hist.m, k)
		}
	}
	return hs, root, names
}

// GET /api/analysis/heatmaps?bots=1&player=&days=: every floor plan's
// activity across recorded games.
func (d *Dashboard) heatmaps(w http.ResponseWriter, r *http.Request) {
	hs, root, _ := d.histories()
	if root != nil {
		root.Close()
	}
	q := r.URL.Query()
	o := analytics.Options{Bots: q.Get("bots") == "1", Player: strings.TrimSpace(q.Get("player"))}
	if days, err := strconv.Atoi(q.Get("days")); err == nil && days > 0 {
		o.Since = time.Now().AddDate(0, 0, -days)
	}
	writeJSON(w, http.StatusOK, map[string]any{"recording": d.sessionsDir() != "", "games": len(hs),
		"layers": analytics.Layers, "maps": analytics.Heatmaps(hs, o)})
}

// querySources is what the query console and the AI questions can read.
func (d *Dashboard) querySources() (map[string]*analytics.Source, func()) {
	hs, root, names := d.histories()
	var packets *analytics.Source
	if root != nil {
		packets = analytics.PacketSource(root, names)
	}
	return analytics.Sources(hs, packets), func() {
		if root != nil {
			root.Close()
		}
	}
}

// GET /api/analysis/query?q=: run a query.
func (d *Dashboard) query(w http.ResponseWriter, r *http.Request) {
	text := r.URL.Query().Get("q")
	q, err := analytics.Parse(text)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	sources, done := d.querySources()
	defer done()
	start := time.Now()
	res, err := analytics.Run(q, sources)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error(), "query": q.String()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": q.String(), "result": res, "ms": time.Since(start).Milliseconds()})
}

// SourceDoc describes a source for the console's help and for the AI.
type SourceDoc struct {
	Name   string            `json:"name"`
	Doc    string            `json:"doc"`
	Fields []analytics.Field `json:"fields"`
}

func sourceDocs() []SourceDoc {
	s := analytics.Sources(nil, analytics.PacketSource(nil, nil))
	var out []SourceDoc
	for _, n := range []string{"events", "games", "players", "packets"} {
		out = append(out, SourceDoc{Name: n, Doc: s[n].Doc, Fields: s[n].Fields})
	}
	return out
}

// GET /api/analysis/schema: the sources and their fields.
func (d *Dashboard) querySchema(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, sourceDocs())
}

// GET /api/risk: every flagged session's risk score, highest first.
func (d *Dashboard) risk(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, d.World.Risk())
}
