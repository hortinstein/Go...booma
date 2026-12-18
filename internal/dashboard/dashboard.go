// Package dashboard serves the live introspection web UI on :8080.
//
// The UI is a single embedded HTML page (no build step, no JS framework). It
// receives live data over Server-Sent Events from /api/events:
//
//	event: snapshot   every 2s, the whole world.Snapshot (players, rooms, telemetry)
//	event: chat|combat|guildcard|room|session|log|quest|config|dns|narration
//	                  individual world.Broker events as they happen
//
// Packets have their own stream, /api/packets/stream, opened only while the
// Packets or Network tab is showing: decoding and sending every packet costs
// more than everything else together, so nothing is published when nobody
// is looking.
//
// and edits configuration and quests through small JSON endpoints.
package dashboard

import (
	"bogoma/internal/avatar"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bogoma/internal/config"
	"bogoma/internal/gamedata"
	"bogoma/internal/obs"
	"bogoma/internal/protocol"
	"bogoma/internal/quest"
	"bogoma/internal/server"
	"bogoma/internal/stats"
	"bogoma/internal/world"
)

//go:embed static
var static embed.FS

// Dashboard is the HTTP handler.
type Dashboard struct {
	Config   *config.Store
	World    *world.World
	Quests   *quest.Catalog
	sessions sessionCache // summaries of recordings, see sessions.go
	hist     historyCache // rebuilt recordings for analysis, see analytics.go
	mux      *http.ServeMux
	page     *template.Template

	logMu   sync.Mutex
	logTail []world.Event // recent log lines, replayed to new SSE clients

	maps    mapStore                   // match view backgrounds (maps.go)
	avatars atomic.Pointer[avatar.Set] // character renders (avatars.go); nil without disc models

	stats    *stats.Store                      // persistent player statistics (gamedata.go)
	dataDir  string                            // extracted pictures live in dataDir/items, dataDir/enemies
	catalog  atomic.Pointer[gamedata.Catalog]  // item names and pictures; nil without disc data
	bestiary atomic.Pointer[gamedata.Bestiary] // enemy names and pictures; nil without disc data
	loot     atomic.Pointer[gamedata.Loot]     // drop tables; nil without disc data

	screen screen // Watch tab: emulator video and narration (screen.go)

	bots *server.Bots // Bots tab (bots.go); nil: not enabled

	prober *obs.Prober // synthetic login probe (obs.go); nil: not running
}

// SetMapsDir sets the directory holding map images and maps.json.
func (d *Dashboard) SetMapsDir(dir string) { d.maps.dir = dir }

const logTailSize = 100

// keepLogs records recent log lines so a freshly opened dashboard is not empty.
func (d *Dashboard) keepLogs() {
	ch, _ := d.World.Broker.Subscribe(256)
	for ev := range ch {
		if ev.Type != world.EvLog {
			continue
		}
		d.logMu.Lock()
		d.logTail = append(d.logTail, ev)
		if len(d.logTail) > logTailSize {
			d.logTail = d.logTail[len(d.logTail)-logTailSize:]
		}
		d.logMu.Unlock()
	}
}

// New builds the handler.
func New(cfg *config.Store, w *world.World, q *quest.Catalog) *Dashboard {
	d := &Dashboard{Config: cfg, World: w, Quests: q, mux: http.NewServeMux()}
	d.page = template.Must(template.ParseFS(static, "static/index.html"))
	d.mux.HandleFunc("GET /{$}", d.index)
	d.mux.Handle("GET /static/", http.FileServerFS(static)) // packets.js, network.js
	d.mux.HandleFunc("GET /api/snapshot", d.snapshot)
	d.mux.HandleFunc("GET /api/overview", d.overview)
	d.mux.HandleFunc("GET /api/events", d.events)
	d.mux.HandleFunc("GET /api/config", d.getConfig)
	d.mux.HandleFunc("PUT /api/config", d.putConfig)
	d.mux.HandleFunc("GET /api/quests", d.listQuests)
	d.mux.HandleFunc("POST /api/quests/import", d.importQuest)
	d.mux.HandleFunc("GET /api/quests/{id}", d.getQuest)
	d.mux.HandleFunc("PUT /api/quests/{id}", d.putQuest)
	d.mux.HandleFunc("POST /api/quests/{id}/reset", d.resetQuest)
	d.mux.HandleFunc("GET /api/quests/{id}/{file}", d.downloadQuest)
	d.mux.HandleFunc("GET /api/packets", d.getPackets)
	d.mux.HandleFunc("GET /api/packets/stream", d.packetStream)
	d.mux.HandleFunc("GET /api/rooms/{id}", d.roomDetail)
	d.mux.HandleFunc("GET /api/rooms/{id}/timeline", d.roomTimeline)
	d.mux.HandleFunc("GET /api/players/{session}", d.playerDetail)
	d.mux.HandleFunc("GET /api/avatar/{session}", d.avatarImage)
	d.mux.HandleFunc("GET /api/avatar/preview", d.avatarPreview)
	d.mux.HandleFunc("GET /api/maps", d.listMaps)
	d.mux.HandleFunc("PUT /api/maps/{key}", d.putMap)
	d.mux.HandleFunc("GET /maps/{file}", d.mapImage)
	d.mux.HandleFunc("POST /api/packets", d.setPackets)
	d.mux.HandleFunc("GET /api/meta", d.meta)
	d.mux.HandleFunc("GET /api/disc", d.discStatus)
	d.mux.HandleFunc("GET /api/items", d.itemCatalog)
	d.mux.HandleFunc("GET /api/items/explain", d.explainItem)
	d.mux.HandleFunc("POST /api/items/build", d.buildItem)
	d.mux.HandleFunc("GET /api/drops", d.dropLog)
	d.mux.HandleFunc("GET /api/enemies", d.enemyList)
	d.mux.HandleFunc("GET /api/checks", d.checks)
	d.mux.HandleFunc("GET /api/risk", d.risk)
	d.mux.HandleFunc("GET /api/analysis/heatmaps", d.heatmaps)
	d.mux.HandleFunc("GET /api/analysis/query", d.query)
	d.mux.HandleFunc("GET /api/analysis/schema", d.querySchema)
	d.mux.HandleFunc("GET /api/disc/text", d.discFile(func(dir string) (any, error) { return gamedata.LoadGameText(dir) }))
	d.mux.HandleFunc("GET /api/disc/quests", d.discFile(func(dir string) (any, error) { return gamedata.LoadDiscQuests(dir) }))
	d.mux.HandleFunc("GET /api/disc/ui", d.discFile(func(dir string) (any, error) { return gamedata.LoadUI(dir) }))
	d.mux.HandleFunc("GET /api/loot", d.lootTables)
	d.mux.HandleFunc("GET /api/loot/observed", d.observedDrops)
	d.mux.HandleFunc("GET /api/stats", d.statsList)
	d.mux.HandleFunc("GET /api/stats/{gc}", d.statsDetail)
	d.mux.HandleFunc("GET /gamedata/{dir}/{file}", d.gameImage)
	d.mux.HandleFunc("GET /gamedata/items/"+gamedata.LootReportHTML, d.lootReport)
	d.mux.HandleFunc("GET /gamedata/items/"+gamedata.LootReportCSV, d.lootReport)
	d.mux.HandleFunc("GET /api/sessions", d.sessionList)
	d.mux.HandleFunc("GET /api/sessions/view", d.sessionView)
	d.mux.HandleFunc("GET /api/sessions/raw", d.sessionRaw)
	d.mux.HandleFunc("GET /api/screen", d.screenStream)
	d.mux.HandleFunc("GET /api/screen.jpg", d.screenFrame)
	d.mux.HandleFunc("GET /api/screen/status", d.screenStatus)
	d.mux.HandleFunc("GET /api/narration", d.listNarration)
	d.mux.HandleFunc("POST /api/narration", d.addNarration)
	d.mux.HandleFunc("GET /api/logs", func(w http.ResponseWriter, r *http.Request) {
		d.logMu.Lock()
		defer d.logMu.Unlock()
		writeJSON(w, http.StatusOK, append([]world.Event{}, d.logTail...))
	})
	d.routeBots()
	d.routeObs()
	d.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok\n") })
	cfg.Subscribe(func(c config.Config) { w.Broker.Publish(world.EvConfig, c) })
	go d.keepLogs()
	return d
}

func (d *Dashboard) ServeHTTP(w http.ResponseWriter, r *http.Request) { d.mux.ServeHTTP(w, r) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func (d *Dashboard) index(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	cfg := d.Config.Get()
	if err := d.page.Execute(w, map[string]any{"ServerName": cfg.ServerName}); err != nil {
		log.Printf("dashboard: %v", err)
	}
}

func (d *Dashboard) snapshot(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, d.World.Snapshot())
}

// events streams Server-Sent Events. Each message is
//
//	event: <type>\ndata: <json>\n\n
func (d *Dashboard) events(w http.ResponseWriter, r *http.Request) {
	send, ok := sse(w)
	if !ok {
		return
	}
	ch, unsub := d.World.Broker.Subscribe(256)
	defer unsub()
	if !send("snapshot", d.World.Snapshot()) {
		return
	}
	d.logMu.Lock()
	backlog := append([]world.Event(nil), d.logTail...)
	d.logMu.Unlock()
	for _, ev := range backlog {
		if !send(ev.Type, ev) {
			return
		}
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			if !send("snapshot", d.World.Snapshot()) {
				return
			}
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if ev.Type == world.EvPacket {
				continue // see packetStream
			}
			if !send(ev.Type, ev) {
				return
			}
		}
	}
}

// sse prepares w for Server-Sent Events and returns a sender.
func sse(w http.ResponseWriter) (func(typ string, v any) bool, bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return nil, false
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	return func(typ string, v any) bool {
		data, err := json.Marshal(v)
		if err != nil {
			return true
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typ, data); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}, true
}

// packetStream is the live packet feed behind the Packets and Network tabs:
//
//	event: backlog  the most recent world.PacketRecords (?n=, default 300), oldest first
//	event: packets  the records captured since the last event, oldest first
//
// Live packets are batched every 100 ms so a busy game doesn't turn into
// thousands of tiny writes.
func (d *Dashboard) packetStream(w http.ResponseWriter, r *http.Request) {
	send, ok := sse(w)
	if !ok {
		return
	}
	ch, unsub := d.World.Broker.Subscribe(4096)
	defer unsub()
	unwatch := d.World.Packets.Watch()
	defer unwatch()
	n, _ := strconv.Atoi(r.URL.Query().Get("n"))
	if n <= 0 {
		n = 300
	}
	if !send("backlog", d.World.Packets.Recent(n)) {
		return
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	var batch []world.PacketRecord
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if rec, isPkt := ev.Data.(world.PacketRecord); isPkt && ev.Type == world.EvPacket {
				batch = append(batch, rec)
			}
		case <-tick.C:
			if len(batch) == 0 {
				continue
			}
			if !send("packets", batch) {
				return
			}
			batch = batch[:0]
		case <-keepalive.C:
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
	}
}

func (d *Dashboard) getConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, d.Config.Get())
}

func (d *Dashboard) putConfig(w http.ResponseWriter, r *http.Request) {
	var next config.Config
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&next); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	cfg, err := d.Config.Update(func(c *config.Config) error { *c = next; return nil })
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	d.World.Broker.Publish(world.EvLog, "dashboard: configuration updated")
	writeJSON(w, http.StatusOK, cfg)
}

// QuestSummary is the quest list row.
type QuestSummary struct {
	ID       string `json:"id"`
	Number   uint16 `json:"number"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Source   string `json:"source"`
	Enemies  int    `json:"enemies"`
	Enabled  bool   `json:"enabled"`
	Offered  bool   `json:"offered"` // has an entry in config
}

func (d *Dashboard) listQuests(w http.ResponseWriter, r *http.Request) {
	cfg := d.Config.Get()
	var out []QuestSummary
	for _, q := range d.Quests.List() {
		s := QuestSummary{ID: q.ID, Number: q.Number, Name: q.Name, Category: q.Category, Source: q.Source, Enemies: q.EnemyCount()}
		if o, ok := cfg.QuestOffer(q.ID); ok {
			s.Enabled, s.Offered = o.Enabled, true
			if o.Category != "" {
				s.Category = o.Category
			}
		} else {
			s.Enabled = q.Source == "builtin" || q.Source == "edited"
		}
		out = append(out, s)
	}
	writeJSON(w, http.StatusOK, out)
}

func (d *Dashboard) getQuest(w http.ResponseWriter, r *http.Request) {
	q, ok := d.Quests.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, fmt.Errorf("no such quest"))
		return
	}
	writeJSON(w, http.StatusOK, q)
}

func (d *Dashboard) putQuest(w http.ResponseWriter, r *http.Request) {
	var q quest.Quest
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&q); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	q.ID = r.PathValue("id")
	f, err := d.Quests.Save(&q)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	d.World.Broker.Publish(world.EvQuest, map[string]any{"action": "saved", "quest": q.ID})
	d.World.Broker.Publish(world.EvLog, fmt.Sprintf("dashboard: saved quest %q (bin %d bytes, dat %d bytes PRS)", q.Name, len(f.Bin), len(f.Dat)))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bin_size": len(f.Bin), "dat_size": len(f.Dat),
		"bin_plain": len(f.BinPlain), "dat_plain": len(f.DatPlain)})
}

func (d *Dashboard) resetQuest(w http.ResponseWriter, r *http.Request) {
	if err := d.Quests.Reset(r.PathValue("id")); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (d *Dashboard) downloadQuest(w http.ResponseWriter, r *http.Request) {
	id, file := r.PathValue("id"), r.PathValue("file")
	f, err := d.Quests.Files(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var data []byte
	switch file {
	case "bin":
		data = f.Bin
	case "dat":
		data = f.Dat
	case "qst":
		q, _ := d.Quests.Get(id)
		data = quest.EncodeQST(q.Name, map[string][]byte{q.BinFilename(): f.Bin, q.DatFilename(): f.Dat})
	default:
		writeErr(w, http.StatusNotFound, fmt.Errorf("file must be bin, dat or qst"))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", id+"."+file))
	w.Write(data)
}

// importQuest accepts a multipart form with either a "qst" file or "bin"
// and "dat" files.
func (d *Dashboard) importQuest(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	read := func(field string) ([]byte, string, error) {
		f, h, err := r.FormFile(field)
		if err != nil {
			return nil, "", fmt.Errorf("missing %s file", field)
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 4<<20))
		return b, h.Filename, err
	}
	idFrom := func(name, ext string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
				return r
			}
			return '-'
		}, strings.TrimSuffix(strings.ToLower(name), ext))
	}
	var q *quest.Quest
	if len(r.MultipartForm.File["qst"]) > 0 {
		data, name, err := read("qst")
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		q, err = quest.ImportQST(idFrom(name, ".qst"), data)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	} else {
		bin, name, err := read("bin")
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		dat, _, err := read("dat")
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		q, err = quest.Import(idFrom(name, ".bin"), bin, dat)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	if _, err := d.Quests.Save(q); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	d.Config.Update(func(c *config.Config) error {
		if _, ok := c.QuestOffer(q.ID); !ok {
			c.Quests = append(c.Quests, config.QuestOffer{ID: q.ID, Enabled: true, Category: "Imported"})
		}
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": q.ID, "name": q.Name})
}

func (d *Dashboard) getPackets(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.URL.Query().Get("n"))
	if n <= 0 {
		n = 200
	}
	writeJSON(w, http.StatusOK, d.World.Packets.Recent(n))
}

func (d *Dashboard) setPackets(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled *bool `json:"enabled"`
		Stream  *bool `json:"stream"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Enabled != nil {
		d.World.Packets.SetEnabled(*req.Enabled)
	}
	if req.Stream != nil {
		d.World.Packets.SetStreaming(*req.Stream)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": d.World.Packets.Enabled(), "stream": d.World.Packets.Streaming()})
}

// meta gives the UI static lookup tables.
// discStatus says which parts of the disc's data are loaded, so the page can
// explain what extracting them would add.
func (d *Dashboard) discStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{
		"items":   d.catalog.Load() != nil,
		"enemies": d.bestiary.Load() != nil,
		"loot":    d.loot.Load() != nil,
		"avatars": d.avatars.Load() != nil,
		"stats":   d.hasDiscFile("enemies", "stats.json"),
		"story":   d.hasDiscFile("text", "offline_quests.json"),
	})
}

// hasDiscFile reports whether the extraction wrote dataDir/dir/name.
func (d *Dashboard) hasDiscFile(dir, name string) bool {
	if d.dataDir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(d.dataDir, dir, name))
	return err == nil
}

func (d *Dashboard) meta(w http.ResponseWriter, r *http.Request) {
	type kv struct {
		ID   uint16 `json:"id"`
		Name string `json:"name"`
	}
	var enemies, objects []kv
	for id, n := range quest.EnemyNames {
		enemies = append(enemies, kv{id, n})
	}
	for id, n := range quest.ObjectNames {
		objects = append(objects, kv{id, n})
	}
	sort.Slice(enemies, func(i, j int) bool { return enemies[i].ID < enemies[j].ID })
	sort.Slice(objects, func(i, j int) bool { return objects[i].ID < objects[j].ID })
	commands := map[string]string{}
	for c := 0; c < 256; c++ {
		if n := protocol.CommandName(byte(c)); n != "" {
			commands[fmt.Sprintf("%02X", c)] = n
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enemies": enemies, "objects": objects, "floors": protocol.FloorNames, "colors": colorTable(),
		"classes": protocol.ClassNames, "section_ids": protocol.SectionIDNames, "commands": commands,
		"avatars": d.avatars.Load() != nil,
		"stats":   d.hasDiscFile("enemies", "stats.json"),
		"story":   d.hasDiscFile("text", "offline_quests.json"),
	})
}

func colorTable() map[string]string {
	out := map[string]string{}
	for k, v := range protocol.PSOColors {
		out[string(k)] = v
	}
	return out
}

// roomDetail serves the match view: GET /api/rooms/{id}?since=<n>. Map
// samples and events are incremental (newer than since); everything else is
// sent in full. For a quest, "quest" adds its per-floor enemy counts from
// the .dat (which can't be placed on the map: see world/roommap.go).
// roomTimeline is a game's combat, drops, pickups and chat in time order;
// it keeps working after the room has closed.
func (d *Dashboard) roomTimeline(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("bad room id"))
		return
	}
	writeJSON(w, http.StatusOK, d.World.RoomTimeline(uint32(id)))
}

func (d *Dashboard) roomDetail(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("bad room id"))
		return
	}
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	room, ok := d.World.RoomDetail(uint32(id), since)
	if !ok {
		writeErr(w, http.StatusNotFound, fmt.Errorf("room %d no longer exists", id))
		return
	}
	type questFloor struct {
		Floor   int            `json:"floor"`
		Name    string         `json:"name"`
		Enemies int            `json:"enemies"`
		ByType  map[string]int `json:"by_type"`
	}
	type questInfo struct {
		ID     string       `json:"id"`
		Name   string       `json:"name"`
		Floors []questFloor `json:"floors"`
	}
	out := map[string]any{"room": room, "recording": d.World.Recorder.RoomFile(uint32(id))}
	if room.Quest != "" {
		if q, ok := d.Quests.Get(room.Quest); ok {
			qi := questInfo{ID: q.ID, Name: q.Name}
			for _, f := range q.Floors {
				qf := questFloor{Floor: int(f.Floor), Name: protocol.FloorName(int(f.Floor)), Enemies: len(f.Enemies), ByType: map[string]int{}}
				for _, e := range f.Enemies {
					name := quest.EnemyNames[e.Type]
					if name == "" {
						name = fmt.Sprintf("0x%X", e.Type)
					}
					qf.ByType[name]++
				}
				if qf.Enemies > 0 {
					qi.Floors = append(qi.Floors, qf)
				}
			}
			out["quest"] = qi
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// playerDetail serves GET /api/players/{session}: one connected player with
// inventory and recent combat. Traffic comes from the packet stream.
func (d *Dashboard) playerDetail(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("session"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("bad session id"))
		return
	}
	p, ok := d.World.PlayerDetail(id)
	if !ok {
		writeErr(w, http.StatusNotFound, fmt.Errorf("session %d is not connected", id))
		return
	}
	if c := d.catalog.Load(); c != nil {
		for i := range p.Inventory {
			var raw [12]byte
			if b, err := hex.DecodeString(p.Inventory[i].Data); err == nil && len(b) == 12 {
				copy(raw[:], b)
				it := c.Describe(raw)
				p.Inventory[i].Name, p.Inventory[i].Detail, p.Inventory[i].Image = it.Name, it.Detail, it.Image
			}
		}
	}
	writeJSON(w, http.StatusOK, p)
}
