//go:build linux

package padbot

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// Linux input constants (linux/input-event-codes.h, linux/uinput.h).
const (
	evSyn = 0x00
	evKey = 0x01
	evAbs = 0x03

	absHat0X = 0x10
	absHat0Y = 0x11

	btnSouth  = 0x130 // A
	btnEast   = 0x131 // B
	btnNorth  = 0x133 // X
	btnWest   = 0x134 // Y
	btnTL     = 0x136
	btnTR     = 0x137
	btnSelect = 0x13a
	btnStart  = 0x13b

	uiDevCreate  = 0x5501
	uiDevDestroy = 0x5502
	uiSetEvBit   = 0x40045564
	uiSetKeyBit  = 0x40045565
	uiSetAbsBit  = 0x40045567

	absCnt = 0x40
)

var uinputButtons = map[string]uint16{
	"A": btnSouth, "B": btnEast, "X": btnNorth, "Y": btnWest,
	"START": btnStart, "SELECT": btnSelect, "L": btnTL, "R": btnTR,
}

// Uinput is a virtual gamepad.
type Uinput struct {
	f *os.File
}

func ioctl(fd uintptr, req, arg uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg); e != 0 {
		return e
	}
	return nil
}

// OpenUinput creates the virtual pad. RetroArch needs a moment to notice a
// new device, so we wait 500 ms before returning.
func OpenUinput() (*Uinput, error) {
	f, err := os.OpenFile("/dev/uinput", os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/uinput: %w (load the uinput module and allow your user to write it)", err)
	}
	fd := f.Fd()
	steps := []struct{ req, arg uintptr }{
		{uiSetEvBit, evKey}, {uiSetEvBit, evAbs}, {uiSetEvBit, evSyn},
		{uiSetAbsBit, absHat0X}, {uiSetAbsBit, absHat0Y},
	}
	for _, code := range uinputButtons {
		steps = append(steps, struct{ req, arg uintptr }{uiSetKeyBit, uintptr(code)})
	}
	for _, s := range steps {
		if err := ioctl(fd, s.req, s.arg); err != nil {
			f.Close()
			return nil, fmt.Errorf("uinput ioctl %#x: %w", s.req, err)
		}
	}
	// struct uinput_user_dev (legacy setup, supported by every kernel).
	var dev bytes.Buffer
	name := make([]byte, 80)
	copy(name, "BoGoma PadBot")
	dev.Write(name)
	binary.Write(&dev, binary.LittleEndian, [4]uint16{0x03 /* BUS_USB */, 0x1209, 0xB060, 1})
	binary.Write(&dev, binary.LittleEndian, uint32(0)) // ff_effects_max
	var absmax, absmin, zero [absCnt]int32
	absmax[absHat0X], absmax[absHat0Y] = 1, 1
	absmin[absHat0X], absmin[absHat0Y] = -1, -1
	binary.Write(&dev, binary.LittleEndian, absmax)
	binary.Write(&dev, binary.LittleEndian, absmin)
	binary.Write(&dev, binary.LittleEndian, zero) // absfuzz
	binary.Write(&dev, binary.LittleEndian, zero) // absflat
	if _, err := f.Write(dev.Bytes()); err != nil {
		f.Close()
		return nil, fmt.Errorf("uinput setup: %w", err)
	}
	if err := ioctl(fd, uiDevCreate, 0); err != nil {
		f.Close()
		return nil, fmt.Errorf("UI_DEV_CREATE: %w", err)
	}
	time.Sleep(500 * time.Millisecond)
	return &Uinput{f: f}, nil
}

func (u *Uinput) Name() string { return "uinput" }

func (u *Uinput) emit(typ, code uint16, value int32) error {
	// struct input_event: struct timeval (2 native longs), u16 type, u16 code, s32 value.
	var ev [24]byte
	off := int(unsafe.Sizeof(uintptr(0))) * 2
	binary.LittleEndian.PutUint16(ev[off:], typ)
	binary.LittleEndian.PutUint16(ev[off+2:], code)
	binary.LittleEndian.PutUint32(ev[off+4:], uint32(value))
	_, err := u.f.Write(ev[:off+8])
	return err
}

// Press sets a button (or d-pad direction via the hat axes) and syncs.
func (u *Uinput) Press(button string, down bool) error {
	b := strings.ToUpper(button)
	var err error
	v := int32(0)
	switch b {
	case "UP", "LEFT":
		if down {
			v = -1
		}
	case "DOWN", "RIGHT":
		if down {
			v = 1
		}
	}
	switch b {
	case "UP", "DOWN":
		err = u.emit(evAbs, absHat0Y, v)
	case "LEFT", "RIGHT":
		err = u.emit(evAbs, absHat0X, v)
	default:
		code, ok := uinputButtons[b]
		if !ok {
			return fmt.Errorf("unknown button %q", button)
		}
		if down {
			v = 1
		}
		err = u.emit(evKey, code, v)
	}
	if err != nil {
		return err
	}
	return u.emit(evSyn, 0, 0)
}

// Close destroys the device.
func (u *Uinput) Close() error {
	ioctl(u.f.Fd(), uiDevDestroy, 0)
	return u.f.Close()
}
