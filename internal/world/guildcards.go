package world

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Guild card numbers
//
// A PSO Ver.2 client doesn't keep its guild card number between boots: every
// login gate 9D says "unassigned" (0x0000FFFF) and the server hands one out
// with 04. Other players, though, keep that number in the guild cards saved on
// their memory cards. So the same character must get the same number every
// time, across server restarts, and two characters must never share one.
//
// The number is derived from what the client sends in 9D:
//
//	serial number, access key, console hardware ID, character name
//
// hashed with HMAC-SHA256 under a random per-server secret. The secret keeps
// the number from revealing the serial (newserv uses the serial itself as the
// number, so anyone holding your guild card can read your serial). The name
// separates characters on one license and players sharing a community serial.
// The hardware ID separates consoles that share a serial and a name.
//
// Numbers fall in [GuildCardMin, GuildCardMax] (8 digits, like Sega's). If
// two identities hash to the same number, the later one takes the next free
// number. Assignments are saved, so that choice is stable too.

const (
	GuildCardMin = 10000000
	GuildCardMax = 99999999
)

// GuildCardIdentity is the reproducible metadata a client sends in 9D.
type GuildCardIdentity struct {
	Serial    string
	AccessKey string
	Hardware  uint64
	Name      string
}

// GuildCardRegistry assigns guild card numbers and remembers them.
type GuildCardRegistry struct {
	mu     sync.Mutex
	path   string // "" keeps everything in memory (tests)
	secret []byte
	byID   map[string]uint32 // identity key -> number
	owner  map[uint32]string // number -> identity key
}

type guildCardFile struct {
	Version     int               `json:"version"`
	Secret      string            `json:"secret"`      // hex; keep private
	Assignments map[string]uint32 `json:"assignments"` // identity key (an HMAC, not the serial) -> number
}

// NewGuildCardRegistry returns an in-memory registry with a random secret.
func NewGuildCardRegistry() *GuildCardRegistry {
	r := &GuildCardRegistry{byID: map[string]uint32{}, owner: map[uint32]string{}}
	r.secret = make([]byte, 32)
	if _, err := rand.Read(r.secret); err != nil {
		panic(err)
	}
	return r
}

// LoadGuildCards opens (or creates) the registry file, e.g.
// data/guild_cards.json.
func LoadGuildCards(path string) (*GuildCardRegistry, error) {
	r := NewGuildCardRegistry()
	r.path = path
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return r, r.saveLocked()
	}
	if err != nil {
		return nil, err
	}
	var f guildCardFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if r.secret, err = hex.DecodeString(f.Secret); err != nil || len(r.secret) < 16 {
		return nil, fmt.Errorf("%s: bad secret", path)
	}
	for id, gc := range f.Assignments {
		r.byID[id] = gc
		r.owner[gc] = id
	}
	return r, nil
}

// Assign returns the identity's number, assigning (and saving) one if new.
// The number is always returned; err reports only a failure to save it.
func (r *GuildCardRegistry) Assign(id GuildCardIdentity) (uint32, error) {
	key, start := r.hash(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if gc, ok := r.byID[key]; ok {
		return gc, nil
	}
	gc := start
	for {
		if _, taken := r.owner[gc]; !taken {
			break
		}
		if gc++; gc > GuildCardMax {
			gc = GuildCardMin
		}
		if gc == start {
			return 0, errors.New("guild card numbers exhausted")
		}
	}
	r.byID[key], r.owner[gc] = gc, key
	return gc, r.saveLocked()
}

// hash returns the identity key and the preferred number.
func (r *GuildCardRegistry) hash(id GuildCardIdentity) (string, uint32) {
	m := hmac.New(sha256.New, r.secret)
	var hw [8]byte
	binary.BigEndian.PutUint64(hw[:], id.Hardware)
	for _, part := range [][]byte{[]byte(id.Serial), []byte(id.AccessKey), hw[:], []byte(strings.TrimSpace(id.Name))} {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(part))) // length-prefix so fields can't run together
		m.Write(n[:])
		m.Write(part)
	}
	sum := m.Sum(nil)
	span := uint64(GuildCardMax - GuildCardMin + 1)
	return hex.EncodeToString(sum[:16]), uint32(GuildCardMin + binary.BigEndian.Uint64(sum[16:24])%span)
}

func (r *GuildCardRegistry) saveLocked() error {
	if r.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(guildCardFile{Version: 1, Secret: hex.EncodeToString(r.secret), Assignments: r.byID}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return err
	}
	tmp := r.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.path)
}
