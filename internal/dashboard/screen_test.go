package dashboard

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
)

func TestSplitJPEGs(t *testing.T) {
	a := []byte{0xFF, 0xD8, 0x01, 0xFF, 0x00, 0x02, 0xFF, 0xD9} // FF 00 is stuffed data, not an end
	b := []byte{0xFF, 0xD8, 0x03, 0x04, 0xFF, 0xD9}
	stream := append(append(append([]byte{}, a...), b...), 0xFF, 0xD8, 0x05) // last frame cut off
	var got [][]byte
	splitJPEGs(bytes.NewReader(stream), func(f []byte) { got = append(got, f) })
	if len(got) != 2 || !bytes.Equal(got[0], a) || !bytes.Equal(got[1], b) {
		t.Fatalf("frames %x", got)
	}
}

func TestNarration(t *testing.T) {
	srv, _, w := setup(t)
	ch, unsub := w.Broker.Subscribe(16)
	defer unsub()
	for _, body := range []string{`{"text":"Walking to the counter","kind":"say"}`, "plain text works too", `{"text":"x","kind":"bogus"}`} {
		resp, err := http.Post(srv.URL+"/api/narration", "application/json", strings.NewReader(body))
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("post %q: %v %v", body, err, resp.Status)
		}
		resp.Body.Close()
	}
	var ns []Narration
	getJSON(t, srv.URL+"/api/narration", &ns)
	if len(ns) != 3 || ns[0].Text != "Walking to the counter" || ns[1].Text != "plain text works too" || ns[2].Kind != "say" {
		t.Fatalf("narration %+v", ns)
	}
	if ev := <-ch; ev.Type != "narration" {
		t.Fatalf("event %s", ev.Type)
	}
	// No -screen: the video endpoints say so instead of hanging.
	resp, _ := http.Get(srv.URL + "/api/screen")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("screen without display: %s", resp.Status)
	}
	resp.Body.Close()
}
