package dashboard

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"bogoma/internal/history"
	"bogoma/internal/recording"
)

// sessionCache keeps each recording's summary until the file changes, so
// listing many recordings doesn't rebuild every one each time.
type sessionCache struct {
	mu sync.Mutex
	m  map[string]cachedSummary
}

type cachedSummary struct {
	size int64
	mod  time.Time
	sum  history.Summary
}

func (d *Dashboard) sessionsDir() string {
	if dir := d.World.Recorder.Dir(); dir != "" {
		return dir
	}
	if d.dataDir == "" {
		return ""
	}
	return d.dataDir + string(os.PathSeparator) + "sessions"
}

// sessionFile checks a file name from a request: a .jsonl path inside the
// recordings directory, opened through os.Root so it can't leave it.
func (d *Dashboard) sessionFile(r *http.Request) (*os.Root, string, error) {
	rel := r.URL.Query().Get("file")
	if rel == "" || !strings.HasSuffix(rel, ".jsonl") || path.Clean(rel) != rel || strings.HasPrefix(rel, "/") {
		return nil, "", errors.New("bad file name")
	}
	dir := d.sessionsDir()
	if dir == "" {
		return nil, "", errors.New("recording is off")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, "", err
	}
	if _, err := root.Stat(rel); err != nil {
		root.Close()
		return nil, "", err
	}
	return root, rel, nil
}

func (d *Dashboard) historyData() history.Data {
	return history.Data{Items: d.catalog.Load(), Enemies: d.bestiary.Load()}
}

// GET /api/sessions: every game recording, newest first, with a summary,
// plus the connection logs (login, menus and lobbies) by day.
func (d *Dashboard) sessionList(w http.ResponseWriter, r *http.Request) {
	dir := d.sessionsDir()
	out := map[string]any{"recording": d.World.Recorder != nil, "dir": dir, "games": []history.Summary{}, "connections": []recording.Info{}}
	if dir == "" {
		writeJSON(w, http.StatusOK, out)
		return
	}
	d.World.Recorder.Flush()
	files, err := recording.List(dir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	live := d.World.Recorder.Live()
	root, err := os.OpenRoot(dir)
	if err != nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	defer root.Close()
	var games []history.Summary
	var conns []recording.Info
	var total int64
	d.sessions.mu.Lock()
	if d.sessions.m == nil {
		d.sessions.m = map[string]cachedSummary{}
	}
	for _, f := range files {
		total += f.Size
		if !f.Game {
			conns = append(conns, f)
			continue
		}
		c, ok := d.sessions.m[f.File]
		if !ok || c.size != f.Size || !c.mod.Equal(f.Modified) {
			h, err := history.Load(root, f.File, d.historyData())
			c = cachedSummary{size: f.Size, mod: f.Modified, sum: history.Summarize(f, h)}
			if err != nil {
				c.sum.Error = err.Error()
			}
			d.sessions.m[f.File] = c
		}
		s := c.sum
		s.Info = f
		games = append(games, s)
	}
	d.sessions.mu.Unlock()
	type row struct {
		history.Summary
		Live   bool   `json:"live"`
		RoomID uint32 `json:"room_id,omitempty"`
	}
	rows := []row{}
	for _, g := range games {
		id, ok := live[g.File]
		rows = append(rows, row{Summary: g, Live: ok, RoomID: id})
	}
	out["games"], out["total_bytes"] = rows, total
	if conns != nil {
		out["connections"] = conns
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /api/sessions/view?file=: one game rebuilt from its recording.
func (d *Dashboard) sessionView(w http.ResponseWriter, r *http.Request) {
	d.World.Recorder.Flush()
	root, rel, err := d.sessionFile(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	defer root.Close()
	h, err := history.Load(root, rel, d.historyData())
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err)
		return
	}
	id, live := d.World.Recorder.Live()[rel]
	writeJSON(w, http.StatusOK, map[string]any{"history": h, "live": live, "room_id": id})
}

// GET /api/sessions/raw?file=: the recording itself (credentials are
// already masked on disk).
func (d *Dashboard) sessionRaw(w http.ResponseWriter, r *http.Request) {
	d.World.Recorder.Flush()
	root, rel, err := d.sessionFile(r)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	defer root.Close()
	f, err := root.Open(rel)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", path.Base(rel)))
	io.Copy(w, f)
}
