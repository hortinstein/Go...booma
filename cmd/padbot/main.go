// Command padbot presses Dreamcast controller buttons in RetroArch from a
// script or the command line, so menus can be navigated without a human.
//
//	go run ./cmd/padbot -script testdata/scenarios/milestone1_login.pad
//	go run ./cmd/padbot DOWN DOWN A        # inline buttons
//	go run ./cmd/padbot -backend xdotool A # keyboard fallback
//	go run ./cmd/padbot -dry -script x.pad # print what would be pressed
//
// See internal/padbot for the script syntax.
package main

import (
	"flag"
	"log"
	"os"
	"strings"

	"bogoma/internal/padbot"
	"bogoma/internal/retroarch"
)

func main() {
	script := flag.String("script", "", "script file to run")
	backend := flag.String("backend", "auto", "auto | uinput | xdotool | dry")
	dry := flag.Bool("dry", false, "same as -backend dry")
	ra := flag.String("retroarch", retroarch.DefaultAddr, "RetroArch network command address")
	flag.Parse()
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	if *dry {
		*backend = "dry"
	}
	pad, err := padbot.Open(*backend)
	if err != nil {
		log.Fatal(err)
	}
	defer pad.Close()
	r := padbot.NewRunner(pad)
	r.Logf = func(f string, a ...any) { log.Printf(f, a...) }
	r.AddRetroArchHooks(retroarch.New(*ra))
	log.Printf("padbot: using %s back end", pad.Name())

	if *script != "" {
		if err := r.RunFile(*script); err != nil {
			log.Fatal(err)
		}
	}
	if flag.NArg() > 0 {
		if err := r.Run(strings.NewReader(strings.Join(flag.Args(), "\n")), "args"); err != nil {
			log.Fatal(err)
		}
	}
	if *script == "" && flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
}
