// Command bogoma runs the BoGoma PSO Ver.2 (Dreamcast) server: login gate,
// ship/block/lobby/game server, optional DNS redirector and the live
// dashboard on :8080.
//
//	go run ./cmd/bogoma                 # defaults, creates data/server_config.json
//	go run ./cmd/bogoma -verbose        # print every decoded packet
//	sudo go run ./cmd/bogoma -dns :53   # answer the Dreamcast's DNS on the real port
package main

import (
	"bogoma/internal/avatar"
	"bogoma/internal/bots"
	"bogoma/internal/gamedata"
	"bogoma/internal/obs"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"bogoma/internal/config"
	"bogoma/internal/dashboard"
	"bogoma/internal/dns"
	"bogoma/internal/quest"
	"bogoma/internal/recording"
	"bogoma/internal/server"
	"bogoma/internal/stats"
	"bogoma/internal/world"
)

func main() {
	dataDir := flag.String("data", "data", "directory holding server_config.json and quests/")
	verbose := flag.Bool("verbose", false, "log every decoded packet (command, flag, size, hex)")
	dnsAddr := flag.String("dns", "", "override DNS listen address (e.g. :53); empty uses config")
	noDNS := flag.Bool("no-dns", false, "disable the built-in DNS server")
	record := flag.Bool("record", true, "save every packet to <data>/sessions, one file per game (the Session history tab replays them)")
	dashAddr := flag.String("dashboard", "", "override dashboard listen address (e.g. :8080)")
	advertise := flag.String("ip", "", "override the IP address sent to clients and returned by DNS")
	discPath := flag.String("disc", "", "your PSO disc image (.cdi/.gdi/.iso): builds floor plans and character portraits into -data (default: the only image in roms/, when -data has none yet)")
	screenDisplay := flag.String("screen", "", "X display the emulator runs on (e.g. :99): the dashboard's Watch tab streams it (needs ffmpeg)")
	flag.Parse()

	log.SetFlags(log.Ltime | log.Lmicroseconds)
	if err := os.MkdirAll(filepath.Join(*dataDir, "quests"), 0o755); err != nil {
		log.Fatal(err)
	}
	store, err := config.Load(filepath.Join(*dataDir, "server_config.json"))
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if *dnsAddr != "" || *noDNS || *dashAddr != "" || *advertise != "" {
		// Command-line overrides are saved back to server_config.json so the
		// file stays the single source of truth for the running server.
		_, err := store.Update(func(c *config.Config) error {
			if *dnsAddr != "" {
				c.Network.DNSAddr, c.Network.DNSEnabled = *dnsAddr, true
			}
			if *noDNS {
				c.Network.DNSEnabled = false
			}
			if *dashAddr != "" {
				c.Network.DashboardAddr = *dashAddr
			}
			if *advertise != "" {
				c.Network.AdvertisedIP = *advertise
			}
			return nil
		})
		if err != nil {
			log.Fatalf("config: %v", err)
		}
	}
	cfg := store.Get()

	catalog, errs := quest.NewCatalog(filepath.Join(*dataDir, "quests"))
	for _, e := range errs {
		log.Printf("quests: %v", e)
	}
	w := world.New(cfg.PacketLogSize)
	if w.GuildCards, err = world.LoadGuildCards(filepath.Join(*dataDir, "guild_cards.json")); err != nil {
		log.Fatalf("guild cards: %v", err)
	}
	var items atomic.Pointer[gamedata.Catalog]
	if w.Stats, err = stats.Open(filepath.Join(*dataDir, "players"), items.Load, 30*time.Second); err != nil {
		log.Fatalf("player stats: %v", err)
	}
	if *record {
		if w.Recorder, err = recording.Open(filepath.Join(*dataDir, "sessions"), 2*time.Second); err != nil {
			log.Fatalf("recordings: %v", err)
		}
		go pruneRecordings(w.Recorder, store)
	}
	srv := server.New(store, w, catalog)
	srv.Verbose = *verbose
	botDefs, err := bots.Open(filepath.Join(*dataDir, "bots.json"))
	if err != nil {
		log.Fatalf("bots: %v", err)
	}
	botDefs.Catalog = items.Load
	botDefs.Library, err = bots.OpenLibrary(filepath.Join(*dataDir, "bot_items.json"))
	if err != nil {
		log.Fatalf("item library: %v", err)
	}
	botDefs.Library.Catalog = items.Load
	botRunner := srv.NewBots(botDefs)
	botRunner.Catalog = items.Load

	// Mirror server log lines to the terminal.
	logCh, unsub := w.Broker.Subscribe(512)
	defer unsub()
	go func() {
		for ev := range logCh {
			if ev.Type == world.EvLog {
				log.Print(ev.Data)
			}
		}
	}()

	if err := srv.Start(); err != nil {
		log.Fatalf("server: %v", err)
	}
	go botRunner.Run()

	// DNS
	var resolver *dns.Server
	dnsIP := func(c config.Config) net.IP {
		if ip := net.ParseIP(c.Network.AdvertisedIP); ip != nil {
			return ip
		}
		return server.DetectLANIP()
	}
	if cfg.Network.DNSEnabled {
		resolver = dns.New(dnsIP(cfg), cfg.Network.DNSHostnames, cfg.Network.DNSCatchAll)
		resolver.OnQuery = func(q dns.Query) { w.Broker.Publish(world.EvDNS, q) }
		go func() {
			if err := resolver.ListenAndServe(cfg.Network.DNSAddr); err != nil {
				log.Printf("dns: %v (run with -no-dns, or use a port you may bind; port 53 needs root/CAP_NET_BIND_SERVICE)", err)
			}
		}()
		log.Printf("dns: answering PSO hostnames on %s with %v", cfg.Network.DNSAddr, dnsIP(cfg))
	}
	store.Subscribe(func(c config.Config) {
		if resolver != nil {
			resolver.Configure(dnsIP(c), c.Network.DNSHostnames, c.Network.DNSCatchAll)
		}
		log.Printf("config: reloaded (ships=%d, quests offered=%d)", len(c.Ships), len(c.Quests))
	})

	// Dashboard
	dash := dashboard.New(store, w, catalog)
	dash.SetMapsDir(filepath.Join(*dataDir, "maps"))
	dash.SetScreen(*screenDisplay)
	dash.SetStats(w.Stats, *dataDir)
	dash.SetBots(botRunner)

	// Observability: traces go to the configured OTLP endpoint (if any) and
	// a synthetic client logs in on a timer (internal/obs).
	obs.Tracing.Endpoint = func() string { return store.Get().Observability.OTLPEndpoint }
	prober := &obs.Prober{
		Path: filepath.Join(*dataDir, "probes.jsonl"),
		Interval: func() time.Duration {
			return time.Duration(store.Get().Observability.ProbeMinutes) * time.Minute
		},
		LoginAddr: func() string { return probeAddr(store.Get()) },
		Targets: func() (float64, int) {
			o := store.Get().Observability
			return o.SLOSuccessPercent, o.SLOLatencyMS
		},
	}
	if err := prober.Load(); err != nil {
		log.Printf("probe results: %v", err)
	}
	dash.SetProber(prober)
	probeStop := make(chan struct{})
	go prober.Loop(probeStop)
	// A first extraction reads the whole disc image (seconds, or a minute on
	// a slow disk), so it runs alongside the servers starting up.
	go func() {
		loadGameData(*discPath, *dataDir)
		if set, err := avatar.Open(os.DirFS(filepath.Join(*dataDir, "models"))); err == nil {
			dash.SetAvatars(set)
			log.Printf("character models loaded from %s", filepath.Join(*dataDir, "models"))
		}
		if c, err := gamedata.LoadCatalog(*dataDir); err == nil {
			items.Store(c)
			dash.SetCatalog(c)
			w.SetCatalog(c)
		}
		if b, err := gamedata.LoadBestiary(*dataDir); err == nil {
			w.SetBestiary(b)
			dash.SetBestiary(b)
			log.Printf("item and enemy names loaded (%d enemy layouts)", len(b.Sets))
		}
		if s, err := gamedata.LoadEnemyStats(*dataDir); err == nil {
			w.SetEnemyStats(s)
		}
		if l, err := gamedata.LoadLoot(*dataDir); err == nil {
			dash.SetLoot(l)
			log.Printf("drop tables loaded (%d difficulty/Section ID tables)", len(l.Tables))
		}
	}()
	httpSrv := &http.Server{Addr: cfg.Network.DashboardAddr, Handler: dash, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("dashboard: %v", err)
		}
	}()

	// Hot reload of hand edits to server_config.json.
	stop := make(chan struct{})
	go store.Watch(time.Second, stop)

	printBanner(srv, cfg, dnsIP(cfg))

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	s := <-sig
	log.Printf("received %v, shutting down…", s)
	close(stop)
	close(probeStop)
	httpSrv.Close()
	if resolver != nil {
		resolver.Close()
	}
	done := make(chan struct{})
	go func() { srv.Shutdown(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		log.Print("shutdown timed out")
	}
	w.Recorder.Close()
	if err := w.Stats.Close(); err != nil {
		log.Printf("player stats: %v", err)
	}
	log.Print("bye")
}

func printBanner(srv *server.Server, cfg config.Config, ip net.IP) {
	fmt.Println("─────────────────────────────────────────────")
	fmt.Printf(" BoGoma · %s\n", cfg.ServerName)
	for _, a := range srv.Listeners() {
		fmt.Printf("   listening %s\n", a)
	}
	fmt.Printf("   advertised IP for Dreamcast: %v\n", ip)
	fmt.Printf("   dashboard:  %s\n", dashboardURL(cfg.Network.DashboardAddr))
	fmt.Println("─────────────────────────────────────────────")
}

// loadGameData extracts floor plans and character models from the user's
// disc image into dataDir when needed: with -disc, unless dataDir already
// holds this disc's data; without, from the only image in roms/ when
// dataDir has none yet. Failure is not fatal: the dashboard then draws
// sketches and asks for calibration.
func loadGameData(discPath, dataDir string) {
	if discPath == "" {
		if st, ok := gamedata.ReadStamp(dataDir); ok {
			// An older extractor's data: redo it if the same image is
			// still in roms/.
			again := filepath.Join("roms", st.Disc)
			if _, err := os.Stat(again); st.Version >= gamedata.Version || err != nil {
				log.Printf("game data from %s (volume %q)", st.Disc, st.Volume)
				if st.Version < gamedata.Version {
					log.Printf("game data is from an older BoGoma: start with -disc path/to/%s to add item and enemy data", st.Disc)
				}
				return
			}
			log.Printf("updating game data from %s", again)
			discPath = again
		}
	}
	if discPath == "" {
		if discPath = gamedata.FindDisc("roms"); discPath == "" {
			log.Printf("no game data: start with -disc path/to/your/pso.cdi for floor plans and character portraits")
			return
		}
		log.Printf("found disc image %s, extracting game data", discPath)
	}
	if _, err := gamedata.Ensure(discPath, dataDir, log.Printf); err != nil {
		log.Printf("game data: %v", err)
	}
}

// dashboardURL turns a listen address (":8080", "127.0.0.1:8080") into a URL.
func dashboardURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// pruneRecordings applies the recording retention limits (config
// "recording") now and then every hour. The limits are read each time, so
// changing them on the dashboard takes effect at the next pass.
func pruneRecordings(r *recording.Recorder, store *config.Store) {
	for {
		lim := store.Get().Recording
		keep := time.Duration(lim.KeepDays) * 24 * time.Hour
		removed, err := r.Prune(keep, int64(lim.MaxMB)<<20)
		if err != nil {
			log.Printf("recordings: pruning: %v", err)
		}
		if len(removed) > 0 {
			var bytes int64
			for _, in := range removed {
				bytes += in.Size
			}
			log.Printf("recordings: deleted %d old recordings (%.1f MB; limits: %d days, %d MB)", len(removed), float64(bytes)/(1<<20), lim.KeepDays, lim.MaxMB)
		}
		time.Sleep(time.Hour)
	}
}

// probeAddr is the login gate address the synthetic probe dials: the first
// login port on this machine.
func probeAddr(c config.Config) string {
	host := c.Network.BindAddress
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	port := 9000
	if len(c.Network.LoginPorts) > 0 {
		port = c.Network.LoginPorts[0]
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}
