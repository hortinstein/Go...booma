package world

import (
	"sync"
	"time"
)

// Event is published on every interesting state change. The dashboard turns
// these into Server-Sent Events, so Type doubles as the SSE event name.
type Event struct {
	Type string    `json:"type"`
	Time time.Time `json:"time"`
	Data any       `json:"data"`
}

// Event types.
const (
	EvSession   = "session"   // connect / disconnect / stage change
	EvCharacter = "character" // character data received or changed
	EvChat      = "chat"      // chat line
	EvGuildCard = "guildcard" // guild card sent
	EvCombat    = "combat"    // damage / kill / death
	EvRoom      = "room"      // lobby/game membership changed
	EvPacket    = "packet"    // packet log entry (only when packet log streaming is on)
	EvConfig    = "config"    // configuration changed
	EvQuest     = "quest"     // quest catalog changed / quest started
	EvDNS       = "dns"       // DNS query answered
	EvLog       = "log"       // human-readable server log line
	EvNarration = "narration" // a line in the Watch tab: what whoever drives the emulator is doing
	EvJev       = "jev"       // a decision of the Jev harness (internal/jev, cmd/jevbot)
)

// Broker is a minimal pub/sub hub. Subscribers get a buffered channel; slow
// subscribers drop events instead of blocking the game server.
type Broker struct {
	mu   sync.Mutex
	subs map[chan Event]struct{}
}

func NewBroker() *Broker { return &Broker{subs: map[chan Event]struct{}{}} }

// Subscribe returns a channel of events and a function to unsubscribe.
func (b *Broker) Subscribe(buffer int) (<-chan Event, func()) {
	ch := make(chan Event, buffer)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		if _, ok := b.subs[ch]; ok {
			delete(b.subs, ch)
			close(ch)
		}
		b.mu.Unlock()
	}
}

// Publish delivers an event to every subscriber without blocking.
func (b *Broker) Publish(typ string, data any) {
	ev := Event{Type: typ, Time: time.Now(), Data: data}
	b.mu.Lock()
	for ch := range b.subs {
		select {
		case ch <- ev:
		default: // subscriber is behind; drop
		}
	}
	b.mu.Unlock()
}

// Subscribers returns the current subscriber count.
func (b *Broker) Subscribers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}
