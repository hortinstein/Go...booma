package padbot

import (
	"strings"
	"testing"
	"time"
)

func TestScript(t *testing.T) {
	d := &DryPad{}
	r := NewRunner(d)
	r.Tap, r.Gap = time.Millisecond, 0
	var shots []string
	r.Hooks["SCREENSHOT"] = func(a []string) error { shots = append(shots, strings.Join(a, " ")); return nil }
	src := `# comment
GAP 0
TAP 1
down 2   # inline comment
HOLD a 1
WAIT 1
SCREENSHOT lobby view
`
	if err := r.Run(strings.NewReader(src), "test.pad"); err != nil {
		t.Fatal(err)
	}
	want := "DOWN down,DOWN up,DOWN down,DOWN up,A down,A up"
	if got := strings.Join(d.Log, ","); got != want {
		t.Fatalf("got %s", got)
	}
	if len(shots) != 1 || shots[0] != "lobby view" {
		t.Fatalf("shots %v", shots)
	}
	if err := r.Run(strings.NewReader("JUMP\n"), "bad.pad"); err == nil || !strings.Contains(err.Error(), "bad.pad:1") {
		t.Fatalf("want error with position, got %v", err)
	}
}
