// Command extract reads game data from your own PSO Dreamcast disc image and
// writes it where the server and dashboard look for it. Nothing extracted is
// committed: it all goes under the git-ignored data directory.
//
//	go run ./cmd/extract -disc roms/pso.cdi            # floor plans -> data/maps
//	go run ./cmd/extract -disc roms/pso.gdi -data /srv/bogoma/data
//
// Maps: for every Episode 1 area and online layout it renders the collision
// mesh (PSO/SCENE/MAP_*C.REL) as a top-down SVG in world coordinates,
// data/maps/AA-LL.svg, and records an exact fit in data/maps/maps.json, so
// the match view needs no calibration. Section positions from *N.REL go to
// data/maps/sections.json (for placing quest entities). Hand-calibrated fits
// already in maps.json are kept.
//
// Characters: the player models and textures (PSO/PL?BDY/HED/HAI/CAP*.NJ,
// PL?TEX.AFS) are copied to data/models, where the server renders portraits
// from them for the dashboard.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"bogoma/internal/avatar"
	"bogoma/internal/disc"
	"bogoma/internal/mapgeo"
)

func main() {
	discPath := flag.String("disc", "", "disc image: .cdi, .gdi or .iso (required)")
	dataDir := flag.String("data", "data", "BoGoma data directory")
	force := flag.Bool("force", false, "replace hand-calibrated fits too")
	flag.Parse()
	if *discPath == "" {
		flag.Usage()
		os.Exit(2)
	}
	img, err := disc.Open(*discPath)
	if err != nil {
		log.Fatal(err)
	}
	defer img.Close()
	log.Printf("disc volume %q", img.Volume)
	if _, err := img.ReadDir("PSO/SCENE"); err != nil {
		log.Fatalf("PSO/SCENE not found: is this a PSO Dreamcast disc? (%v)", err)
	}

	dir := filepath.Join(*dataDir, "maps")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Fatal(err)
	}
	fits, err := loadJSON[map[string]mapgeo.Fit](filepath.Join(dir, "maps.json"))
	if err != nil {
		log.Fatal(err)
	}
	sections, err := loadJSON[map[string][]mapgeo.Section](filepath.Join(dir, "sections.json"))
	if err != nil {
		log.Fatal(err)
	}

	wrote, kept, failed := 0, 0, 0
	for _, a := range mapgeo.Areas {
		for l := 0; l < a.Layouts; l++ {
			key := mapgeo.Key(a.ID, l)
			name := fmt.Sprintf("%s layout %d (%s)", a.Name, l, a.Scene(l))
			col, err := img.ReadFile("PSO/SCENE/" + a.Scene(l) + "C.REL")
			if err != nil {
				log.Printf("%s: %v", name, err)
				failed++
				continue
			}
			faces, err := mapgeo.ParseCollision(col)
			if err != nil {
				log.Printf("%s: collision: %v", name, err)
				failed++
				continue
			}
			svg, b, err := mapgeo.RenderSVG(faces, name)
			if err != nil {
				log.Printf("%s: %v", name, err)
				failed++
				continue
			}
			file := key + ".svg"
			if err := os.WriteFile(filepath.Join(dir, file), svg, 0o644); err != nil {
				log.Fatal(err)
			}
			if old, ok := fits[key]; ok && old.Source != "disc" && !*force {
				kept++
				log.Printf("%s: kept your calibration in maps.json (-force replaces it)", name)
			} else {
				fits[key] = mapgeo.Fit{Image: file, X: b.X0, Z: b.Z0, Scale: 1, Opacity: 0.85, Source: "disc"}
			}
			if nrel, err := img.ReadFile("PSO/SCENE/" + a.Scene(l) + "N.REL"); err == nil {
				if s, err := mapgeo.ParseSections(nrel); err == nil {
					sections[key] = s
				}
			}
			wrote++
			log.Printf("%s: %d faces, x %.0f..%.0f z %.0f..%.0f, %d KB -> %s", name, len(faces), b.X0, b.X1, b.Z0, b.Z1, len(svg)/1024, file)
		}
	}
	if err := saveJSON(filepath.Join(dir, "maps.json"), fits); err != nil {
		log.Fatal(err)
	}
	if err := saveJSON(filepath.Join(dir, "sections.json"), sections); err != nil {
		log.Fatal(err)
	}
	log.Printf("%d maps written to %s (%d hand fits kept, %d failed)", wrote, dir, kept, failed)
	if err := extractModels(img, filepath.Join(*dataDir, "models")); err != nil {
		log.Printf("character models: %v", err)
		failed++
	}
	if failed > 0 {
		os.Exit(1)
	}
}

func loadJSON[T any](path string) (T, error) {
	var v T
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return v, json.Unmarshal([]byte("{}"), &v)
	}
	if err != nil {
		return v, err
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return v, fmt.Errorf("%s: %w", path, err)
	}
	return v, nil
}

func saveJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// extractModels copies the character model files; the set must then load.
func extractModels(img *disc.Image, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	n := 0
	for _, f := range avatar.Files() {
		b, err := img.ReadFile("PSO/" + f)
		if err != nil {
			continue // not every class has every head, hair and cap number
		}
		if err := os.WriteFile(filepath.Join(dir, f), b, 0o644); err != nil {
			return err
		}
		n++
	}
	if _, err := avatar.Open(os.DirFS(dir)); err != nil {
		return err
	}
	log.Printf("%d character model files written to %s", n, dir)
	return nil
}
