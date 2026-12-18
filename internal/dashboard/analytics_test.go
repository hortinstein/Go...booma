package dashboard

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"bogoma/internal/config"
	"bogoma/internal/protocol"
	"bogoma/internal/quest"
	"bogoma/internal/recording"
	"bogoma/internal/world"
)

// The Analysis endpoints read the recorded games: queries over their events
// and packets, heatmaps of where things happened, and risk scores.
func TestAnalysisEndpoints(t *testing.T) {
	data := t.TempDir()
	rec, err := recording.Open(filepath.Join(data, "sessions"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var v protocol.Variations
	rec.OpenRoom(recording.Room{ID: 3, Name: "AA", Created: time.Now(), Variations: v})
	rec.Event(3, "join", &recording.Player{Session: 1, Name: "Nova"}, "")
	send := func(b []byte) {
		rec.Packet(3, 1, protocol.ClientToServer, protocol.Packet{Command: protocol.CmdGameCommand, Payload: b})
	}
	send(protocol.BuildFloorChange(0, 1))
	send(protocol.BuildSetPosition(0, 1, 100, 0, 200))
	send(protocol.BuildPlayerDied(0))
	rec.CloseRoom(3)
	rec.Close()

	q, _ := quest.NewCatalog(t.TempDir())
	d := New(config.NewMemory(config.Default()), world.New(16), q)
	d.SetStats(nil, data)
	srv := httptest.NewServer(d)
	defer srv.Close()

	var res struct {
		Query  string `json:"query"`
		Result struct {
			Columns []string `json:"columns"`
			Rows    [][]any  `json:"rows"`
		} `json:"result"`
	}
	getJSON(t, srv.URL+"/api/analysis/query?q="+url.QueryEscape("kind:death | count by player,floor"), &res)
	if res.Query != "from:events kind:death | count by player,floor" || len(res.Result.Rows) != 1 ||
		res.Result.Rows[0][0] != "Nova" || res.Result.Rows[0][1] != "Forest 1" || res.Result.Rows[0][2] != 1.0 {
		t.Errorf("events query %+v", res)
	}
	getJSON(t, srv.URL+"/api/analysis/query?q="+url.QueryEscape("from:packets sub:1F"), &res)
	if len(res.Result.Rows) != 1 {
		t.Errorf("packets query %+v", res)
	}
	r, err := http.Get(srv.URL + "/api/analysis/query?q=" + url.QueryEscape("colour:red"))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 400 {
		t.Errorf("bad query: %d", r.StatusCode)
	}

	var hm struct {
		Games int `json:"games"`
		Maps  []struct {
			Key    string              `json:"key"`
			Layers map[string][][3]any `json:"layers"`
		} `json:"maps"`
	}
	getJSON(t, srv.URL+"/api/analysis/heatmaps", &hm)
	if hm.Games != 1 || len(hm.Maps) != 1 || hm.Maps[0].Key != "01-00" || len(hm.Maps[0].Layers["death"]) != 1 {
		t.Errorf("heatmaps %+v", hm)
	}
	var schema []SourceDoc
	getJSON(t, srv.URL+"/api/analysis/schema", &schema)
	if len(schema) != 4 || schema[3].Name != "packets" {
		t.Errorf("schema %+v", schema)
	}
	var risk []world.SessionRisk
	getJSON(t, srv.URL+"/api/risk", &risk)
	if len(risk) != 0 {
		t.Errorf("risk %+v", risk)
	}
}
