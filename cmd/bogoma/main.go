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
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"bogoma/internal/config"
	"bogoma/internal/dashboard"
	"bogoma/internal/dns"
	"bogoma/internal/quest"
	"bogoma/internal/server"
	"bogoma/internal/world"
)

func main() {
	dataDir := flag.String("data", "data", "directory holding server_config.json and quests/")
	verbose := flag.Bool("verbose", false, "log every decoded packet (command, flag, size, hex)")
	dnsAddr := flag.String("dns", "", "override DNS listen address (e.g. :53); empty uses config")
	noDNS := flag.Bool("no-dns", false, "disable the built-in DNS server")
	dashAddr := flag.String("dashboard", "", "override dashboard listen address (e.g. :8080)")
	advertise := flag.String("ip", "", "override the IP address sent to clients and returned by DNS")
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
	srv := server.New(store, w, catalog)
	srv.Verbose = *verbose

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
	if set, err := avatar.Open(os.DirFS(filepath.Join(*dataDir, "models"))); err == nil {
		dash.SetAvatars(set)
		log.Printf("character models loaded from %s", filepath.Join(*dataDir, "models"))
	}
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
	log.Print("bye")
}

func printBanner(srv *server.Server, cfg config.Config, ip net.IP) {
	fmt.Println("─────────────────────────────────────────────")
	fmt.Printf(" BoGoma · %s\n", cfg.ServerName)
	for _, a := range srv.Listeners() {
		fmt.Printf("   listening %s\n", a)
	}
	fmt.Printf("   advertised IP for Dreamcast: %v\n", ip)
	fmt.Printf("   dashboard:  http://localhost%s\n", cfg.Network.DashboardAddr)
	fmt.Println("─────────────────────────────────────────────")
}
