// Package gamedata builds BoGoma's data directory from the user's own PSO
// Dreamcast disc image. It is the one entry point to the parsers:
//
//	gamedata.Ensure("roms/pso.cdi", "data", log.Printf)   // at server start
//	gamedata.Extract("roms/pso.cdi", "data", gamedata.Options{}) // cmd/extract
//
// It writes, all under the git-ignored data directory:
//
//	maps/AA-LL.svg      floor plan per area and layout (internal/mapgeo)
//	maps/maps.json      how each plan sits in world coordinates
//	maps/sections.json  room sections per layout (for placing quest entities)
//	models/             character models and textures (internal/avatar)
//	items/              item catalog (names from the game's text) and pictures;
//	                    loot.json: drop tables per difficulty and Section ID
//	enemies/            enemy names, per-layout enemy lists and pictures
//	disc.json           which disc and extractor version produced the above
//
// Nothing extracted is part of the source tree: a fresh checkout plus a
// disc image rebuilds it in a few seconds.
package gamedata

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"bogoma/internal/avatar"
	"bogoma/internal/disc"
	"bogoma/internal/mapgeo"
)

// Version changes whenever the extracted output changes, so Ensure redoes
// an older extraction.
const Version = 6 // 4: weapon and armor stats in items.json; 5: drop-table report; 6: enemy stats, mag feeding, text, quests, icons

// Stamp records an extraction in data/disc.json.
type Stamp struct {
	Version int       `json:"version"`
	Disc    string    `json:"disc"`   // file name of the image
	Volume  string    `json:"volume"` // ISO 9660 volume name
	Size    int64     `json:"size"`
	Maps    int       `json:"maps"`
	Models  int       `json:"models"`
	Time    time.Time `json:"time"`
}

// Options tune Extract.
type Options struct {
	Force bool                 // also replace hand-calibrated map fits
	Logf  func(string, ...any) // progress; nil for silence
}

// Result says what Extract wrote.
type Result struct {
	Maps, KeptFits, Models int
	Items, Images, Enemies int
	LootTables             int
	Quests, UI             int      // offline quests, interface textures (version 6)
	Failed                 []string // per-map or per-step errors, not fatal
}

// Ensure extracts from discPath into dataDir unless dataDir already holds an
// extraction of the same disc by this Version. It reports whether it ran.
func Ensure(discPath, dataDir string, logf func(string, ...any)) (bool, error) {
	st, err := os.Stat(discPath)
	if err != nil {
		return false, err
	}
	if old, ok := ReadStamp(dataDir); ok && old.Version == Version && old.Size == st.Size() && old.Disc == filepath.Base(discPath) {
		return false, nil
	}
	_, err = Extract(discPath, dataDir, Options{Logf: logf})
	return err == nil, err
}

// ReadStamp returns dataDir's disc.json, if there is a usable one.
func ReadStamp(dataDir string) (Stamp, bool) {
	var s Stamp
	b, err := os.ReadFile(filepath.Join(dataDir, "disc.json"))
	if err != nil || json.Unmarshal(b, &s) != nil {
		return s, false
	}
	return s, true
}

// FindDisc returns the disc image in dir (e.g. "roms") when there is exactly
// one .cdi, .gdi or .iso, else "".
func FindDisc(dir string) string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	var found []string
	for _, e := range ents {
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if !e.IsDir() && slices.Contains([]string{".cdi", ".gdi", ".iso"}, ext) {
			found = append(found, filepath.Join(dir, e.Name()))
		}
	}
	if len(found) != 1 {
		return ""
	}
	return found[0]
}

// Extract reads the disc image and writes everything listed in the package
// comment. Per-map failures are collected in Result.Failed; it returns an
// error only when nothing usable could be written.
func Extract(discPath, dataDir string, opt Options) (Result, error) {
	logf := opt.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	var res Result
	img, err := disc.Open(discPath)
	if err != nil {
		return res, err
	}
	defer img.Close()
	if _, err := img.ReadDir("PSO/SCENE"); err != nil {
		return res, fmt.Errorf("%s: no PSO/SCENE directory: is this a PSO Dreamcast disc?", discPath)
	}
	logf("extracting game data from %s (volume %q) into %s", filepath.Base(discPath), img.Volume, dataDir)
	t0 := time.Now()
	if err := extractMaps(img, filepath.Join(dataDir, "maps"), opt.Force, &res, logf); err != nil {
		return res, err
	}
	if err := extractModels(img, filepath.Join(dataDir, "models"), &res); err != nil {
		res.Failed = append(res.Failed, "character models: "+err.Error())
	}
	if raw, err := img.ReadFile("PSO/TEXTENGLISH.PR2"); err != nil {
		res.Failed = append(res.Failed, "game text: "+err.Error())
	} else if text, err := parseText(raw); err != nil {
		res.Failed = append(res.Failed, "game text: "+err.Error())
	} else {
		if err := extractItems(img, text, filepath.Join(dataDir, "items"), &res); err != nil {
			res.Failed = append(res.Failed, "items: "+err.Error())
		}
		if err := extractEnemies(img, text, filepath.Join(dataDir, "enemies"), &res); err != nil {
			res.Failed = append(res.Failed, "enemies: "+err.Error())
		}
		if _, err := extractEnemyStats(img, filepath.Join(dataDir, "enemies")); err != nil {
			res.Failed = append(res.Failed, "enemy stats: "+err.Error())
		}
		textDir := filepath.Join(dataDir, "text")
		if err := os.MkdirAll(textDir, 0o755); err != nil {
			return res, err
		}
		if err := saveText(text, textDir); err != nil {
			res.Failed = append(res.Failed, "game text: "+err.Error())
		}
		if res.Quests, err = extractQuests(img, text, textDir); err != nil {
			res.Failed = append(res.Failed, "offline quests: "+err.Error())
		}
	}
	if n, err := extractLoot(img, filepath.Join(dataDir, "items")); err != nil {
		res.Failed = append(res.Failed, "drop tables: "+err.Error())
	} else {
		res.LootTables = n
		if err := WriteLootReport(dataDir); err != nil {
			res.Failed = append(res.Failed, "drop-table report: "+err.Error())
		}
	}
	uiDir := filepath.Join(dataDir, "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		return res, err
	}
	if res.UI, err = extractUI(img, uiDir); err != nil {
		res.Failed = append(res.Failed, "interface textures: "+err.Error())
	}
	if res.Maps == 0 && res.Models == 0 {
		return res, fmt.Errorf("nothing extracted: %s", strings.Join(res.Failed, "; "))
	}
	st, _ := os.Stat(discPath)
	stamp := Stamp{Version: Version, Disc: filepath.Base(discPath), Volume: img.Volume, Size: st.Size(), Maps: res.Maps, Models: res.Models, Time: time.Now().UTC()}
	if err := saveJSON(filepath.Join(dataDir, "disc.json"), stamp); err != nil {
		return res, err
	}
	for _, f := range res.Failed {
		logf("game data: %s", f)
	}
	logf("game data: %d floor plans (%d hand fits kept), %d model files, %d items, %d enemies, %d drop tables, %d pictures, %d offline quests, %d interface textures in %.1fs",
		res.Maps, res.KeptFits, res.Models, res.Items, res.Enemies, res.LootTables, res.Images, res.Quests, res.UI, time.Since(t0).Seconds())
	return res, nil
}

// extractMaps renders every Episode 1 area and online layout's collision
// mesh as a top-down SVG and records its exact fit.
func extractMaps(img *disc.Image, dir string, force bool, res *Result, logf func(string, ...any)) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	fits, err := loadJSON[map[string]mapgeo.Fit](filepath.Join(dir, "maps.json"))
	if err != nil {
		return err
	}
	sections, err := loadJSON[map[string][]mapgeo.Section](filepath.Join(dir, "sections.json"))
	if err != nil {
		return err
	}
	for _, a := range mapgeo.Areas {
		for l := 0; l < a.Layouts; l++ {
			key, scene := mapgeo.Key(a.ID, l), a.Scene(l)
			name := fmt.Sprintf("%s layout %d (%s)", a.Name, l, scene)
			col, err := img.ReadFile("PSO/SCENE/" + scene + "C.REL")
			if err != nil {
				res.Failed = append(res.Failed, name+": "+err.Error())
				continue
			}
			faces, err := mapgeo.ParseCollision(col)
			if err != nil {
				res.Failed = append(res.Failed, name+": collision: "+err.Error())
				continue
			}
			svg, b, err := mapgeo.RenderSVG(faces, name)
			if err != nil {
				res.Failed = append(res.Failed, name+": "+err.Error())
				continue
			}
			file := key + ".svg"
			if err := os.WriteFile(filepath.Join(dir, file), svg, 0o644); err != nil {
				return err
			}
			if old, ok := fits[key]; ok && old.Source != "disc" && !force {
				res.KeptFits++
				logf("%s: kept your calibration in maps.json", name)
			} else {
				fits[key] = mapgeo.Fit{Image: file, X: b.X0, Z: b.Z0, Scale: 1, Opacity: 0.85, Source: "disc"}
			}
			if nrel, err := img.ReadFile("PSO/SCENE/" + scene + "N.REL"); err == nil {
				if s, err := mapgeo.ParseSections(nrel); err == nil {
					sections[key] = s
				}
			}
			res.Maps++
		}
	}
	if err := saveJSON(filepath.Join(dir, "maps.json"), fits); err != nil {
		return err
	}
	return saveJSON(filepath.Join(dir, "sections.json"), sections)
}

// extractModels copies the character model files; the set must then load.
func extractModels(img *disc.Image, dir string, res *Result) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, f := range avatar.Files() {
		b, err := img.ReadFile("PSO/" + f)
		if err != nil {
			continue // not every class has every head, hair and cap number
		}
		if err := os.WriteFile(filepath.Join(dir, f), b, 0o644); err != nil {
			return err
		}
		res.Models++
	}
	_, err := avatar.Open(os.DirFS(dir))
	return err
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
