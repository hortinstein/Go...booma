// Command extract rebuilds BoGoma's game data (floor plans, character
// models) from your own PSO Dreamcast disc image into the git-ignored data
// directory. The server does the same at startup with -disc; this command
// is for redoing it by hand, e.g. with -force to drop hand-made map fits.
//
//	go run ./cmd/extract -disc roms/pso.cdi
//	go run ./cmd/extract -disc roms/pso.gdi -data /srv/bogoma/data -force
//
// See internal/gamedata for what is written.
package main

import (
	"flag"
	"log"
	"os"

	"bogoma/internal/gamedata"
)

func main() {
	discPath := flag.String("disc", "", "disc image: .cdi, .gdi or .iso (default: the only one in roms/)")
	dataDir := flag.String("data", "data", "BoGoma data directory")
	force := flag.Bool("force", false, "replace hand-calibrated map fits too")
	flag.Parse()
	if *discPath == "" {
		*discPath = gamedata.FindDisc("roms")
	}
	if *discPath == "" {
		flag.Usage()
		os.Exit(2)
	}
	res, err := gamedata.Extract(*discPath, *dataDir, gamedata.Options{Force: *force, Logf: log.Printf})
	if err != nil {
		log.Fatal(err)
	}
	if len(res.Failed) > 0 {
		os.Exit(1)
	}
}
