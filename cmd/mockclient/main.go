// Command mockclient is a headless PSO Ver.2 Dreamcast client used to test
// the server without an emulator. It speaks the real encrypted protocol.
//
//	go run ./cmd/mockclient                       # full scenario, one bot
//	go run ./cmd/mockclient -scenario login       # Milestone 1: login gate + ship menu
//	go run ./cmd/mockclient -scenario lobby -stay # Milestone 2: sit in the lobby
//	go run ./cmd/mockclient -scenario quest       # Milestone 3: download a quest
//	go run ./cmd/mockclient -scenario combat -n 4 # fill the combat dashboard
//	go run ./cmd/mockclient -scenario stress -n 50
//	go run ./cmd/mockclient -scenario lobby -stay -card-to Bogo  # guild card to a real client
//
// Character names start with "Bot" so the dashboard can tell them apart.
package main

import (
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"os/signal"
	"sort"
	"sync"
	"time"

	"bogoma/internal/mockclient"
)

var (
	addr      = flag.String("login", "127.0.0.1:9100", "login server address")
	name      = flag.String("name", "BotHunter", "character name (clients >1 get a number suffix)")
	scenario  = flag.String("scenario", "full", "login | lobby | chat | game | quest | combat | full | stress")
	n         = flag.Int("n", 1, "number of concurrent clients")
	ship      = flag.Int("ship", 0, "ship index to pick")
	block     = flag.Int("block", 1, "block number to pick")
	questArg  = flag.String("quest", "", "quest name to start (default: first offered)")
	stay      = flag.Bool("stay", false, "stay connected (chatting/moving) until Ctrl-C")
	join      = flag.String("join", "", "join this existing game (e.g. one a Dreamcast created) instead of creating BotGame")
	quiet     = flag.Bool("q", false, "only print results, not every step")
	cheat     = flag.Bool("cheat", false, "combat: the first client also announces impossible drops (a Saber +99, a duplicated item ID, a drop from every enemy) and a one-hit kill, to see the checks flag them")
	enemyBase = flag.Int("enemy-base", 0, "combat: first enemy number to hit; with disc data, 20 skips Pioneer 2's people and hits real Forest 1 enemies")
	cardTo    = flag.String("card-to", "", "after entering the lobby, send this client's guild card to the player with this name")
)

func main() {
	flag.Parse()
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	if *scenario == "stress" && *n == 1 {
		*n = 20
	}
	stop := make(chan struct{})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	go func() { <-sig; close(stop) }()

	var wg sync.WaitGroup
	var mu sync.Mutex
	failures := 0
	start := time.Now()
	for i := 0; i < *n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			nm := *name
			if *n > 1 {
				nm = fmt.Sprintf("%s%d", *name, i+1)
				if len(nm) > 12 {
					nm = nm[len(nm)-12:]
				}
			}
			if *scenario == "stress" {
				time.Sleep(time.Duration(i) * 20 * time.Millisecond)
			}
			if err := run(i, nm, stop); err != nil {
				log.Printf("[%s] FAILED: %v", nm, err)
				mu.Lock()
				failures++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	log.Printf("%d client(s), %d failure(s), %v", *n, failures, time.Since(start).Round(time.Millisecond))
	if failures > 0 {
		os.Exit(1)
	}
}

func run(i int, nm string, stop chan struct{}) error {
	c := mockclient.New(nm)
	c.EnemyBase = *enemyBase
	c.Class = byte(i % 9)
	c.SectionID = byte(i % 10)
	c.Level = uint32(10 + i*3)
	c.Serial = fmt.Sprintf("%08X", 0x10000000+i)
	c.AccessKey = fmt.Sprintf("%012d", 100000000000+i)
	if *quiet {
		c.Logf = func(string, ...any) {}
	} else {
		c.Logf = func(f string, a ...any) { log.Printf("[%s] "+f, append([]any{nm}, a...)...) }
	}
	defer c.Close()

	shipAddr, err := c.LoginGate(*addr, *ship)
	if err != nil {
		return fmt.Errorf("login gate: %w", err)
	}
	if *scenario == "login" {
		log.Printf("[%s] OK: login gate, ship %q at %s", nm, c.ShipName, shipAddr)
		return nil
	}
	if err := c.EnterShip(shipAddr, *block); err != nil {
		return fmt.Errorf("ship: %w", err)
	}
	log.Printf("[%s] in lobby as client %d with %d other player(s)", nm, c.ClientID, len(c.Lobby)-1)
	c.Chat(fmt.Sprintf("Hello from %s!", nm))
	c.Move(15, float32(10*i), 0, float32(5*i))
	c.Drain(300 * time.Millisecond)
	if *cardTo != "" {
		sendCard(c, nm, *cardTo)
	}

	switch *scenario {
	case "lobby", "chat", "stress":
		if *scenario == "chat" {
			for k := 0; k < 3; k++ {
				c.Chat(fmt.Sprintf("message %d", k+1))
				time.Sleep(200 * time.Millisecond)
			}
		}
		return idle(c, stop)
	}

	// Game-based scenarios. Client 0 creates, others join; with -join, all
	// clients join an existing game.
	game := "BotGame"
	if *join != "" {
		game = *join
		time.Sleep(time.Duration(100*i) * time.Millisecond)
		if err := c.JoinGameByName(game); err != nil {
			return fmt.Errorf("join game: %w", err)
		}
		log.Printf("[%s] joined game %q as client %d", nm, game, c.ClientID)
	} else if i == 0 {
		if err := c.CreateGame(game, 0); err != nil {
			return fmt.Errorf("create game: %w", err)
		}
		log.Printf("[%s] created game %q", nm, game)
	} else {
		time.Sleep(time.Duration(300+100*i) * time.Millisecond)
		if err := c.JoinGameByName(game); err != nil {
			return fmt.Errorf("join game: %w", err)
		}
		log.Printf("[%s] joined game %q", nm, game)
	}
	if *scenario == "game" {
		return idle(c, stop)
	}
	if (*scenario == "quest" || *scenario == "full") && i == 0 && *join == "" {
		// Games in a quest are closed to new players: let the others join first.
		time.Sleep(time.Duration(400+100**n) * time.Millisecond)
		quests, err := c.ListQuests()
		if err != nil {
			return fmt.Errorf("quest list: %w", err)
		}
		cats := make([]string, 0, len(quests))
		for cat := range quests {
			cats = append(cats, cat)
		}
		sort.Strings(cats)
		want := *questArg
		for _, cat := range cats {
			log.Printf("[%s] quest category %q: %v", nm, cat, quests[cat])
			if want == "" && len(quests[cat]) > 0 {
				want = quests[cat][0]
			}
		}
		if want == "" {
			return fmt.Errorf("no quests offered")
		}
		d, err := c.StartQuest(want)
		if err != nil {
			return fmt.Errorf("start quest: %w", err)
		}
		log.Printf("[%s] OK: quest %q downloaded (%d enemies, bin %d bytes, dat %d bytes decompressed)",
			nm, d.Quest.Name, d.Quest.EnemyCount(), len(d.Bin), len(d.Dat))
	}
	if *scenario == "combat" || *scenario == "full" {
		time.Sleep(200 * time.Millisecond)
		c.SimulateCombat(3+i, i%2 == 1)
		log.Printf("[%s] OK: combat simulated", nm)
		if *cheat && i == 0 {
			c.SimulateCheatedDrops(3 + i)
			log.Printf("[%s] OK: cheated drops announced", nm)
		}
	}
	return idle(c, stop)
}

// sendCard sends c's guild card (6x06) to the lobby player named to.
func sendCard(c *mockclient.Client, nm, to string) {
	for _, p := range c.Lobby {
		if p.Name == to && p.ClientID != c.ClientID {
			c.SendGuildCard(p.ClientID, "Sent by mockclient")
			log.Printf("[%s] sent guild card %d to %s (client %d, card %d)", nm, c.GuildCard, to, p.ClientID, p.GuildCard)
			return
		}
	}
	log.Printf("[%s] -card-to: no player named %q in this lobby", nm, to)
}

// idle keeps the client alive when -stay is set, wandering and chatting.
// Each client walks its own smooth loop (a Lissajous curve) so the
// dashboard's match map has realistic trails to draw.
func idle(c *mockclient.Client, stop chan struct{}) error {
	if !*stay {
		c.Drain(300 * time.Millisecond)
		return nil
	}
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	seed := float64(c.ClientID + 1)
	cx, cz := float32(seed*40), float32(-seed*25)
	for k := 1; ; k++ {
		select {
		case <-stop:
			return nil
		case <-t.C:
			a := float64(k) * 0.06
			x := cx + float32(120*math.Sin(a*(1+seed*0.13)))
			z := cz + float32(80*math.Sin(a*(1.7+seed*0.07)+seed))
			c.Move(int16(c.Floor), x, 0, z)
			if k%30 == 0 {
				c.Chat(fmt.Sprintf("still here (%d)", k/2))
			}
			c.Drain(50 * time.Millisecond)
		}
	}
}
