package dashboard

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"bogoma/internal/avatar"
	"bogoma/internal/config"
	"bogoma/internal/protocol"
	"bogoma/internal/quest"
	"bogoma/internal/world"
)

func status(t *testing.T, url string) int {
	t.Helper()
	r, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	return r.StatusCode
}

func TestAvatarWithoutModels(t *testing.T) {
	srv, _, w := setup(t)
	p := w.AddPlayer("127.0.0.1:1", quietSender{})
	var meta struct {
		Avatars bool `json:"avatars"`
	}
	getJSON(t, srv.URL+"/api/meta", &meta)
	if meta.Avatars {
		t.Error("meta says avatars without models")
	}
	if c := status(t, fmt.Sprintf("%s/api/avatar/%d?kind=face", srv.URL, p.SessionID)); c != 404 {
		t.Errorf("no models: %d", c)
	}
	if c := status(t, srv.URL+"/api/avatar/preview?class=1"); c != 404 {
		t.Errorf("preview, no models: %d", c)
	}
}

func TestAvatarErrors(t *testing.T) {
	w := world.New(64)
	cat, _ := quest.NewCatalog(t.TempDir())
	d := New(config.NewMemory(config.Default()), w, cat)
	set, err := avatar.Open(fstest.MapFS{"PLABDY00.NJ": {Data: []byte("NJCM broken")}})
	if err != nil {
		t.Fatal(err)
	}
	d.SetAvatars(set)
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	var meta struct {
		Avatars bool `json:"avatars"`
	}
	getJSON(t, srv.URL+"/api/meta", &meta)
	if !meta.Avatars {
		t.Error("meta doesn't report avatars")
	}
	p := w.AddPlayer("127.0.0.1:1", quietSender{})
	if c := status(t, fmt.Sprintf("%s/api/avatar/%d", srv.URL, p.SessionID)); c != 404 {
		t.Errorf("no character yet: %d", c)
	}
	c, err := protocol.ParseCharacter(protocol.NewCharacterRaw("Looker", 0, 5, 12, 100))
	if err != nil {
		t.Fatal(err)
	}
	w.SetCharacter(p, c)
	// Models present but unusable: still a clean 404, never a 500 or panic.
	if c := status(t, fmt.Sprintf("%s/api/avatar/%d?kind=body&size=99999", srv.URL, p.SessionID)); c != 404 {
		t.Errorf("broken models: %d", c)
	}
	// The bot editor's preview: bad class is a 400, broken models a 404.
	if c := status(t, srv.URL+"/api/avatar/preview?class=12"); c != 400 {
		t.Errorf("preview bad class: %d", c)
	}
	if c := status(t, srv.URL+"/api/avatar/preview?class=0&section=3&costume=40&hair=99&r=999&kind=face"); c != 404 {
		t.Errorf("preview broken models: %d", c)
	}
	for _, path := range []string{"/api/avatar/x", "/api/avatar/999"} {
		if c := status(t, srv.URL+path); c != 400 && c != 404 {
			t.Errorf("%s: %d", path, c)
		}
	}
}
