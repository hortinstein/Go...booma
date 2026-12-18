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

// TestDropsAndExplain: the drop log lists a 6x5F drop with its bytes, and
// explain decodes them (and rejects junk).
func TestDropsAndExplain(t *testing.T) {
	srv, _, w := setup(t)
	defer srv.Close()
	var out struct {
		Drops []world.DropRecord `json:"drops"`
	}
	getJSON(t, srv.URL+"/api/drops", &out)
	if out.Drops == nil || len(out.Drops) != 0 {
		t.Fatalf("drops %+v", out.Drops)
	}
	p := w.AddPlayer("127.0.0.1:1", quietSender{})
	c, _ := protocol.ParseCharacter(protocol.NewCharacterRaw("Alice", 0, 0, 5, 100))
	w.SetCharacter(p, c)
	if _, err := w.CreateGame(p, "g", "", 0, 1); err != nil {
		t.Fatal(err)
	}
	mate := protocol.FloorItem{Data1: [12]byte{0x03}, ID: 0x00010001}
	w.ObserveSubcommands(p, protocol.BuildDropItem(1, protocol.DropFromBox, 3, 1, 2, mate), nil)
	getJSON(t, srv.URL+"/api/drops", &out)
	if len(out.Drops) != 1 || out.Drops[0].Raw != "030000000000000000000000"+"01000100"+"00000000" || out.Drops[0].Via != "6x5F" {
		t.Fatalf("drops %+v", out.Drops)
	}
	var bd gamedata.Breakdown
	// A Saber +3 with 20% Native, client 3's 7th item.
	getJSON(t, srv.URL+"/api/items/explain?hex=000100030000011400000000+07006000+00000000", &bd)
	if bd.Grind != 3 || bd.ID != 0x00600007 || len(bd.Fields) == 0 {
		t.Fatalf("breakdown %+v", bd)
	}
	// A Saber +200 with 120% Native: no game makes that.
	getJSON(t, srv.URL+"/api/items/explain?hex=000100C8000001780000000007006100", &bd)
	if bd.Verdict != gamedata.Illegal || len(bd.Problems) != 2 {
		t.Fatalf("hacked Saber: %q %+v", bd.Verdict, bd.Problems)
	}
	res, err := http.Get(srv.URL + "/api/items/explain?hex=zz")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("junk hex: %d", res.StatusCode)
	}
}
