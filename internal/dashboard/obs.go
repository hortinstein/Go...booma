package dashboard

import (
	"fmt"
	"net/http"
	"net/http/pprof"
	"runtime"
	"strconv"
	"time"

	"bogoma/internal/obs"
	"bogoma/internal/world"
)

// Observability endpoints (the Health and Runtime tabs):
//
//	GET  /metrics                    Prometheus text format, for any scraper
//	GET  /api/obs/metrics            the same families as JSON, for the dashboard
//	GET  /api/obs/traces             recent traces (one per visit), newest first
//	GET  /api/obs/probe              probe results and SLOs
//	POST /api/obs/probe              run a probe now
//	GET  /api/obs/net                connection quality per client
//	GET  /api/obs/profiles           captured profiles
//	POST /api/obs/profiles?kind=cpu  capture one (cpu, heap, allocs, goroutine)
//	GET  /api/obs/profiles/{id}      its flame graph
//	GET  /api/obs/profiles/{id}/raw  the pprof file, for `go tool pprof`
//	GET  /debug/pprof/…              Go's standard profiling endpoints

func (d *Dashboard) routeObs() {
	d.mux.HandleFunc("GET /metrics", d.metrics)
	d.mux.HandleFunc("GET /api/obs/metrics", d.metricsJSON)
	d.mux.HandleFunc("GET /api/obs/traces", d.traces)
	d.mux.HandleFunc("GET /api/obs/probe", d.probeReport)
	d.mux.HandleFunc("POST /api/obs/probe", d.probeNow)
	d.mux.HandleFunc("GET /api/obs/net", d.netQuality)
	d.mux.HandleFunc("GET /api/obs/profiles", d.profileList)
	d.mux.HandleFunc("POST /api/obs/profiles", d.profileCapture)
	d.mux.HandleFunc("GET /api/obs/profiles/{id}", d.profileGet)
	d.mux.HandleFunc("GET /api/obs/profiles/{id}/raw", d.profileRaw)
	d.mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	d.mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
	d.mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	d.mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
	d.mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)

	// Gauges read from the world when /metrics is scraped.
	obs.GaugeFunc("world", d.worldMetrics)
}

// SetProber connects the synthetic probe (cmd/bogoma starts it).
func (d *Dashboard) SetProber(p *obs.Prober) { d.prober = p }

func (d *Dashboard) worldMetrics() []obs.Family {
	snap := d.World.Snapshot()
	rt := snap.Runtime
	stages := map[string]float64{"login": 0, "ship": 0, "block": 0, "lobby": 0, "game": 0}
	bots := 0.0
	var rtt []float64
	for _, p := range snap.Players {
		stages[p.Stage]++
		if p.Bot {
			bots++
		}
		if p.Net != nil && p.Net.Answered > 0 {
			rtt = append(rtt, p.Net.AvgMs)
		}
	}
	players := obs.Family{Name: "bogoma_players", Help: "Connected clients by stage.", Type: "gauge"}
	for _, st := range []string{"login", "ship", "block", "lobby", "game"} {
		players.Samples = append(players.Samples, obs.Sample{Labels: []string{"stage", st}, Value: stages[st]})
	}
	rooms := obs.Family{Name: "bogoma_rooms", Help: "Lobbies and games with someone in them.", Type: "gauge"}
	kinds := map[world.RoomKind]float64{}
	for _, r := range snap.Rooms {
		kinds[r.Kind]++
	}
	for _, k := range []world.RoomKind{world.KindLobby, world.KindGame} {
		rooms.Samples = append(rooms.Samples, obs.Sample{Labels: []string{"kind", fmt.Sprint(k)}, Value: kinds[k]})
	}
	worst := 0.0
	for _, v := range rtt {
		worst = max(worst, v)
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	fams := []obs.Family{
		obs.Gauge("bogoma_up", "1 while the server runs.", 1),
		obs.Gauge("bogoma_uptime_seconds", "Seconds since the server started.", time.Since(d.World.Started()).Seconds()),
		players,
		obs.Gauge("bogoma_bots", "Connected clients that are bots (mock clients, server bots, the probe).", bots),
		rooms,
		{Name: "bogoma_packets_total", Help: "Packets sent and received.", Type: "counter", Samples: []obs.Sample{{Value: float64(rt.PacketsTotal)}}},
		{Name: "bogoma_bytes_total", Help: "Bytes sent and received.", Type: "counter", Samples: []obs.Sample{{Value: float64(rt.BytesTotal)}}},
		obs.Gauge("bogoma_packets_per_second", "Packets in the last second.", float64(rt.PacketsPerSec)),
		obs.Gauge("bogoma_dashboard_subscribers", "Open dashboard event streams.", float64(rt.SSEClients)),
		obs.Gauge("bogoma_ping_rtt_worst_avg_ms", "The highest smoothed round trip time among connected clients.", worst),
		obs.Gauge("go_goroutines", "Goroutines that currently exist.", float64(runtime.NumGoroutine())),
		obs.Gauge("go_memstats_heap_alloc_bytes", "Heap bytes allocated and in use.", float64(m.HeapAlloc)),
		obs.Gauge("go_memstats_sys_bytes", "Bytes obtained from the OS.", float64(m.Sys)),
		{Name: "go_gc_cycles_total", Help: "Completed GC cycles.", Type: "counter", Samples: []obs.Sample{{Value: float64(m.NumGC)}}},
	}
	if d.prober != nil {
		rep := d.prober.Report()
		if len(rep.Windows) > 1 && rep.Windows[1].Runs > 0 {
			w := rep.Windows[1]
			fams = append(fams,
				obs.Gauge("bogoma_probe_availability_ratio", "Share of synthetic logins that succeeded over 24 hours.", w.Availability/100),
				obs.Gauge("bogoma_probe_error_budget_remaining_ratio", "Unspent share of the 24 hour error budget (negative: overspent).", w.BudgetLeft/100))
		}
	}
	return fams
}

func (d *Dashboard) metrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	obs.Default.WriteText(w)
}

func (d *Dashboard) metricsJSON(w http.ResponseWriter, r *http.Request) {
	type sample struct {
		Labels map[string]string `json:"labels,omitempty"`
		Value  float64           `json:"value"`
	}
	type family struct {
		Name    string   `json:"name"`
		Help    string   `json:"help"`
		Type    string   `json:"type"`
		Samples []sample `json:"samples"`
	}
	var out []family
	for _, f := range obs.Default.Collect() {
		fam := family{Name: f.Name, Help: f.Help, Type: f.Type}
		for _, s := range f.Samples {
			ss := sample{Value: s.Value}
			for i := 0; i+1 < len(s.Labels); i += 2 {
				if ss.Labels == nil {
					ss.Labels = map[string]string{}
				}
				k := s.Labels[i]
				if k == "__suffix" {
					k = "suffix"
				}
				ss.Labels[k] = s.Labels[i+1]
			}
			if v := ss.Value; v != v || v > 1e300 || v < -1e300 { // NaN/Inf: not JSON
				ss.Value = 0
			}
			fam.Samples = append(fam.Samples, ss)
		}
		out = append(out, fam)
	}
	writeJSON(w, http.StatusOK, out)
}

func (d *Dashboard) traces(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.URL.Query().Get("n"))
	if n <= 0 || n > 200 {
		n = 60
	}
	writeJSON(w, http.StatusOK, map[string]any{"traces": obs.Tracing.Recent(n), "export": obs.Tracing.Status()})
}

func (d *Dashboard) probeReport(w http.ResponseWriter, r *http.Request) {
	if d.prober == nil {
		writeJSON(w, http.StatusOK, map[string]any{"disabled": true})
		return
	}
	writeJSON(w, http.StatusOK, d.prober.Report())
}

func (d *Dashboard) probeNow(w http.ResponseWriter, r *http.Request) {
	if d.prober == nil {
		http.Error(w, "the probe is not set up", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, http.StatusOK, d.prober.Probe())
}

func (d *Dashboard) netQuality(w http.ResponseWriter, r *http.Request) {
	type row struct {
		Session int             `json:"session_id"`
		Name    string          `json:"name"`
		Addr    string          `json:"addr"`
		Stage   string          `json:"stage"`
		Room    string          `json:"room"`
		Bot     bool            `json:"bot"`
		Net     *world.NetStats `json:"net"`
	}
	out := []row{}
	for _, p := range d.World.Snapshot().Players {
		if p.NPC {
			continue // server bots have no connection
		}
		out = append(out, row{p.SessionID, p.Name, p.Addr, p.Stage, p.Room, p.Bot, p.Net})
	}
	writeJSON(w, http.StatusOK, out)
}

func (d *Dashboard) profileList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"profiles": obs.Profiles.List(), "kinds": obs.ProfileKinds})
}

func (d *Dashboard) profileCapture(w http.ResponseWriter, r *http.Request) {
	secs, _ := strconv.Atoi(r.URL.Query().Get("seconds"))
	snap, err := obs.Profiles.Capture(r.Context(), r.URL.Query().Get("kind"), secs)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (d *Dashboard) profile(w http.ResponseWriter, r *http.Request) (*obs.ProfileSnap, bool) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	snap, ok := obs.Profiles.Get(id)
	if !ok {
		http.Error(w, "no such profile (only the last 12 are kept, and none survive a restart)", http.StatusNotFound)
	}
	return snap, ok
}

func (d *Dashboard) profileGet(w http.ResponseWriter, r *http.Request) {
	if snap, ok := d.profile(w, r); ok {
		writeJSON(w, http.StatusOK, snap)
	}
}

func (d *Dashboard) profileRaw(w http.ResponseWriter, r *http.Request) {
	snap, ok := d.profile(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="bogoma-%s-%s.pb.gz"`, snap.Kind, snap.Time.Format("20060102-150405")))
	w.Write(snap.Raw())
}
