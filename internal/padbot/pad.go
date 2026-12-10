// Package padbot drives the emulator's controller from a script.
//
// Two back ends:
//
//   - uinput (Linux): creates a virtual gamepad "BoGoma PadBot" through
//     /dev/uinput. RetroArch sees it like a USB pad; bind it once in
//     Settings > Input > Port 1 Controls (or use the autoconfig file in
//     scripts/). Needs write access to /dev/uinput (udev rule or sudo).
//   - xdotool: sends keyboard events to the focused X11 window using
//     RetroArch's default keyboard bindings. Works without uinput but the
//     RetroArch window must have focus.
package padbot

import (
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Button names used in scripts.
var Buttons = []string{"UP", "DOWN", "LEFT", "RIGHT", "A", "B", "X", "Y", "START", "L", "R"}

// Pad presses buttons.
type Pad interface {
	Press(button string, down bool) error
	Close() error
	Name() string
}

// Tap presses and releases a button.
func Tap(p Pad, button string, hold time.Duration) error {
	if err := p.Press(button, true); err != nil {
		return err
	}
	time.Sleep(hold)
	return p.Press(button, false)
}

// Open returns the requested back end: "uinput", "xdotool" or "auto"
// (uinput, falling back to xdotool).
func Open(backend string) (Pad, error) {
	switch backend {
	case "uinput":
		return OpenUinput()
	case "xdotool":
		return OpenXdotool()
	case "auto", "":
		p, err := OpenUinput()
		if err == nil {
			return p, nil
		}
		x, xerr := OpenXdotool()
		if xerr == nil {
			return x, nil
		}
		return nil, fmt.Errorf("no input back end: uinput: %v; xdotool: %v", err, xerr)
	case "dry":
		return &DryPad{}, nil
	}
	return nil, fmt.Errorf("unknown back end %q", backend)
}

// XdotoolKeys are RetroArch's default player-1 keyboard binds
// (input_player1_* in retroarch.cfg). Flycast maps RetroPad B→DC A,
// A→DC B, Y→DC X, X→DC Y.
var XdotoolKeys = map[string]string{
	"UP": "Up", "DOWN": "Down", "LEFT": "Left", "RIGHT": "Right",
	"A":     "z", // RetroPad B = Dreamcast A (confirm)
	"B":     "x", // RetroPad A = Dreamcast B (cancel)
	"X":     "a", // RetroPad Y = Dreamcast X
	"Y":     "s", // RetroPad X = Dreamcast Y
	"START": "Return", "L": "q", "R": "w",
}

// Xdotool sends key events with the xdotool command.
type Xdotool struct{ path string }

// OpenXdotool checks xdotool is installed and an X display is set.
func OpenXdotool() (*Xdotool, error) {
	path, err := exec.LookPath("xdotool")
	if err != nil {
		return nil, fmt.Errorf("xdotool not installed")
	}
	return &Xdotool{path: path}, nil
}

func (x *Xdotool) Name() string { return "xdotool" }
func (x *Xdotool) Close() error { return nil }

func (x *Xdotool) Press(button string, down bool) error {
	key, ok := XdotoolKeys[strings.ToUpper(button)]
	if !ok {
		return fmt.Errorf("unknown button %q", button)
	}
	verb := "keyup"
	if down {
		verb = "keydown"
	}
	out, err := exec.Command(x.path, verb, key).CombinedOutput()
	if err != nil {
		return fmt.Errorf("xdotool %s %s: %v %s", verb, key, err, out)
	}
	return nil
}

// DryPad records presses without touching any device (for tests and -dry).
type DryPad struct{ Log []string }

func (d *DryPad) Name() string { return "dry" }
func (d *DryPad) Close() error { return nil }
func (d *DryPad) Press(button string, down bool) error {
	state := "up"
	if down {
		state = "down"
	}
	d.Log = append(d.Log, strings.ToUpper(button)+" "+state)
	return nil
}
