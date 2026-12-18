package gamedata

import (
	"bytes"
	"fmt"
	"image/color"
	"path/filepath"
	"strings"

	"bogoma/internal/disc"
	"bogoma/internal/pvr"
)

// Interface textures: the HUD, symbol chat parts, menu lettering and the
// attract-mode pictures, decoded from the disc into data/ui/*.png. Many are
// palettized (4 or 8 bits per pixel) and take their colours from a .PVP
// palette file named after them.

// UITexture is one extracted texture.
type UITexture struct {
	File    string `json:"file"`    // in data/ui
	Source  string `json:"source"`  // disc file it came from
	Texture string `json:"texture"` // name inside the texture set
	Group   string `json:"group"`
	Note    string `json:"note"`
	W       int    `json:"w"`
	H       int    `json:"h"`
}

// uiSources lists the texture sets and which palette each texture uses.
var uiSources = []struct {
	file, group string
	palettes    map[string]string // texture name prefix -> .PVP file
	notes       map[string]string
}{
	{"F256_HYOUJI.PRS", "Heads-up display and symbol chat", map[string]string{
		"f256_": "F256_HYOUJI_A.PVP", "r256_": "R256_SYMPARTS.PVP", "f128_shopwindow": "F128_SHOPWINDOW.PVP"},
		map[string]string{
			"f256_hyouji_a":       "HUD atlas: gauges, frames, menu icons, and six symbols in rainbow colours",
			"f256_hyouji_b":       "HUD atlas: status bars, item-type icons, ten coloured symbols, function-key labels",
			"f256_hyouji_c":       "HUD atlas: the four-player hexagon frame, controller button prompts, player numbers",
			"f256_actionpallet_a": "Action palette (the attack/technique shortcut bar)",
			"f256_actionpallet_b": "Action palette, second page",
			"f256_duelcount":      "Battle-mode countdown",
			"r256_symobj01":       "Symbol chat: words, shapes and symbols (including the ten Section ID marks)",
			"r256_symobj02":       "Symbol chat: more symbols",
			"r256_symobj03":       "Symbol chat: more symbols",
			"r256_symparts":       "Symbol chat: face parts (eyes, mouths, ears)",
			"f128_shopwindow":     "Shop window frame",
		}},
	{"TEXTUREENGLISH.PVM", "English lettering", map[string]string{"": "F256_ALPHABET.PVP"}, map[string]string{
		"f256_alphabet":          "The font for chat and names",
		"f256_symbolsetumei_eng": "Symbol chat instructions",
		"f128_keyeng":            "Software keyboard",
		"f064_wordmojitex_eng":   "Word select labels",
	}},
	{"F256_AD_SELECTG.PRS", "Title menus", nil, map[string]string{"f256_selectgamen_a": "Main menu lettering", "f128_admojitex": "Attract-mode lettering"}},
	{"F256_SELECTGAMEN_B.PRS", "Title menus", nil, map[string]string{"f256_selectgamen_b": "Options menu lettering"}},
	{"F256_AD_PIC.PRS", "Attract mode", nil, nil},
}

const uiIndex = "ui.json"

func extractUI(img *disc.Image, dir string) (int, error) {
	var out []UITexture
	pals := map[string][]color.NRGBA{}
	palette := func(f string) []color.NRGBA {
		if p, ok := pals[f]; ok {
			return p
		}
		var p []color.NRGBA
		if raw, err := img.ReadFile("PSO/" + f); err == nil {
			p, _ = pvr.Palette(raw)
		}
		pals[f] = p
		return p
	}
	for _, src := range uiSources {
		raw, err := img.ReadFile("PSO/" + src.file)
		if err != nil {
			continue
		}
		if !bytes.HasPrefix(raw, []byte("PVMH")) {
			raw = unpack(raw)
		}
		set, err := pvr.PVM(raw)
		if err != nil {
			continue
		}
		for i, t := range set {
			tex := t.Texture
			if tex == nil {
				for prefix, pf := range src.palettes {
					if strings.HasPrefix(t.Name, prefix) {
						if p := palette(pf); p != nil {
							tex, _ = pvr.DecodePalette(t.Raw, p)
						}
					}
				}
			}
			if tex == nil || tex.Image == nil {
				continue
			}
			name := t.Name
			if name == "" {
				name = fmt.Sprintf("tex%02d", i)
			}
			file := strings.ToLower(strings.TrimSuffix(src.file, filepath.Ext(src.file))) + "_" + name + ".png"
			if err := writePNG(filepath.Join(dir, file), tex.Image); err != nil {
				return len(out), err
			}
			b := tex.Image.Bounds()
			out = append(out, UITexture{File: file, Source: src.file, Texture: name, Group: src.group, Note: src.notes[name], W: b.Dx(), H: b.Dy()})
		}
	}
	return len(out), saveJSON(filepath.Join(dir, uiIndex), out)
}

// LoadUI reads data/ui/ui.json.
func LoadUI(dataDir string) ([]UITexture, error) {
	return loadJSON[[]UITexture](filepath.Join(dataDir, "ui", uiIndex))
}

// ---------------------------------------------------------------------------
// Game text

// GameText is data/text/english.json: every string collection of
// TEXTENGLISH.PR2, with names for the ones BoGoma knows.
type GameText struct {
	Collections [][]string     `json:"collections"`
	Names       map[int]string `json:"names"`
}

var textNames = map[int]string{
	textEnemies: "Enemy names", textEnemiesUltimate: "Enemy names (Ultimate)", textItems: "Item names",
	textClasses: "Classes", textTechDescs: "Technique descriptions", textItemDescs: "Item descriptions",
	textTechLong: "Technique descriptions (long)", textStory: "The opening story", 274: "Techniques",
	278: "Pioneer 2 people", 285: "Interface words",
}

const textFile = "english.json"

func saveText(t Text, dir string) error {
	return saveJSON(filepath.Join(dir, textFile), GameText{Collections: t, Names: textNames})
}

// LoadGameText reads data/text/english.json.
func LoadGameText(dataDir string) (*GameText, error) {
	g, err := loadJSON[GameText](filepath.Join(dataDir, "text", textFile))
	if err != nil {
		return nil, err
	}
	return &g, nil
}
