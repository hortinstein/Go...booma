package stats

import (
	"strings"
	"testing"
	"time"

	"bogoma/internal/gamedata"
	"bogoma/internal/protocol"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }

func char(level uint32, meseta uint32, items ...[12]byte) protocol.Character {
	c := protocol.Character{Name: "Nova", Class: 8, SectionID: 4, Level: level, Meseta: meseta}
	for _, d := range items {
		c.Items = append(c.Items, protocol.Item{Data1: d})
	}
	return c
}

var (
	saber    = [12]byte{0x00, 0x01, 0x00}
	monomate = [12]byte{0x03, 0x00, 0x00, 0, 0, 3}
	frame    = [12]byte{0x01, 0x01, 0x00}
)

func TestSessionLifecycle(t *testing.T) {
	dir := t.TempDir()
	clk := &clock{t: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)}
	s, err := Open(dir, func() *gamedata.Catalog { return nil }, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s.now = clk.now
	const gc = 42000001
	s.Character(gc, char(4, 100, saber, monomate))
	s.Joined(gc, "Block 1 / Lobby 1", false, false, "Lobby")
	clk.add(time.Minute)
	s.Joined(gc, `Game "Duo"`, true, true, "Pioneer 2")
	clk.add(30 * time.Second)
	s.Floor(gc, "Forest 1")
	s.Moved(gc, "Forest 1", 120)
	s.Moved(gc, "Forest 1", 80)
	s.EnemyHit(gc, 7, 12, "Booma", "Forest 1", 15, false)
	s.EnemyHit(gc, 7, 12, "Booma", "Forest 1", 20, true)
	s.EnemyHit(gc, 7, 13, "Rag Rappy", "Forest 1", 9, false)
	s.Hurt(gc, 6)
	s.Died(gc, "Forest 1")
	clk.add(2 * time.Minute)
	// back to the lobby with a level, a new frame, a monomate used, more meseta
	s.Left(gc)
	s.Character(gc, char(5, 160, saber, [12]byte{0x03, 0x00, 0x00, 0, 0, 2}, frame))
	clk.add(time.Minute)
	s.Logout(gc)

	p, ok := s.Profile(gc)
	if !ok {
		t.Fatal("no profile")
	}
	if p.Sessions != 1 || p.Online {
		t.Errorf("sessions %d online %v", p.Sessions, p.Online)
	}
	if p.OnlineSeconds != 270 || p.GameSeconds != 150 {
		t.Errorf("online %v game %v, want 270, 150", p.OnlineSeconds, p.GameSeconds)
	}
	if p.FloorSeconds["Pioneer 2"] != 30 || p.FloorSeconds["Forest 1"] != 120 {
		t.Errorf("floor time %v", p.FloorSeconds)
	}
	if p.Distance != 200 || p.FloorDistance["Forest 1"] != 200 {
		t.Errorf("distance %v %v", p.Distance, p.FloorDistance)
	}
	if p.Kills["Booma"] != 1 || p.Encountered["Booma"] != 1 || p.Encountered["Rag Rappy"] != 1 {
		t.Errorf("kills %v encountered %v", p.Kills, p.Encountered)
	}
	if p.DamageDealt != 44 || p.Hits != 3 || p.DamageTaken != 6 || p.Deaths != 1 {
		t.Errorf("combat %+v", p)
	}
	if p.LevelUps != 1 || p.Level != 5 || p.GamesJoined != 1 || p.GamesCreated != 1 {
		t.Errorf("level-ups %d level %d games %d/%d", p.LevelUps, p.Level, p.GamesJoined, p.GamesCreated)
	}
	// frame gained; the monomate stack changed (one lost, one gained)
	if p.ItemsGained != 2 || p.ItemsLost != 1 {
		t.Errorf("items gained %d lost %d", p.ItemsGained, p.ItemsLost)
	}
	log, _ := s.Log(gc, 0)
	var kinds []string
	for _, e := range log {
		kinds = append(kinds, e.Kind)
	}
	want := "login join floor kill death leave level meseta gained gained lost logout"
	if got := strings.Join(kinds, " "); got != want {
		t.Errorf("log\n got %s\nwant %s", got, want)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// persisted
	s2, err := Open(dir, func() *gamedata.Catalog { return nil }, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	p2, ok := s2.Profile(gc)
	if !ok || p2.OnlineSeconds != 270 || p2.Kills["Booma"] != 1 || len(p2.Inventory) != 3 {
		t.Errorf("reloaded profile %+v", p2)
	}
	if tot := s2.Totals(); tot.Kills["Booma"] != 1 || tot.ItemHolders["000100"] != 1 {
		t.Errorf("totals %+v", tot)
	}
}

func TestRunningTimeAndClose(t *testing.T) {
	clk := &clock{t: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)}
	s, err := Open(t.TempDir(), func() *gamedata.Catalog { return nil }, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s.now = clk.now
	s.Character(7, char(1, 0))
	s.Joined(7, "g", true, false, "Pioneer 2")
	clk.add(10 * time.Second)
	p, _ := s.Profile(7)
	if !p.Online || p.OnlineSeconds != 10 || p.GameSeconds != 10 || p.FloorSeconds["Pioneer 2"] != 10 {
		t.Errorf("running profile %+v", p)
	}
	s.Close() // credits the open session
	if p, _ := s.Profile(7); p.Online || p.OnlineSeconds != 10 {
		t.Errorf("after close %+v", p)
	}
	s.Character(0, char(1, 0)) // guild card 0 is ignored
	if _, ok := s.Profile(0); ok {
		t.Error("profile for guild card 0")
	}
}

func TestPickupsExplainInventoryGains(t *testing.T) {
	s, err := Open(t.TempDir(), func() *gamedata.Catalog { return nil }, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	const gc = 42000002
	var nilCat *gamedata.Catalog
	s.Character(gc, char(4, 100, saber))
	s.Joined(gc, `Game "Duo"`, true, true, "Pioneer 2")
	s.PickedUp(gc, nilCat.Describe(frame), 0, "Booma", "Forest 1")
	s.PickedUp(gc, nilCat.Describe([12]byte{0x04}), 25, "box", "Forest 1")
	s.Left(gc)
	s.Character(gc, char(4, 125, saber, frame))

	p, _ := s.Profile(gc)
	if p.PickedUp != 1 || p.MesetaFound != 25 || p.PickedFrom["Booma"] != 1 || p.PickedFrom["box"] != 1 {
		t.Fatalf("profile %+v", p)
	}
	log, err := s.Log(gc, 0)
	if err != nil {
		t.Fatal(err)
	}
	var gained, picks int
	for _, e := range log {
		switch e.Kind {
		case "gained":
			gained++
			if !strings.Contains(e.Detail, "picked up from Booma on Forest 1") {
				t.Errorf("gained event without its pickup: %+v", e)
			}
		case "pickup":
			picks++
		}
	}
	if gained != 1 || picks != 2 {
		t.Fatalf("gained %d, pickups %d in %+v", gained, picks, log)
	}
}
