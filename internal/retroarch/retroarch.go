// Package retroarch talks to RetroArch's network command interface.
//
// Enable it in retroarch.cfg:
//
//	network_cmd_enable = "true"
//	network_cmd_port = "55355"
//
// Commands are plain text UDP datagrams sent to 127.0.0.1:55355
// (SCREENSHOT, LOAD_STATE, SAVE_STATE, STATE_SLOT_PLUS, RESET, PAUSE_TOGGLE,
// FRAMEADVANCE, ...). A few commands answer (GET_STATUS, VERSION).
package retroarch

import (
	"fmt"
	"net"
	"strings"
	"time"
)

// DefaultAddr is RetroArch's default command address.
const DefaultAddr = "127.0.0.1:55355"

// Client sends commands to one RetroArch instance.
type Client struct {
	Addr string
}

// New returns a client for addr (DefaultAddr if empty).
func New(addr string) *Client {
	if addr == "" {
		addr = DefaultAddr
	}
	return &Client{Addr: addr}
}

// Command sends a fire-and-forget command such as "SCREENSHOT".
func (c *Client) Command(cmd string) error {
	conn, err := net.Dial("udp", c.Addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Write([]byte(strings.TrimSpace(cmd) + "\n"))
	return err
}

// Query sends a command that replies (GET_STATUS, VERSION) and returns the reply.
func (c *Client) Query(cmd string, timeout time.Duration) (string, error) {
	conn, err := net.Dial("udp", c.Addr)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(strings.TrimSpace(cmd) + "\n")); err != nil {
		return "", err
	}
	conn.SetReadDeadline(time.Now().Add(timeout))
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		return "", fmt.Errorf("retroarch did not answer %q at %s (is network_cmd_enable on?): %w", cmd, c.Addr, err)
	}
	return strings.TrimSpace(string(buf[:n])), nil
}

// Ping checks RetroArch is listening, returning its status line
// (e.g. "GET_STATUS PLAYING flycast,Phantasy Star Online Ver.2,crc32=...").
func (c *Client) Ping() (string, error) { return c.Query("GET_STATUS", 2*time.Second) }

// Screenshot asks RetroArch to save a screenshot into its screenshot
// directory (see scripts/retroarch-bogoma.cfg).
func (c *Client) Screenshot() error { return c.Command("SCREENSHOT") }

// LoadState loads the current state slot (select it with SetSlot).
func (c *Client) LoadState() error { return c.Command("LOAD_STATE") }

// SaveState saves into the current state slot.
func (c *Client) SaveState() error { return c.Command("SAVE_STATE") }

// SetSlot selects a save-state slot. RetroArch has no absolute slot command
// over UDP on every version, so we step with STATE_SLOT_MINUS down to 0 and
// then STATE_SLOT_PLUS up to slot.
func (c *Client) SetSlot(slot int) error {
	for i := 0; i < 10; i++ {
		if err := c.Command("STATE_SLOT_MINUS"); err != nil {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	for i := 0; i < slot; i++ {
		if err := c.Command("STATE_SLOT_PLUS"); err != nil {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil
}

// Reset resets the emulated console.
func (c *Client) Reset() error { return c.Command("RESET") }

// FrameAdvance steps one frame (while paused).
func (c *Client) FrameAdvance() error { return c.Command("FRAMEADVANCE") }
