// Package config holds BoGoma's runtime configuration, persisted as JSON in
// data/server_config.json and hot-reloadable:
//
//   - The dashboard calls Store.Update, which validates, saves to disk and
//     notifies subscribers immediately.
//   - Editing the JSON file by hand also works: Store.Watch polls the file's
//     modification time and reloads it when it changes.
//
// Readers call Store.Get, which returns a deep copy, so a config snapshot can
// be used freely without holding locks.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Network controls listeners. Changes here need a restart (noted in the UI).
type Network struct {
	BindAddress string `json:"bind_address"`
	// AdvertisedIP is the address sent to clients in 0x19 redirects and DNS
	// answers. Empty = auto-detect (the local address of each connection for
	// redirects; the first non-loopback IPv4 for DNS).
	AdvertisedIP  string   `json:"advertised_ip"`
	LoginPorts    []int    `json:"login_ports"`
	ShipPort      int      `json:"ship_port"`
	DashboardAddr string   `json:"dashboard_addr"`
	DNSEnabled    bool     `json:"dns_enabled"`
	DNSAddr       string   `json:"dns_addr"`
	DNSCatchAll   bool     `json:"dns_catch_all"`
	DNSHostnames  []string `json:"dns_hostnames"`
}

// Welcome is the text players see. '$C<n>' sequences are PSO colour codes.
type Welcome struct {
	// Banner is shown in a large message box right after login (command 0x1A).
	Banner string `json:"banner"`
	// ShipInfo is shown when the cursor rests on a ship (command 0x11).
	ShipInfo string `json:"ship_info"`
	// LobbyGreeting is shown in a small box when entering a lobby (0x01).
	LobbyGreeting string `json:"lobby_greeting"`
	// TickerMessage scrolls across the lobby (0xB0); empty disables it.
	TickerMessage string `json:"ticker_message"`
	// ShowBannerOnLogin toggles the 0x1A banner (some setups prefer only the menu).
	ShowBannerOnLogin bool `json:"show_banner_on_login"`
}

// Ship is one entry of the ship select menu.
type Ship struct {
	Name   string   `json:"name"`
	Blocks []string `json:"blocks"`
}

// QuestOffer controls whether a quest is offered at the Hunter's Guild counter.
type QuestOffer struct {
	ID       string `json:"id"`
	Enabled  bool   `json:"enabled"`
	Category string `json:"category"`
}

// Gameplay multipliers. NOTE: on PSO v2 the client computes EXP and meseta
// itself; the server stores these values and uses them where it controls the
// outcome (quest rewards, telemetry projections). See docs.
type Gameplay struct {
	EXPRate       float64 `json:"exp_rate"`
	MesetaRate    float64 `json:"meseta_rate"`
	RareDropBoost bool    `json:"rare_drop_boost"`
	// AllowCheats enables the newserv-style debug chat commands in games:
	// "$warp <floor>" and "$unlock" (open every fence and door on the floor).
	// Handy for tests that need to reach enemies fast; turn it off for play.
	AllowCheats bool `json:"allow_cheats"`
}

// Recording limits how much of data/sessions is kept. Old recordings are
// deleted at startup and every hour; games still being recorded never are.
type Recording struct {
	// KeepDays deletes recordings older than this many days (0: keep forever).
	KeepDays int `json:"keep_days"`
	// MaxMB deletes the oldest recordings while they take more than this many
	// megabytes in total (0: no limit).
	MaxMB int `json:"max_mb"`
}

// Config is the whole configuration document.
type Config struct {
	ServerName        string        `json:"server_name"`
	Network           Network       `json:"network"`
	Welcome           Welcome       `json:"welcome"`
	Ships             []Ship        `json:"ships"`
	LobbiesPerBlock   int           `json:"lobbies_per_block"`
	Quests            []QuestOffer  `json:"quests"`
	Gameplay          Gameplay      `json:"gameplay"`
	Recording         Recording     `json:"recording"`
	AllowUnregistered bool          `json:"allow_unregistered"`
	PacketLogSize     int           `json:"packet_log_size"`
	Observability     Observability `json:"observability"`
}

// Observability configures the synthetic probe, its service level
// objectives and trace export (internal/obs).
type Observability struct {
	// ProbeMinutes is how often the synthetic client logs in; 0 turns the
	// probe off.
	ProbeMinutes int `json:"probe_minutes"`
	// SLOSuccessPercent is the share of probes that should succeed.
	SLOSuccessPercent float64 `json:"slo_success_percent"`
	// SLOLatencyMS is how fast a probe should reach the lobby.
	SLOLatencyMS int `json:"slo_latency_ms"`
	// OTLPEndpoint receives traces as OTLP/HTTP JSON, e.g.
	// http://localhost:4318/v1/traces; empty keeps them on the dashboard only.
	OTLPEndpoint string `json:"otlp_endpoint"`
}

// Default returns a configuration that works out of the box.
func Default() Config {
	return Config{
		ServerName: "BoGoma",
		Network: Network{
			BindAddress:   "0.0.0.0",
			LoginPorts:    []int{9000, 9001, 9100, 9200, 9201},
			ShipPort:      5110,
			DashboardAddr: ":8080",
			DNSEnabled:    true,
			DNSAddr:       ":5353",
			DNSCatchAll:   true,
			DNSHostnames:  nil,
		},
		Welcome: Welcome{
			Banner:            "$C6Welcome to BoGoma!$C7\n\nAn educational PSO Ver.2 server written in Go.\nPress a button to continue.",
			ShipInfo:          "$C2BoGoma$C7\nHome of the Booma.",
			LobbyGreeting:     "$C6Welcome to Pioneer 2, hunter.",
			TickerMessage:     "BoGoma: watch the live dashboard on port 8080",
			ShowBannerOnLogin: true,
		},
		Ships: []Ship{
			{Name: "Ship01-Booma", Blocks: []string{"BLOCK01", "BLOCK02"}},
		},
		LobbiesPerBlock: 15,
		Quests: []QuestOffer{
			{ID: "bogoma-forest-patrol", Enabled: true, Category: "Retrieval"},
			{ID: "bogoma-booma-hunt", Enabled: true, Category: "Extermination"},
		},
		Gameplay:          Gameplay{EXPRate: 1, MesetaRate: 1, AllowCheats: true},
		Recording:         Recording{KeepDays: 30, MaxMB: 1024},
		AllowUnregistered: true,
		PacketLogSize:     500,
		Observability:     Observability{ProbeMinutes: 5, SLOSuccessPercent: 99, SLOLatencyMS: 1000},
	}
}

// Validate fixes up or rejects obviously broken values.
func (c *Config) Validate() error {
	if len(c.Ships) == 0 {
		return errors.New("at least one ship is required")
	}
	for i := range c.Ships {
		if c.Ships[i].Name == "" {
			return fmt.Errorf("ship %d has no name", i+1)
		}
		if len(c.Ships[i].Blocks) == 0 {
			c.Ships[i].Blocks = []string{"BLOCK01"}
		}
		if len(c.Ships[i].Name) > 15 {
			return fmt.Errorf("ship name %q is longer than 15 characters (the menu field is 16 bytes)", c.Ships[i].Name)
		}
		for _, b := range c.Ships[i].Blocks {
			if len(b) > 15 {
				return fmt.Errorf("block name %q is longer than 15 characters", b)
			}
		}
	}
	if c.LobbiesPerBlock <= 0 || c.LobbiesPerBlock > 15 {
		c.LobbiesPerBlock = 15
	}
	if c.Gameplay.EXPRate <= 0 {
		c.Gameplay.EXPRate = 1
	}
	if c.Gameplay.MesetaRate <= 0 {
		c.Gameplay.MesetaRate = 1
	}
	if c.Recording.KeepDays < 0 {
		c.Recording.KeepDays = 0
	}
	if c.Recording.MaxMB < 0 {
		c.Recording.MaxMB = 0
	}
	if c.PacketLogSize <= 0 {
		c.PacketLogSize = 500
	}
	if len(c.Network.LoginPorts) == 0 {
		c.Network.LoginPorts = Default().Network.LoginPorts
	}
	if c.Network.ShipPort == 0 {
		c.Network.ShipPort = 5110
	}
	o := &c.Observability
	if o.ProbeMinutes < 0 {
		o.ProbeMinutes = 0
	}
	if o.SLOSuccessPercent <= 0 || o.SLOSuccessPercent >= 100 {
		o.SLOSuccessPercent = 99
	}
	if o.SLOLatencyMS <= 0 {
		o.SLOLatencyMS = 1000
	}
	if o.OTLPEndpoint != "" && !strings.HasPrefix(o.OTLPEndpoint, "http://") && !strings.HasPrefix(o.OTLPEndpoint, "https://") {
		return fmt.Errorf("observability.otlp_endpoint must be an http:// or https:// URL")
	}
	return nil
}

func (c Config) clone() Config {
	b, _ := json.Marshal(c)
	var out Config
	json.Unmarshal(b, &out)
	return out
}

// QuestOffer returns the offer for a quest ID (and whether it exists).
func (c Config) QuestOffer(id string) (QuestOffer, bool) {
	for _, q := range c.Quests {
		if q.ID == id {
			return q, true
		}
	}
	return QuestOffer{}, false
}

// Store is the thread-safe, persistent holder of the live configuration.
type Store struct {
	mu      sync.RWMutex
	path    string
	cfg     Config
	modTime time.Time
	subs    []func(Config)
}

// Load reads path, creating it with defaults if it doesn't exist.
func Load(path string) (*Store, error) {
	s := &Store{path: path}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.cfg = Default()
		if err := s.save(); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		cfg := Default()
		if err := json.Unmarshal(data, &cfg); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if err := cfg.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		s.cfg = cfg
		if st, err := os.Stat(path); err == nil {
			s.modTime = st.ModTime()
		}
	}
	return s, nil
}

// NewMemory creates a store that is not backed by a file (tests).
func NewMemory(c Config) *Store { return &Store{cfg: c} }

// Get returns a copy of the current configuration.
func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.clone()
}

// Subscribe registers a callback run (synchronously) after every change.
func (s *Store) Subscribe(fn func(Config)) {
	s.mu.Lock()
	s.subs = append(s.subs, fn)
	s.mu.Unlock()
}

// Update applies fn to a copy of the config; if the result validates it is
// saved and published.
func (s *Store) Update(fn func(*Config) error) (Config, error) {
	s.mu.Lock()
	next := s.cfg.clone()
	if err := fn(&next); err != nil {
		s.mu.Unlock()
		return s.cfg.clone(), err
	}
	if err := next.Validate(); err != nil {
		s.mu.Unlock()
		return s.cfg.clone(), err
	}
	s.cfg = next
	err := s.save()
	subs := append([]func(Config){}, s.subs...)
	snapshot := s.cfg.clone()
	s.mu.Unlock()
	for _, fn := range subs {
		fn(snapshot)
	}
	return snapshot, err
}

// save writes the config atomically. Caller holds mu (or is constructing).
func (s *Store) save() error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	if st, err := os.Stat(s.path); err == nil {
		s.modTime = st.ModTime()
	}
	return nil
}

// Watch polls the file for external edits until stop is closed.
func (s *Store) Watch(interval time.Duration, stop <-chan struct{}) {
	if s.path == "" {
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		st, err := os.Stat(s.path)
		if err != nil {
			continue
		}
		s.mu.RLock()
		changed := st.ModTime().After(s.modTime)
		s.mu.RUnlock()
		if !changed {
			continue
		}
		data, err := os.ReadFile(s.path)
		if err != nil {
			continue
		}
		cfg := Default()
		if err := json.Unmarshal(data, &cfg); err != nil {
			log.Printf("config: ignoring invalid edit to %s: %v", s.path, err)
			s.mu.Lock()
			s.modTime = st.ModTime()
			s.mu.Unlock()
			continue
		}
		if _, err := s.Update(func(c *Config) error { *c = cfg; return nil }); err != nil {
			log.Printf("config: rejected edit to %s: %v", s.path, err)
		} else {
			log.Printf("config: reloaded %s", s.path)
		}
	}
}
