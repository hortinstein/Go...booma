package dashboard

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestObsEndpoints(t *testing.T) {
	srv, _, w := setup(t)
	w.AddPlayer("10.0.0.9:1234", nil)

	r, err := http.Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "text/plain; version=0.0.4") {
		t.Errorf("content type %q", r.Header.Get("Content-Type"))
	}
	for _, want := range []string{`bogoma_players{stage="login"} 1`, "# TYPE bogoma_logins_total counter", "bogoma_up 1", "go_goroutines"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("/metrics lacks %q", want)
		}
	}

	var fams []struct {
		Name    string
		Samples []struct{ Value float64 }
	}
	getJSON(t, srv.URL+"/api/obs/metrics", &fams)
	if len(fams) < 10 {
		t.Errorf("%d metric families", len(fams))
	}

	var net []struct {
		Session int `json:"session_id"`
		Net     any `json:"net"`
	}
	getJSON(t, srv.URL+"/api/obs/net", &net)
	if len(net) != 1 || net[0].Net != nil {
		t.Errorf("net = %+v (no ping yet: net is null)", net)
	}

	var tr struct{ Traces []any }
	getJSON(t, srv.URL+"/api/obs/traces", &tr)

	var probe struct{ Disabled bool }
	getJSON(t, srv.URL+"/api/obs/probe", &probe)
	if !probe.Disabled {
		t.Error("no prober set, yet the probe reports")
	}
	if resp, _ := do(t, "POST", srv.URL+"/api/obs/probe", nil); resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("probe without prober: %d", resp.StatusCode)
	}

	resp, out := do(t, "POST", srv.URL+"/api/obs/profiles?kind=goroutine", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(out), `"tree"`) {
		t.Fatalf("capture: %d %.200s", resp.StatusCode, out)
	}
	var list struct {
		Profiles []struct{ ID int }
	}
	getJSON(t, srv.URL+"/api/obs/profiles", &list)
	if len(list.Profiles) == 0 {
		t.Fatal("no profiles listed")
	}
	id := list.Profiles[0].ID
	r, _ = http.Get(srv.URL + "/api/obs/profiles/" + itoa(id) + "/raw")
	raw, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if len(raw) < 2 || raw[0] != 0x1f || raw[1] != 0x8b {
		t.Error("raw profile is not gzip")
	}
	if resp, _ := do(t, "POST", srv.URL+"/api/obs/profiles?kind=bogus", nil); resp.StatusCode != 400 {
		t.Errorf("bogus kind: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "GET", srv.URL+"/api/obs/profiles/9999", nil); resp.StatusCode != 404 {
		t.Errorf("missing profile: %d", resp.StatusCode)
	}
	r, _ = http.Get(srv.URL + "/debug/pprof/")
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Errorf("/debug/pprof/: %d", r.StatusCode)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
