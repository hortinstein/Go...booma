package dashboard

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bogoma/internal/config"
	"bogoma/internal/gamedata"
	"bogoma/internal/protocol"
	"bogoma/internal/quest"
	"bogoma/internal/stats"
	"bogoma/internal/world"
)

// TestOverview: the landing page's totals from lifetime records, and the
// page opening on it (with the quest editor tab parked).
func TestOverview(t *testing.T) {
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

	var empty Overview
	getJSON(t, srv.URL+"/api/overview", &empty)
	if empty.Lifetime.Characters != 0 || len(empty.Days) != 14 || empty.Players == nil || empty.Levels == nil {
		t.Errorf("empty overview: %+v", empty)
	}

	st.Character(1, protocol.Character{Name: "Nova", Class: 8, Level: 12, Meseta: 300})
	st.Character(2, protocol.Character{Name: "Kip", Class: 0, Level: 3, Meseta: 50})
	st.EnemyHit(1, 1, 5, "Booma", "Forest 1", 10, true)
	st.EnemyHit(1, 1, 6, "Booma", "Forest 1", 10, true)
	st.EnemyHit(2, 1, 7, "Rag Rappy", "Forest 1", 10, true)
	st.Died(2, "Forest 1")

	var o Overview
	getJSON(t, srv.URL+"/api/overview", &o)
	L := o.Lifetime
	if L.Characters != 2 || L.Kills != 3 || L.Deaths != 1 || L.Meseta != 350 || L.DamageDealt != 30 {
		t.Errorf("lifetime: %+v", L)
	}
	if len(o.Enemies) != 2 || o.Enemies[0] != (Count{"Booma", 2}) {
		t.Errorf("top enemies: %+v", o.Enemies)
	}
	if len(o.Levels) != 2 || o.Levels[0] != (Count{"1–10", 1}) || o.Levels[1] != (Count{"11–20", 1}) {
		t.Errorf("levels: %+v", o.Levels)
	}
	if today := o.Days[13]; today.NewCharacters != 2 || today.Active != 2 {
		t.Errorf("today: %+v", today)
	}
	if len(o.Recent) != 2 || !o.Recent[0].Online {
		t.Errorf("recent: %+v", o.Recent)
	}
	if o.Data.Quests == 0 {
		t.Error("built-in quests not counted")
	}

	r, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !strings.Contains(string(page), `<section class="tab active" id="tab-overview">`) || strings.Contains(string(page), "tab-quests") {
		t.Error("page should open on Overview, without the quest editor tab")
	}
}
