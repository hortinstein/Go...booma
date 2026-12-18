// Package server implements the PSO v2 TCP servers:
//
//   - the LOGIN GATE (ports 9000/9001/9100/9200/9201, the ports the Dreamcast
//     client has hard-coded): welcome + encryption (0x17), license check (0x9A),
//     login (0x9D), welcome banner and ship select menu, then a 0x19 redirect.
//   - one SHIP server per configured ship (ship_port + index): login again
//     (0x02 / 0x9D), character data (0x95 -> 0x61), block menu, lobbies,
//     chat, game rooms, quests and subcommand forwarding.
//
// See docs/PROTOCOL_WALKTHROUGH.md for a step-by-step map of the lifecycle.
package server

import (
	crand "crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"bogoma/internal/config"
	"bogoma/internal/protocol"
	"bogoma/internal/quest"
	"bogoma/internal/world"
)

// Server owns the listeners and shared state.
type Server struct {
	Config *config.Store
	World  *world.World
	Quests *quest.Catalog
	// Verbose logs every decoded packet to the terminal (useful for Milestone 1).
	Verbose bool
	// Bots runs the server-side bots (nil: none); see NewBots.
	Bots *Bots

	mu        sync.Mutex
	listeners []net.Listener
	sessions  map[*Session]struct{}
	wg        sync.WaitGroup
	closing   bool
}

// New creates a server.
func New(cfg *config.Store, w *world.World, q *quest.Catalog) *Server {
	return &Server{Config: cfg, World: w, Quests: q, sessions: map[*Session]struct{}{}}
}

// Kind of listener.
type Kind int

const (
	KindLogin Kind = iota
	KindShip
)

// Start opens all listeners from the current config.
func (s *Server) Start() error {
	cfg := s.Config.Get()
	bind := cfg.Network.BindAddress
	for _, port := range cfg.Network.LoginPorts {
		if err := s.listen(fmt.Sprintf("%s:%d", bind, port), KindLogin, -1); err != nil {
			return err
		}
	}
	// Open a listener for each ship. We open a few spare ports so ships added
	// live from the dashboard work without a restart.
	for i := 0; i < len(cfg.Ships)+3; i++ {
		if err := s.listen(fmt.Sprintf("%s:%d", bind, cfg.Network.ShipPort+i), KindShip, i); err != nil {
			return err
		}
	}
	go s.pinger()
	return nil
}

func (s *Server) listen(addr string, kind Kind, ship int) error {
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	s.mu.Lock()
	s.listeners = append(s.listeners, ln)
	s.mu.Unlock()
	what := "login gate"
	if kind == KindShip {
		what = fmt.Sprintf("ship %d", ship+1)
	}
	log.Printf("server: %s listening on %s", what, ln.Addr())
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				if errors.Is(err, net.ErrClosed) {
					return
				}
				log.Printf("server: accept: %v", err)
				time.Sleep(100 * time.Millisecond)
				continue
			}
			go s.serve(c, kind, ship)
		}
	}()
	return nil
}

// Addr returns the address of the first listener of the given port (tests).
func (s *Server) Listeners() []net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []net.Addr
	for _, l := range s.listeners {
		out = append(out, l.Addr())
	}
	return out
}

// Shutdown closes listeners and disconnects all clients.
func (s *Server) Shutdown() {
	s.mu.Lock()
	s.closing = true
	for _, l := range s.listeners {
		l.Close()
	}
	sessions := make([]*Session, 0, len(s.sessions))
	for sess := range s.sessions {
		sessions = append(sessions, sess)
	}
	s.mu.Unlock()
	for _, sess := range sessions {
		sess.conn.Close()
	}
	s.wg.Wait()
}

// pinger sends 0x1D to every client every 15 s so dead connections are
// detected and NAT mappings stay alive. The client answers with 1D, which
// measures the round trip (world/net.go).
func (s *Server) pinger() {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for range t.C {
		s.mu.Lock()
		if s.closing {
			s.mu.Unlock()
			return
		}
		var list []*Session
		for sess := range s.sessions {
			list = append(list, sess)
		}
		s.mu.Unlock()
		for _, sess := range list {
			s.World.PingSent(sess.player)
			sess.Send(protocol.CmdPing, 0, nil)
		}
	}
}

func randomKey() uint32 {
	var b [4]byte
	crand.Read(b[:])
	return binary.LittleEndian.Uint32(b[:])
}

// advertisedIP chooses the address put in 0x19 redirects: the configured
// value, else the local address the client reached us on (which is correct
// behind NAT and for emulators on the same host).
func (s *Server) advertisedIP(c net.Conn) net.IP {
	if ip := net.ParseIP(s.Config.Get().Network.AdvertisedIP); ip != nil {
		return ip
	}
	if ta, ok := c.LocalAddr().(*net.TCPAddr); ok && ta.IP.To4() != nil && !ta.IP.IsUnspecified() {
		return ta.IP
	}
	return net.IPv4(127, 0, 0, 1)
}

// DetectLANIP returns the first non-loopback IPv4 address (for DNS answers).
func DetectLANIP() net.IP {
	addrs, err := net.InterfaceAddrs()
	if err == nil {
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
				return n.IP.To4()
			}
		}
	}
	return net.IPv4(127, 0, 0, 1)
}

func (s *Server) serve(c net.Conn, kind Kind, ship int) {
	sess := newSession(s, c, kind, ship)
	s.mu.Lock()
	s.sessions[sess] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.sessions, sess)
		s.mu.Unlock()
	}()
	sess.run()
}

// logf publishes a line to the log stream (dashboard; cmd/bogoma mirrors it
// to the terminal).
func (s *Server) logf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	s.World.Broker.Publish(world.EvLog, msg)
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' {
			return -1
		}
		return r
	}, s)
}
