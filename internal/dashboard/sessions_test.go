package dashboard

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bogoma/internal/config"
	"bogoma/internal/protocol"
	"bogoma/internal/quest"
	"bogoma/internal/recording"
	"bogoma/internal/world"
)

// TestSessionEndpoints lists, rebuilds and downloads a recorded game, and
// refuses paths outside the recordings directory.
func TestSessionEndpoints(t *testing.T) {
	data := t.TempDir()
	rec, err := recording.Open(filepath.Join(data, "sessions"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	rec.OpenRoom(recording.Room{ID: 3, Name: "AA", Created: time.Now()})
	rec.Event(3, "join", &recording.Player{Session: 1, Name: "Nova"}, "")
	rec.Packet(3, 1, protocol.ClientToServer, protocol.Packet{Command: protocol.CmdGameCommand, Payload: protocol.BuildPlayerDied(0)})
	rec.CloseRoom(3)
	rec.Close()

	q, _ := quest.NewCatalog(t.TempDir())
	d := New(config.NewMemory(config.Default()), world.New(16), q)
	d.SetStats(nil, data)
	srv := httptest.NewServer(d)
	defer srv.Close()

	var list struct {
		Games []struct {
			File    string   `json:"file"`
			Name    string   `json:"name"`
			Deaths  int      `json:"deaths"`
			Players []string `json:"players"`
			Closed  bool     `json:"closed"`
		} `json:"games"`
	}
	getJSON(t, srv.URL+"/api/sessions", &list)
	if len(list.Games) != 1 || list.Games[0].Name != "AA" || list.Games[0].Deaths != 1 || !list.Games[0].Closed {
		t.Fatalf("list %+v", list)
	}
	file := list.Games[0].File
	var view struct {
		History struct {
			Events []struct{ Kind string } `json:"events"`
		} `json:"history"`
	}
	getJSON(t, srv.URL+"/api/sessions/view?file="+url.QueryEscape(file), &view)
	if len(view.History.Events) != 2 || view.History.Events[1].Kind != "death" {
		t.Errorf("view %+v", view)
	}
	r, err := http.Get(srv.URL + "/api/sessions/raw?file=" + url.QueryEscape(file))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != 200 || !strings.Contains(string(b), `"ev":"open"`) {
		t.Errorf("raw: %d %.80s", r.StatusCode, b)
	}
	for _, bad := range []string{"../x.jsonl", "/etc/x.jsonl", "a/../../x.jsonl", "nope.jsonl", file + ".txt"} {
		r, _ := http.Get(srv.URL + "/api/sessions/view?file=" + url.QueryEscape(bad))
		r.Body.Close()
		if r.StatusCode != 404 {
			t.Errorf("%s: %d", bad, r.StatusCode)
		}
	}
}
