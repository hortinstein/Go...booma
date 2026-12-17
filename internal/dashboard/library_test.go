package dashboard

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"bogoma/internal/bots"
	"bogoma/internal/config"
	"bogoma/internal/quest"
	"bogoma/internal/server"
	"bogoma/internal/world"
)

func send(t *testing.T, method, url string, body any, v any) int {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, url, bytes.NewReader(b))
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if v != nil {
		json.NewDecoder(r.Body).Decode(v)
	}
	return r.StatusCode
}

func TestItemWorkshop(t *testing.T) {
	cfg := config.NewMemory(config.Default())
	w := world.New(64)
	qc, _ := quest.NewCatalog(t.TempDir())
	d := New(cfg, w, qc)
	store, _ := bots.Open("")
	store.Library, _ = bots.OpenLibrary("")
	d.SetBots(server.New(cfg, w, qc).NewBots(store))
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)

	// Preview without saving (no disc data: generic limits, generic names).
	var pv struct {
		Built struct {
			Hex      string   `json:"hex"`
			Warnings []string `json:"warnings"`
		} `json:"built"`
		Breakdown struct {
			Grind int `json:"grind"`
		} `json:"breakdown"`
		Taggable bool `json:"taggable"`
	}
	if c := send(t, "POST", srv.URL+"/api/items/build", map[string]any{"code": "000100", "grind": 9, "special": 3, "attrs": []map[string]int{{"type": 2, "amount": 20}}}, &pv); c != 200 ||
		pv.Built.Hex != "000100090300021400000000" || pv.Breakdown.Grind != 9 || !pv.Taggable {
		t.Fatalf("build: %d %+v", c, pv)
	}
	var e struct{ Error string }
	if c := send(t, "POST", srv.URL+"/api/items/build", map[string]any{"code": "010100", "grind": 3}, &e); c != 400 || e.Error == "" {
		t.Errorf("bad build: %d %q", c, e.Error)
	}

	// Save, use from a bot, refuse deleting while used.
	var saved bots.CustomItem
	if c := send(t, "POST", srv.URL+"/api/items/library", map[string]any{"label": "Lucky Frame", "spec": map[string]any{"code": "010100", "slots": 4}}, &saved); c != 200 || saved.ID != "lucky-frame" {
		t.Fatalf("save: %d %+v", c, saved)
	}
	def := bots.Example()
	def.Rules[1].Drop = "@lucky-frame"
	if c := send(t, "POST", srv.URL+"/api/bots", def, nil); c != 200 {
		t.Fatalf("bot with @item: %d", c)
	}
	var lib struct {
		Items []struct {
			ID     string   `json:"id"`
			UsedBy []string `json:"used_by"`
			Item   struct {
				Detail string `json:"detail"`
			} `json:"item"`
		} `json:"items"`
	}
	getJSON(t, srv.URL+"/api/items/library", &lib)
	if len(lib.Items) != 1 || len(lib.Items[0].UsedBy) != 1 || lib.Items[0].Item.Detail != "4 slots" {
		t.Fatalf("library: %+v", lib)
	}
	if c := send(t, "DELETE", srv.URL+"/api/items/library/lucky-frame", nil, nil); c != 409 {
		t.Errorf("delete while used: %d", c)
	}
	def.ID = "gifty"
	def.Rules[1].Drop = "Saber"
	send(t, "POST", srv.URL+"/api/bots", def, nil)
	if c := send(t, "DELETE", srv.URL+"/api/items/library/lucky-frame", nil, nil); c != 200 {
		t.Errorf("delete: %d", c)
	}
}
