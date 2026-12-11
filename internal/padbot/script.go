package padbot

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Script syntax (one command per line, case-insensitive, # starts a comment):
//
//	A                  tap a button (UP DOWN LEFT RIGHT A B X Y START L R)
//	DOWN 3             tap a button 3 times
//	HOLD A 800         hold a button for 800 ms
//	WAIT 1500          sleep 1500 ms
//	TAP 150            set tap duration (ms, default 120)
//	GAP 300            set pause after each tap (ms, default 250)
//	INCLUDE file.pad   run another script (path relative to this one)
//	<other> args...    handed to a hook registered by the caller, e.g.
//	                   SCREENSHOT name, LOAD_STATE 1, EXPECT stage=lobby
type Runner struct {
	Pad   Pad
	Tap   time.Duration
	Gap   time.Duration
	Hooks map[string]func(args []string) error
	Logf  func(format string, args ...any)

	dir   string // directory of the script being run, for INCLUDE
	depth int
}

// NewRunner returns a runner with default timings.
func NewRunner(p Pad) *Runner {
	return &Runner{Pad: p, Tap: 120 * time.Millisecond, Gap: 250 * time.Millisecond,
		Hooks: map[string]func([]string) error{}, Logf: func(string, ...any) {}}
}

func isButton(s string) bool {
	for _, b := range Buttons {
		if b == s {
			return true
		}
	}
	return false
}

// RunFile executes a script file.
func (r *Runner) RunFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	saved := r.dir
	r.dir = filepath.Dir(path)
	defer func() { r.dir = saved }()
	return r.Run(f, path)
}

// Run executes a script.
func (r *Runner) Run(src io.Reader, name string) error {
	sc := bufio.NewScanner(src)
	line := 0
	for sc.Scan() {
		line++
		text := sc.Text()
		if i := strings.IndexByte(text, '#'); i >= 0 {
			text = text[:i]
		}
		f := strings.Fields(text)
		if len(f) == 0 {
			continue
		}
		if err := r.exec(f); err != nil {
			return fmt.Errorf("%s:%d: %s: %w", name, line, strings.Join(f, " "), err)
		}
	}
	return sc.Err()
}

func (r *Runner) exec(f []string) error {
	cmd := strings.ToUpper(f[0])
	num := func(i, def int) (int, error) {
		if len(f) <= i {
			return def, nil
		}
		return strconv.Atoi(f[i])
	}
	switch {
	case isButton(cmd):
		n, err := num(1, 1)
		if err != nil {
			return err
		}
		for i := 0; i < n; i++ {
			r.Logf("tap %s", cmd)
			if err := Tap(r.Pad, cmd, r.Tap); err != nil {
				return err
			}
			time.Sleep(r.Gap)
		}
	case cmd == "HOLD":
		if len(f) < 2 || !isButton(strings.ToUpper(f[1])) {
			return fmt.Errorf("HOLD needs a button")
		}
		ms, err := num(2, 500)
		if err != nil {
			return err
		}
		r.Logf("hold %s %dms", f[1], ms)
		if err := Tap(r.Pad, strings.ToUpper(f[1]), time.Duration(ms)*time.Millisecond); err != nil {
			return err
		}
		time.Sleep(r.Gap)
	case cmd == "INCLUDE":
		if len(f) < 2 {
			return fmt.Errorf("INCLUDE needs a file")
		}
		if r.depth > 8 {
			return fmt.Errorf("INCLUDE nested too deeply")
		}
		r.depth++
		defer func() { r.depth-- }()
		return r.RunFile(filepath.Join(r.dir, f[1]))
	case cmd == "WAIT":
		ms, err := num(1, 1000)
		if err != nil {
			return err
		}
		r.Logf("wait %dms", ms)
		time.Sleep(time.Duration(ms) * time.Millisecond)
	case cmd == "TAP" || cmd == "GAP":
		ms, err := num(1, 0)
		if err != nil {
			return err
		}
		if cmd == "TAP" {
			r.Tap = time.Duration(ms) * time.Millisecond
		} else {
			r.Gap = time.Duration(ms) * time.Millisecond
		}
	default:
		h, ok := r.Hooks[cmd]
		if !ok {
			return fmt.Errorf("unknown command (no hook for %s)", cmd)
		}
		r.Logf("%s", strings.Join(f, " "))
		return h(f[1:])
	}
	return nil
}
