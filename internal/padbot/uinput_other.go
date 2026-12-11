//go:build !linux

package padbot

import "fmt"

// Uinput is only available on Linux.
type Uinput struct{}

// OpenUinput always fails off Linux.
func OpenUinput() (*Uinput, error) { return nil, fmt.Errorf("uinput is Linux-only") }

func (u *Uinput) Name() string                      { return "uinput" }
func (u *Uinput) Press(button string, d bool) error { return fmt.Errorf("unsupported") }
func (u *Uinput) Close() error                      { return nil }
