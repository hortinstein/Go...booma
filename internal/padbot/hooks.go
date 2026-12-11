package padbot

import (
	"strconv"

	"bogoma/internal/retroarch"
)

// AddRetroArchHooks makes LOAD_STATE [slot], SAVE_STATE [slot], RESET and
// SCREENSHOT available to scripts.
func (r *Runner) AddRetroArchHooks(ra *retroarch.Client) {
	slot := func(args []string) error {
		if len(args) == 0 {
			return nil
		}
		n, err := strconv.Atoi(args[0])
		if err != nil {
			return err
		}
		return ra.SetSlot(n)
	}
	r.Hooks["LOAD_STATE"] = func(a []string) error {
		if err := slot(a); err != nil {
			return err
		}
		return ra.LoadState()
	}
	r.Hooks["SAVE_STATE"] = func(a []string) error {
		if err := slot(a); err != nil {
			return err
		}
		return ra.SaveState()
	}
	r.Hooks["RESET"] = func([]string) error { return ra.Reset() }
	if _, ok := r.Hooks["SCREENSHOT"]; !ok {
		r.Hooks["SCREENSHOT"] = func([]string) error { return ra.Screenshot() }
	}
}
