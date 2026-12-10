package dashboard

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bogoma/internal/config"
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
	for _, want := range []string{"Live Sessions", "Characters", "Combat Telemetry", "Server Controls", "Quest Editor", config.Default().ServerName} {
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
