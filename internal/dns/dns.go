// Package dns is a tiny authoritative-only DNS responder.
//
// The Dreamcast looks up hard-coded Sega hostnames when you choose "Online".
// If its DNS server points at this resolver, every PSO hostname resolves to
// the BoGoma host, and the console connects to us instead of Sega's long-dead
// servers. Only A-record queries are answered; anything else gets NOTIMP or
// NXDOMAIN, which is all PSO needs.
//
// # DNS message format (RFC 1035 §4.1), the parts we use
//
//	Header (12 bytes): ID u16 | flags u16 | QDCOUNT | ANCOUNT | NSCOUNT | ARCOUNT
//	Question: QNAME (length-prefixed labels, 0-terminated) | QTYPE u16 | QCLASS u16
//	Answer:   NAME (we use a 0xC00C pointer back to the question) | TYPE | CLASS |
//	          TTL u32 | RDLENGTH u16 | RDATA (4 bytes of IPv4)
//
// All integers are big-endian ("network order"), unlike the PSO protocol.
package dns

import (
	"encoding/binary"
	"errors"
	"log"
	"net"
	"strings"
	"sync"
)

// DefaultHostnames are the Sega/SonicTeam hosts that PSO DC versions are known
// to contact. With CatchAll enabled (the default) every name resolves anyway,
// which is the most robust choice because hostnames differ by region/version.
var DefaultHostnames = []string{
	"pso-us01.sonic.sega.jp",
	"pso-eu01.sonic.sega.jp",
	"pso-jp01.sonic.sega.jp",
	"pso-v2.sonic.sega.jp",
	"master.sonic.sega.co.jp",
	"auth01.dricas.com",
	"game01.dricas.com",
	"pso.dricas.com",
	"psov2.dricas.com",
	"sonic.isao.net",
	"pso20.sonic.isao.net",
	"pso-mp01.sonic.isao.net",
}

// Query is reported to the observer for each request (shown on the dashboard).
type Query struct {
	From     string
	Name     string
	Answered bool
	IP       string
}

// Server answers A queries for matching names with a fixed IPv4 address.
type Server struct {
	mu        sync.RWMutex
	ip        net.IP
	hostnames map[string]bool
	catchAll  bool
	conn      net.PacketConn
	// OnQuery, if set, is called for every query.
	OnQuery func(Query)
}

// New creates a resolver. ip is the address every matching name resolves to.
func New(ip net.IP, hostnames []string, catchAll bool) *Server {
	s := &Server{}
	s.Configure(ip, hostnames, catchAll)
	return s
}

// Configure updates the answer IP and hostname list (used by config hot-reload).
func (s *Server) Configure(ip net.IP, hostnames []string, catchAll bool) {
	m := make(map[string]bool, len(hostnames))
	for _, h := range hostnames {
		m[strings.ToLower(strings.TrimSuffix(h, "."))] = true
	}
	s.mu.Lock()
	s.ip, s.hostnames, s.catchAll = ip.To4(), m, catchAll
	s.mu.Unlock()
}

// ListenAndServe serves on addr (e.g. ":53" or ":5353") until Close.
func (s *Server) ListenAndServe(addr string) error {
	pc, err := net.ListenPacket("udp4", addr)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.conn = pc
	s.mu.Unlock()
	buf := make([]byte, 1500)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		resp, q, err := s.Respond(buf[:n])
		if err != nil {
			log.Printf("dns: bad query from %v: %v", from, err)
			continue
		}
		q.From = from.String()
		if s.OnQuery != nil {
			s.OnQuery(q)
		}
		pc.WriteTo(resp, from)
	}
}

// Close stops the server.
func (s *Server) Close() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.conn != nil {
		return s.conn.Close()
	}
	return nil
}

func (s *Server) matches(name string) bool {
	if s.catchAll {
		return true
	}
	name = strings.ToLower(name)
	if s.hostnames[name] {
		return true
	}
	// Allow "*.example.com" style entries.
	for h := range s.hostnames {
		if strings.HasPrefix(h, "*.") && strings.HasSuffix(name, h[1:]) {
			return true
		}
	}
	return false
}

// parseName decodes a (non-compressed) QNAME starting at off.
func parseName(msg []byte, off int) (string, int, error) {
	var labels []string
	for {
		if off >= len(msg) {
			return "", 0, errors.New("name runs past end")
		}
		l := int(msg[off])
		off++
		if l == 0 {
			break
		}
		if l&0xC0 != 0 {
			return "", 0, errors.New("compressed names not supported in questions")
		}
		if off+l > len(msg) {
			return "", 0, errors.New("label runs past end")
		}
		labels = append(labels, string(msg[off:off+l]))
		off += l
	}
	return strings.Join(labels, "."), off, nil
}

const (
	typeA    = 1
	classIN  = 1
	rcodeNX  = 3
	rcodeNI  = 4
	flagQR   = 0x8000
	flagAA   = 0x0400
	flagRD   = 0x0100
	flagRA   = 0x0080
	ttlSecs  = 60
	hdrSize  = 12
	ptrToQ   = 0xC00C
	ansFixed = 2 + 2 + 2 + 4 + 2 + 4
)

// Respond builds the reply for one query message. It is exported for tests.
func (s *Server) Respond(msg []byte) ([]byte, Query, error) {
	if len(msg) < hdrSize {
		return nil, Query{}, errors.New("short message")
	}
	if binary.BigEndian.Uint16(msg[2:])&flagQR != 0 {
		return nil, Query{}, errors.New("not a query")
	}
	if binary.BigEndian.Uint16(msg[4:]) < 1 {
		return nil, Query{}, errors.New("no question")
	}
	name, end, err := parseName(msg, hdrSize)
	if err != nil {
		return nil, Query{}, err
	}
	if end+4 > len(msg) {
		return nil, Query{}, errors.New("truncated question")
	}
	qtype := binary.BigEndian.Uint16(msg[end:])
	qclass := binary.BigEndian.Uint16(msg[end+2:])
	question := msg[hdrSize : end+4]

	s.mu.RLock()
	ip := s.ip
	ok := s.matches(name)
	s.mu.RUnlock()

	flags := uint16(flagQR | flagAA | flagRA)
	flags |= binary.BigEndian.Uint16(msg[2:]) & flagRD
	answer := ok && qtype == typeA && qclass == classIN && ip != nil
	switch {
	case answer:
	case ok && qtype != typeA:
		// Name exists but we have no records of this type: NOERROR, no answers.
	case !ok:
		flags |= rcodeNX
	default:
		flags |= rcodeNI
	}

	out := make([]byte, 0, hdrSize+len(question)+ansFixed)
	out = binary.BigEndian.AppendUint16(out, binary.BigEndian.Uint16(msg[0:])) // same ID
	out = binary.BigEndian.AppendUint16(out, flags)
	out = binary.BigEndian.AppendUint16(out, 1) // QDCOUNT
	if answer {
		out = binary.BigEndian.AppendUint16(out, 1)
	} else {
		out = binary.BigEndian.AppendUint16(out, 0)
	}
	out = append(out, 0, 0, 0, 0) // NSCOUNT, ARCOUNT
	out = append(out, question...)
	if answer {
		out = binary.BigEndian.AppendUint16(out, ptrToQ)
		out = binary.BigEndian.AppendUint16(out, typeA)
		out = binary.BigEndian.AppendUint16(out, classIN)
		out = binary.BigEndian.AppendUint32(out, ttlSecs)
		out = binary.BigEndian.AppendUint16(out, 4)
		out = append(out, ip...)
	}
	q := Query{Name: name, Answered: answer}
	if answer {
		q.IP = ip.String()
	}
	return out, q, nil
}

// BuildQuery creates an A query (used by tests and the mock client).
func BuildQuery(id uint16, name string) []byte {
	out := make([]byte, hdrSize)
	binary.BigEndian.PutUint16(out[0:], id)
	binary.BigEndian.PutUint16(out[2:], flagRD)
	binary.BigEndian.PutUint16(out[4:], 1)
	for _, l := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		out = append(out, byte(len(l)))
		out = append(out, l...)
	}
	out = append(out, 0, 0, typeA, 0, classIN)
	return out
}

// ParseAnswerIP extracts the first A record from a response we generated.
func ParseAnswerIP(resp []byte) (net.IP, bool) {
	if len(resp) < hdrSize || binary.BigEndian.Uint16(resp[6:]) == 0 {
		return nil, false
	}
	_, end, err := parseName(resp, hdrSize)
	if err != nil || end+4+ansFixed > len(resp) {
		return nil, false
	}
	a := resp[end+4:]
	return net.IPv4(a[12], a[13], a[14], a[15]), true
}
