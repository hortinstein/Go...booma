package dashboard

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bogoma/internal/config"
	"bogoma/internal/protocol"
	"bogoma/internal/quest"
	"bogoma/internal/world"
)

func setup(t *testing.T) (*httptest.Server, *config.Store, *world.World) {
	t.Helper()
	cfg := config.NewMemory(config.Default())
	w := world.New(64)
	cat, errs := quest.NewCatalog(t.TempDir())
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	srv := httptest.NewServer(New(cfg, w, cat))
	t.Cleanup(srv.Close)
	return srv, cfg, w
}

func getJSON(t *testing.T, url string, v any) {
	t.Helper()
	r, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		b, _ := io.ReadAll(r.Body)
		t.Fatalf("GET %s: %d %s", url, r.StatusCode, b)
	}
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

func do(t *testing.T, method, url string, body any) (*http.Response, []byte) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	out, _ := io.ReadAll(r.Body)
	return r, out
}

func TestIndexAndMeta(t *testing.T) {
	srv, _, _ := setup(t)
	r, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	for _, want := range []string{"Overview", "Players & rooms", "Guild cards", "Combat", "Settings", "Recorded games", "Drop tables", "tab-loot", "Learn", "How BoGoma works", "tab-guide", "/static/guide.js", "Dropped items", "tab-drops", "/static/drops.js", "PSO history", "tab-chronicle", "/static/chronicle.js", "Glossary", "tab-glossary", "/static/glossary.js", "tab-mags", "/static/mags.js", "tab-health", "/static/health.js", "tab-story", "tab-art", "/static/disc.js", "tab-checks", "tab-heatmaps", "tab-query", "/static/analysis.js", "pf-card", "c-otlp", "/static/search.js", "disc-banner", "net-zfit", config.Default().ServerName} {
		if !strings.Contains(string(b), want) {
			t.Errorf("index missing %q", want)
		}
	}
	var meta map[string]json.RawMessage
	getJSON(t, srv.URL+"/api/meta", &meta)
	for _, k := range []string{"enemies", "colors", "floors", "commands"} {
		if len(meta[k]) < 3 {
			t.Errorf("meta %s empty", k)
		}
	}
}

func TestConfigRoundTrip(t *testing.T) {
	srv, store, _ := setup(t)
	var c config.Config
	getJSON(t, srv.URL+"/api/config", &c)
	c.Welcome.Banner = "$C6Hello$C7 world"
	c.Ships[0].Name = "Test Ship"
	r, body := do(t, "PUT", srv.URL+"/api/config", c)
	if r.StatusCode != 200 {
		t.Fatalf("put: %d %s", r.StatusCode, body)
	}
	if got := store.Get(); got.Welcome.Banner != c.Welcome.Banner || got.Ships[0].Name != "Test Ship" {
		t.Fatalf("not applied: %+v", got.Welcome)
	}
	c.Ships[0].Name = "This name is far too long"
	if r, _ := do(t, "PUT", srv.URL+"/api/config", c); r.StatusCode != 400 {
		t.Fatalf("invalid config accepted: %d", r.StatusCode)
	}
}

func TestQuestEditAndDownload(t *testing.T) {
	srv, _, _ := setup(t)
	var list []QuestSummary
	getJSON(t, srv.URL+"/api/quests", &list)
	if len(list) < 2 {
		t.Fatalf("want built-in quests, got %d", len(list))
	}
	var q quest.Quest
	getJSON(t, srv.URL+"/api/quests/"+list[0].ID, &q)
	q.Name = "Edited Patrol"
	if q.Generated {
		q.Dialogue[0] = "New briefing text"
	}
	r, body := do(t, "PUT", srv.URL+"/api/quests/"+q.ID, q)
	if r.StatusCode != 200 {
		t.Fatalf("save: %d %s", r.StatusCode, body)
	}
	var q2 quest.Quest
	getJSON(t, srv.URL+"/api/quests/"+q.ID, &q2)
	if q2.Name != "Edited Patrol" {
		t.Fatalf("name not saved: %q", q2.Name)
	}
	bin := download(t, srv.URL+"/api/quests/"+q.ID+"/bin")
	dat := download(t, srv.URL+"/api/quests/"+q.ID+"/dat")

	// Re-import the downloaded files through the multipart endpoint.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("bin", "q999.bin")
	fw.Write(bin)
	fw, _ = mw.CreateFormFile("dat", "q999.dat")
	fw.Write(dat)
	mw.Close()
	resp, err := http.Post(srv.URL+"/api/quests/import", mw.FormDataContentType(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	ib, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(ib), "Edited Patrol") {
		t.Fatalf("import: %d %s", resp.StatusCode, ib)
	}

	// The same quest as a .qst, downloaded and imported back.
	qst := download(t, srv.URL+"/api/quests/"+q.ID+"/qst")
	buf.Reset()
	mw = multipart.NewWriter(&buf)
	fw, _ = mw.CreateFormFile("qst", "Pack-Quest.qst")
	fw.Write(qst)
	mw.Close()
	resp, err = http.Post(srv.URL+"/api/quests/import", mw.FormDataContentType(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	ib, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(ib), `"id":"pack-quest"`) || !strings.Contains(string(ib), "Edited Patrol") {
		t.Fatalf("qst import: %d %s", resp.StatusCode, ib)
	}
}

func download(t *testing.T, url string) []byte {
	t.Helper()
	r, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 || len(b) == 0 {
		t.Fatalf("download %s: %d", url, r.StatusCode)
	}
	return b
}

func TestSSE(t *testing.T) {
	srv, _, w := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/events", nil)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	sc := bufio.NewScanner(r.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	seen := map[string]bool{}
	published := false
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event: ") {
			seen[strings.TrimPrefix(line, "event: ")] = true
		}
		if seen["snapshot"] && !published {
			published = true
			w.Broker.Publish(world.EvLog, "hello from test")
		}
		if seen["log"] {
			return
		}
	}
	t.Fatalf("events seen: %v (err %v)", seen, sc.Err())
}

// TestPacketStream checks the live packet feed: a backlog first, then
// batches of annotated records, and publishing stops when the viewer leaves.
func TestPacketStream(t *testing.T) {
	srv, _, w := setup(t)
	w.Packets.Record(1, protocol.ServerToClient, protocol.Packet{Command: protocol.CmdPing})
	if w.Packets.Streaming() {
		t.Fatal("streaming with no viewer")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/packets/stream", nil)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(r.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	event := ""
	got := false
	for !got && sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event: ") {
			event = strings.TrimPrefix(line, "event: ")
			continue
		}
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var recs []world.PacketRecord
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &recs); err != nil {
			t.Fatalf("%s: %v", event, err)
		}
		switch event {
		case "backlog":
			if len(recs) != 1 || recs[0].Command != protocol.CmdPing {
				t.Fatalf("backlog %+v", recs)
			}
			if !w.Packets.Streaming() {
				t.Fatal("viewer connected but streaming is off")
			}
			w.Packets.Record(2, protocol.ClientToServer, protocol.Packet{Command: protocol.CmdChat,
				Payload: protocol.HeaderText(0, "hi there")})
		case "packets":
			if len(recs) != 1 || recs[0].Session != 2 || recs[0].Summary != `Says "hi there"` || len(recs[0].Fields) < 4 {
				t.Fatalf("live batch %+v", recs)
			}
			if !strings.HasPrefix(recs[0].Hex, "0600") {
				t.Fatalf("hex should start with the header: %s", recs[0].Hex)
			}
			got = true
		}
	}
	if !got {
		t.Fatalf("no live packet (err %v)", sc.Err())
	}
	r.Body.Close()
	cancel()
	deadline := time.Now().Add(2 * time.Second)
	for w.Packets.Streaming() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if w.Packets.Streaming() {
		t.Error("still streaming after the viewer left")
	}
}

func TestStaticScripts(t *testing.T) {
	srv, _, _ := setup(t)
	for _, f := range []string{"packets.js", "network.js", "match.js", "avatar.js", "player.js", "gamedata.js", "history.js", "overview.js", "guide.js", "drops.js", "chronicle.js"} {
		r, err := http.Get(srv.URL + "/static/" + f)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != 200 || !strings.Contains(r.Header.Get("Content-Type"), "javascript") || len(body) < 1000 {
			t.Errorf("%s: %d %s, %d bytes", f, r.StatusCode, r.Header.Get("Content-Type"), len(body))
		}
	}
}

type quietSender struct{}

func (quietSender) Send(cmd, flag byte, payload []byte) error { return nil }

func TestRoomDetail(t *testing.T) {
	srv, _, w := setup(t)
	cat, _ := quest.NewCatalog(t.TempDir())
	p := w.AddPlayer("127.0.0.1:1", quietSender{})
	c, err := protocol.ParseCharacter(protocol.NewCharacterRaw("Mapper", 0, 0, 5, 100))
	if err != nil {
		t.Fatal(err)
	}
	w.SetCharacter(p, c)
	g, err := w.CreateGame(p, "map test", "", 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	w.ObserveSubcommands(p, protocol.BuildSetPosition(0, 1, 100, 0, -50), nil)

	var got struct {
		Room world.RoomDetail `json:"room"`
	}
	getJSON(t, fmt.Sprintf("%s/api/rooms/%d", srv.URL, g.Room.ID), &got)
	if got.Room.Name != "map test" || len(got.Room.Members) != 1 || len(got.Room.Floors) != 1 ||
		len(got.Room.Floors[0].Points) != 1 || got.Room.Floors[0].Points[0].X != 100 {
		t.Fatalf("got %+v", got.Room)
	}
	getJSON(t, fmt.Sprintf("%s/api/rooms/%d?since=%d", srv.URL, g.Room.ID, got.Room.Clock), &got)
	if len(got.Room.Floors[0].Points) != 0 {
		t.Fatalf("since: still %+v", got.Room.Floors[0].Points)
	}
	// A quest room also lists the quest's enemies per floor.
	var withEnemies string
	for _, q := range cat.List() {
		if q.EnemyCount() > 0 {
			withEnemies = q.ID
			break
		}
	}
	if withEnemies == "" {
		t.Fatal("no built-in quest with enemies")
	}
	w.SetQuest(p, withEnemies)
	var q struct {
		Quest struct {
			ID     string `json:"id"`
			Floors []struct {
				Enemies int            `json:"enemies"`
				ByType  map[string]int `json:"by_type"`
			} `json:"floors"`
		} `json:"quest"`
	}
	getJSON(t, fmt.Sprintf("%s/api/rooms/%d", srv.URL, g.Room.ID), &q)
	if q.Quest.ID != withEnemies || len(q.Quest.Floors) == 0 || q.Quest.Floors[0].Enemies == 0 || len(q.Quest.Floors[0].ByType) == 0 {
		t.Fatalf("quest info %+v", q.Quest)
	}
	for _, path := range []string{"/api/rooms/4242", "/api/rooms/abc"} {
		r, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode < 400 {
			t.Errorf("%s: status %d", path, r.StatusCode)
		}
	}
}

func TestPlayerDetail(t *testing.T) {
	srv, _, w := setup(t)
	p := w.AddPlayer("127.0.0.1:1", quietSender{})
	c, err := protocol.ParseCharacter(protocol.NewCharacterRaw("Looker", 6, 5, 12, 100))
	if err != nil {
		t.Fatal(err)
	}
	w.SetCharacter(p, c)
	var got struct {
		Name      string               `json:"name"`
		Look      *protocol.Appearance `json:"look"`
		Inventory []struct {
			Category string `json:"category"`
			Equipped bool   `json:"equipped"`
			Data     string `json:"data"`
		} `json:"inventory"`
	}
	getJSON(t, fmt.Sprintf("%s/api/players/%d", srv.URL, p.SessionID), &got)
	if got.Name != "Looker" || got.Look == nil || got.Look.ProportionY < 0 || got.Look.ProportionY > 1 {
		t.Fatalf("got %+v", got)
	}
	if got.Look.HairRGB != c.Look.HairRGB || got.Look.Costume != c.Look.Costume {
		t.Fatalf("look %+v want %+v", got.Look, c.Look)
	}
	if len(got.Inventory) != 1 || got.Inventory[0].Category != "Weapon" || !got.Inventory[0].Equipped || len(got.Inventory[0].Data) != 24 {
		t.Fatalf("inventory %+v", got.Inventory)
	}
	r, _ := http.Get(srv.URL + "/api/players/999")
	r.Body.Close()
	if r.StatusCode != 404 {
		t.Fatalf("unknown session: %d", r.StatusCode)
	}
}
