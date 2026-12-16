package dashboard

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bogoma/internal/config"
	"bogoma/internal/gamedata"
	"bogoma/internal/protocol"
	"bogoma/internal/quest"
	"bogoma/internal/stats"
	"bogoma/internal/world"
)

// TestGameDataEndpoints: items, enemies and lifetime stats, without and
// with disc data, and the picture route's guard.
func TestGameDataEndpoints(t *testing.T) {
	data := t.TempDir()
	st, err := stats.Open(filepath.Join(data, "players"), func() *gamedata.Catalog { return nil }, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	q, _ := quest.NewCatalog(t.TempDir())
	d := New(config.NewMemory(config.Default()), world.New(16), q)
	d.SetStats(st, data)
	srv := httptest.NewServer(d)
	defer srv.Close()

	var items struct {
		Available bool `json:"available"`
	}
	getJSON(t, srv.URL+"/api/items", &items)
	if items.Available {
		t.Error("items available without disc data")
	}
	var list []stats.Profile
	getJSON(t, srv.URL+"/api/stats", &list)
	if len(list) != 0 {
		t.Errorf("stats: %v", list)
	}

	st.Character(1234, protocol.Character{Name: "Nova", Class: 8, Level: 3, Items: []protocol.Item{{Data1: [12]byte{0, 1, 0}}}})
	st.EnemyHit(1234, 1, 5, "Booma", "Forest 1", 10, true)
	d.SetBestiary(&gamedata.Bestiary{Names: []string{"Unknown", "Booma"}, UltimateNames: []string{"", "Bartle"},
		Images: map[int]string{1: "e01.png"}, Areas: map[int][]string{1: {"Forest 1"}}})
	var en struct {
		Enemies []EnemyEntry `json:"enemies"`
	}
	getJSON(t, srv.URL+"/api/enemies", &en)
	if len(en.Enemies) != 1 || en.Enemies[0].Kills != 1 || en.Enemies[0].Ultimate != "Bartle" {
		t.Errorf("enemies: %+v", en.Enemies)
	}
	var loot struct {
		Available bool              `json:"available"`
		Loot      *gamedata.Loot    `json:"loot"`
		Ultimate  map[string]string `json:"ultimate_names"`
	}
	getJSON(t, srv.URL+"/api/loot", &loot)
	if loot.Available {
		t.Error("loot available without disc data")
	}
	d.SetLoot(&gamedata.Loot{Tables: []gamedata.LootTable{{Enemies: []gamedata.EnemyLoot{{Kind: 1, DropPercent: 80}}}}})
	getJSON(t, srv.URL+"/api/loot", &loot)
	if !loot.Available || len(loot.Loot.Tables) != 1 || loot.Ultimate["1"] != "Bartle" {
		t.Errorf("loot: %+v", loot)
	}
	var one struct {
		Profile stats.Profile `json:"profile"`
		Log     []stats.Event `json:"log"`
		Kills   []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"kills"`
	}
	getJSON(t, srv.URL+"/api/stats/1234", &one)
	if one.Profile.Name != "Nova" || len(one.Log) != 2 || len(one.Kills) != 1 || !one.Profile.Online {
		t.Errorf("profile %+v log %v kills %v", one.Profile, one.Log, one.Kills)
	}
	if r, _ := http.Get(srv.URL + "/api/stats/99"); r.StatusCode != 404 {
		t.Errorf("unknown guild card: %d", r.StatusCode)
	}

	os.MkdirAll(filepath.Join(data, "enemies"), 0o755)
	os.WriteFile(filepath.Join(data, "enemies", "e01.png"), []byte("\x89PNG"), 0o644)
	os.WriteFile(filepath.Join(data, "secret.png"), []byte("x"), 0o644)
	for path, want := range map[string]int{"/gamedata/enemies/e01.png": 200, "/gamedata/players/1234.json": 404,
		"/gamedata/enemies/..%2Fsecret.png": 404, "/gamedata/items/e01.png": 404} {
		r, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != want {
			t.Errorf("%s: %d, want %d", path, r.StatusCode, want)
		}
	}
}
