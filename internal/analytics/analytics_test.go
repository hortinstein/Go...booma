package analytics

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"bogoma/internal/history"
	"bogoma/internal/recording"
)

func game(file string, start time.Time) *history.History {
	return &history.History{File: file, Start: start, Seconds: 600, Room: &recording.Room{Name: "g", Difficulty: 1},
		Floors: []history.Floor{{Floor: 1, Name: "Forest 1", Key: "01-00", Seconds: 300}, {Floor: 0, Name: "Pioneer 2"}},
		Players: []*history.Player{
			{Session: 1, Name: "Alice", Class: "HUmar", Kills: 5, Deaths: 1, Left: -1},
			{Session: 2, Name: "BotHunter1", Bot: true, Kills: 9, Left: -1},
		},
		Paths: []*history.Path{
			{Session: 1, Floor: 1, Points: [][3]float32{{1, 5, 5}, {2, 10, 5}, {3, 30, 5}, {4, 50, 5}, {5, 70, 5}, {6, 90, 5}, {7, 110, 5}, {8, 130, 5}}},
			{Session: 2, Floor: 1, Points: [][3]float32{{1, 500, 500}}},
			{Session: 1, Floor: 18, Points: [][3]float32{{1, 1, 1}}}, // not an Episode 1 area
		},
		Events: []history.Event{
			{T: 10, Kind: "kill", Session: 1, Floor: 1, X: 41, Z: 1, Pos: true, Text: "Alice defeated Booma"},
			{T: 20, Kind: "death", Session: 1, Floor: 1, X: 45, Z: 15, Pos: true, Text: "Alice died on Forest 1"},
			{T: 30, Kind: "kill", Session: 2, Floor: 1, X: 500, Z: 500, Pos: true, Text: "BotHunter1 defeated Booma"},
			{T: 40, Kind: "chat", Session: 1, Floor: 1, Text: "Alice: need a Monomate"},
			{T: 50, Kind: "damage", Session: 1, Floor: 1, Amount: 30, Text: "Alice hit Booma for 30"},
			{T: 60, Kind: "damage", Session: 2, Floor: 1, Amount: 12, Text: "BotHunter1 hit Booma for 12"},
		},
		Drops: []*history.Drop{{Floor: 1, X: 41, Z: 2}},
	}
}

func TestHeatmaps(t *testing.T) {
	start := time.Date(2026, 12, 12, 20, 0, 0, 0, time.Local)
	hs := []*history.History{game("b.jsonl", start.Add(time.Hour)), game("a.jsonl", start)}
	maps := Heatmaps(hs, Options{})
	if len(maps) != 2 || maps[1].Key != "00-00" { // Forest 1, then the idle Pioneer 2
		t.Fatalf("maps %d", len(maps))
	}
	m := maps[0]
	if m.Key != "01-00" || m.Games != 2 || m.Seconds != 600 || strings.Join(m.Players, ",") != "Alice" {
		t.Errorf("map %+v", m)
	}
	// Both kills land in cell (2, 0); the bot's is left out.
	if k := m.Layers["kill"]; len(k) != 1 || k[0].N != 2 || k[0].X != 50 || k[0].Z != 10 {
		t.Errorf("kills %+v", k)
	}
	if m.Max["walk"] != 4 || len(m.Layers["death"]) != 1 || len(m.Layers["drop"]) != 1 {
		t.Errorf("walk max %d deaths %v drops %v", m.Max["walk"], m.Layers["death"], m.Layers["drop"])
	}
	if len(m.Routes) != 2 || m.Routes[0].File != "b.jsonl" || m.Routes[0].Player != "Alice" || len(m.Routes[0].Points) != 8 {
		t.Errorf("routes %+v", m.Routes)
	}
	b, _ := json.Marshal(m.Layers["kill"])
	if string(b) != "[[50,10,2]]" {
		t.Errorf("bin json %s", b)
	}
	// Bots in, and one player only.
	if m := Heatmaps(hs, Options{Bots: true})[0]; len(m.Layers["kill"]) != 2 {
		t.Errorf("with bots %+v", m.Layers["kill"])
	}
	if m := Heatmaps(hs, Options{Bots: true, Player: "bothunter1"})[0]; len(m.Layers["kill"]) != 1 || len(m.Layers["drop"]) != 0 {
		t.Errorf("one player %+v", m.Layers)
	}
	if got := Heatmaps(hs, Options{Since: start.Add(30 * time.Minute)})[0].Games; got != 1 {
		t.Errorf("since: %d games", got)
	}
}

func TestParse(t *testing.T) {
	q, err := Parse(`from:events kind:death,hit floor:"Cave 1" amount>=10 player!:bob text~mate need | count by player | limit 3`)
	if err != nil {
		t.Fatal(err)
	}
	want := `from:events kind:death,hit floor:"Cave 1" amount>=10 player!:bob text~mate need | count by player | limit 3`
	if q.String() != want {
		t.Errorf("round trip\n got %s\nwant %s", q, want)
	}
	for _, bad := range []string{`kind:"death`, `x | frobnicate`, `x | limit 0`, `x | sort a sideways`, `x | count player`} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	// A URL-ish word isn't a filter.
	if q, _ := Parse("http://x"); len(q.Filters) != 1 || q.Filters[0].Field != "http" {
		t.Errorf("%+v", q)
	}
}

func run(t *testing.T, s string) Result {
	t.Helper()
	start := time.Date(2026, 12, 12, 20, 0, 0, 0, time.Local)
	hs := []*history.History{game("b.jsonl", start.Add(24*time.Hour)), game("a.jsonl", start)}
	q, err := Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Run(q, Sources(hs, nil))
	if err != nil {
		t.Fatalf("%s: %v", s, err)
	}
	return r
}

func TestRun(t *testing.T) {
	r := run(t, "kind:kill | count by player")
	if len(r.Rows) != 2 || r.Columns[1] != "count" || r.Rows[0][1] != 2 {
		t.Errorf("count %+v", r)
	}
	r = run(t, "from:events kind:damage | sum amount by player")
	if r.Rows[0][0] != "Alice" || r.Rows[0][1] != 60.0 {
		t.Errorf("sum %+v", r.Rows)
	}
	r = run(t, "monomate")
	if r.Matched != 2 || r.Rows[0][4] != "b.jsonl" {
		t.Errorf("words %+v", r)
	}
	r = run(t, "from:players bot:no | fields player,kills,deaths")
	if len(r.Rows) != 2 || len(r.Columns) != 3 || r.Rows[0][1] != 5 {
		t.Errorf("players %+v", r)
	}
	r = run(t, "from:games day>2026-12-12")
	if len(r.Rows) != 1 || r.Rows[0][3] != "b.jsonl" {
		t.Errorf("day> %+v", r.Rows)
	}
	if r := run(t, "from:games day>=2026-12-12"); len(r.Rows) != 2 {
		t.Errorf("day>= %+v", r.Rows)
	}
	r = run(t, "from:players | max kills by bot | sort bot")
	if len(r.Rows) != 2 || r.Rows[0][0] != "no" || r.Rows[1][1] != 9.0 {
		t.Errorf("max %+v", r.Rows)
	}
	q, _ := Parse("from:nowhere")
	if _, err := Run(q, Sources(nil, nil)); err == nil || !strings.Contains(err.Error(), "events, games, players") {
		t.Errorf("unknown source: %v", err)
	}
	q, _ = Parse("colour:red")
	if _, err := Run(q, Sources(nil, nil)); err == nil {
		t.Error("unknown field accepted")
	}
}
