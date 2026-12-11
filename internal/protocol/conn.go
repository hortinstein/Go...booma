package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"bogoma/internal/crypto"
)

// HeaderSize is the size of every PSO DC packet header.
const HeaderSize = 4

// MaxPacketSize bounds a single packet (the size field is 16 bits).
const MaxPacketSize = 0x7C00

// Header is the 4-byte header that starts every packet.
//
// IMPORTANT: Dreamcast (and GameCube) headers are ordered
//
//	byte 0     command
//	byte 1     flag  (meaning depends on the command: entry count, result code, target client...)
//	bytes 2-3  size, little-endian, INCLUDING the header, padded to a multiple of 4
//
// PSO PC uses size-first ordering (size, command, flag) instead; BoGoma speaks
// only the Dreamcast ordering.
type Header struct {
	Command byte
	Flag    byte
	Size    uint16
}

func (h Header) bytes() [4]byte {
	var b [4]byte
	b[0], b[1] = h.Command, h.Flag
	binary.LittleEndian.PutUint16(b[2:], h.Size)
	return b
}

// Packet is a decoded (decrypted) packet.
type Packet struct {
	Command byte
	Flag    byte
	Payload []byte // everything after the 4-byte header, including any padding
}

// Direction of a packet, for logging.
type Direction int

const (
	ClientToServer Direction = iota
	ServerToClient
)

func (d Direction) String() string {
	if d == ClientToServer {
		return "C->S"
	}
	return "S->C"
}

// PacketHook observes every packet that crosses a Conn (after decryption /
// before encryption). The dashboard's packet inspector is built on this.
//
// relayedFrom is whatever the writer passed to WritePacketFrom: the server
// passes the session ID of the client whose data it is forwarding (a chat
// line, a 6x movement update), so the inspector can draw where a packet came
// from. It is 0 for packets read, and for packets the writer composed itself.
type PacketHook func(dir Direction, p Packet, relayedFrom int)

// Conn frames PSO packets on top of a TCP connection and applies the stream
// cipher once it has been enabled.
//
// The same type is used by the server (where "send" uses the server key) and by
// the mock client (where "send" uses the client key); see EnableEncryption.
type Conn struct {
	net.Conn
	readMu  sync.Mutex
	writeMu sync.Mutex
	recv    *crypto.Cipher // decrypts what we read
	send    *crypto.Cipher // encrypts what we write
	// Hook, if set, sees all packets. Set it before starting to read/write.
	Hook PacketHook
	// Perspective decides which Direction a read/write is logged as.
	IsClient bool
}

// NewConn wraps an established network connection.
func NewConn(c net.Conn) *Conn { return &Conn{Conn: c} }

// EnableEncryption installs the ciphers. sendSeed/recvSeed are the seeds for
// what THIS side sends and receives. On the server that is (server_key,
// client_key); on a client it is (client_key, server_key).
func (c *Conn) EnableEncryption(sendSeed, recvSeed uint32) {
	c.writeMu.Lock()
	c.send = crypto.NewCipher(sendSeed)
	c.writeMu.Unlock()
	c.readMu.Lock()
	c.recv = crypto.NewCipher(recvSeed)
	c.readMu.Unlock()
}

// Encrypted reports whether the ciphers are active.
func (c *Conn) Encrypted() bool { return c.send != nil }

func (c *Conn) dir(writing bool) Direction {
	if writing != c.IsClient {
		return ServerToClient
	}
	return ClientToServer
}

// ReadPacket reads, decrypts and returns the next packet.
func (c *Conn) ReadPacket() (Packet, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()

	var hdr [HeaderSize]byte
	if _, err := io.ReadFull(c.Conn, hdr[:]); err != nil {
		return Packet{}, err
	}
	if c.recv != nil {
		c.recv.XOR(hdr[:])
	}
	size := int(binary.LittleEndian.Uint16(hdr[2:]))
	if size < HeaderSize {
		return Packet{}, fmt.Errorf("protocol: invalid packet size %d (cmd %02X)", size, hdr[0])
	}
	// Encrypted packets are always a multiple of 4 on the wire; the size field
	// may (on some clients) not be, so we read up to the padded length.
	wire := size
	if c.recv != nil && wire%4 != 0 {
		wire += 4 - wire%4
	}
	body := make([]byte, wire-HeaderSize)
	if _, err := io.ReadFull(c.Conn, body); err != nil {
		return Packet{}, err
	}
	if c.recv != nil {
		c.recv.XOR(body)
	}
	p := Packet{Command: hdr[0], Flag: hdr[1], Payload: body}
	if c.Hook != nil {
		c.Hook(c.dir(false), p, 0)
	}
	return p, nil
}

// WritePacket pads, encrypts and sends one packet.
func (c *Conn) WritePacket(cmd, flag byte, payload []byte) error {
	return c.WritePacketFrom(0, cmd, flag, payload)
}

// WritePacketFrom is WritePacket for data that is being forwarded on behalf
// of someone else; relayedFrom only reaches the Hook (see PacketHook).
func (c *Conn) WritePacketFrom(relayedFrom int, cmd, flag byte, payload []byte) error {
	size := HeaderSize + len(payload)
	if size%4 != 0 {
		size += 4 - size%4
	}
	if size > MaxPacketSize {
		return fmt.Errorf("protocol: packet %02X too large (%d bytes)", cmd, size)
	}
	buf := make([]byte, size)
	h := Header{Command: cmd, Flag: flag, Size: uint16(size)}.bytes()
	copy(buf, h[:])
	copy(buf[HeaderSize:], payload)

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.Hook != nil {
		c.Hook(c.dir(true), Packet{Command: cmd, Flag: flag, Payload: buf[HeaderSize:]}, relayedFrom)
	}
	if c.send != nil {
		c.send.XOR(buf)
	}
	c.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err := c.Conn.Write(buf)
	return err
}

// ErrClosed is returned by helpers when the peer went away.
var ErrClosed = errors.New("protocol: connection closed")
