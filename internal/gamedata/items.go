package gamedata

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"bogoma/internal/arc"
	"bogoma/internal/disc"
	"bogoma/internal/ninja"
	"bogoma/internal/prs"
	"bogoma/internal/pvr"
)

// Item is one entry of the item catalog (data/items/items.json).
type Item struct {
	Code  string     `json:"code"` // first bytes of the item data in hex: 00ccii weapon, 0101ii armor, 0102ii shield, 0103ii unit, 02ii mag, 03ttii tool
	Kind  string     `json:"kind"` // Weapon, Armor, Shield, Unit, Mag, Tool
	Name  string     `json:"name"`
	Image string     `json:"image"`           // file in data/items, "" for none
	Stats *ItemStats `json:"stats,omitempty"` // weapons, armor and shields (since game data version 4)
	// FeedTable is a mag's row in Catalog.MagFeed (since version 6).
	FeedTable *int `json:"feed_table,omitempty"`
	// Desc is the in-game description (since version 6).
	Desc string `json:"desc,omitempty"`
}

// ItemStats are the base numbers from the item table (ITEMPMT), as laid out
// in newserv's ItemParameterTable.cc (WeaponV1V2, ArmorOrShieldV1V2).
type ItemStats struct {
	ATPMin   int `json:"atp_min,omitempty"`
	ATPMax   int `json:"atp_max,omitempty"`
	ATPReq   int `json:"atp_req,omitempty"`
	MSTReq   int `json:"mst_req,omitempty"`
	ATAReq   int `json:"ata_req,omitempty"`
	ATA      int `json:"ata,omitempty"`
	MaxGrind int `json:"max_grind,omitempty"` // highest grind (data1[3]) grinders can reach

	DFP      int `json:"dfp,omitempty"`
	EVP      int `json:"evp,omitempty"`
	DFPRange int `json:"dfp_range,omitempty"` // a dropped armor's DEF bonus is 0..this
	EVPRange int `json:"evp_range,omitempty"`
	Level    int `json:"level,omitempty"` // required level (+1 as shown in game)
}

// Catalog is everything the dashboard needs to name and draw items.
type Catalog struct {
	Items      []Item   `json:"items"`
	Specials   []string `json:"specials"`   // weapon special names by number (0: none)
	Techniques []string `json:"techniques"` // for technique disks
	Boxes      []string `json:"boxes"`      // dropped-item box images: weapon, armor, tool, meseta
	// MagFeed[table][item] is what feeding a mag one item does (mag.go).
	MagFeed [][]MagFeed `json:"mag_feed,omitempty"`

	byCode map[string]*Item
}

// item table layout (ITEMPMT.PRS): a REL file whose root table points at
// {count, offset} lists per item type; every entry starts with its name id
// (an index into textItems).
const (
	pmtWeapons = 1 // root slot: one list per weapon class
	pmtArmor   = 2 // two lists: armor, shields
	pmtUnits   = 3
	pmtTools   = 4 // one list per tool type
	pmtMags    = 5
	pmtMagFeed = 11 // offsets of 8 tables of 11 results (see mag.go)

	weaponSize, armorSize, unitSize, toolSize, magSize = 24, 24, 12, 16, 20

	// ITEMMODEL.AFS holds weapon class c's model at c-1 and mag m's at magModels+m.
	magModels = 151
)

func parseItems(pmt []byte, text Text) (*Catalog, error) {
	u32 := func(o int) int {
		if o < 0 || o+4 > len(pmt) {
			return -1
		}
		return int(binary.LittleEndian.Uint32(pmt[o:]))
	}
	if len(pmt) < 32 {
		return nil, errors.New("item table too short")
	}
	root := u32(len(pmt) - 16)
	if root < 0 || root+24 > len(pmt) {
		return nil, errors.New("item table: bad root")
	}
	slot := func(i int) int { return u32(root + 4*i) }
	cat := &Catalog{}
	add := func(code, kind string, nameID int) {
		cat.Items = append(cat.Items, Item{Code: code, Kind: kind, Name: text.get(textItems, nameID), Desc: text.get(textItemDescs, nameID)})
	}
	u16 := func(o int) int { return int(binary.LittleEndian.Uint16(pmt[o:])) }
	stats := func(st ItemStats) { cat.Items[len(cat.Items)-1].Stats = &st }
	list := func(table, i int) (count, off int) { return u32(table + 8*i), u32(table + 8*i + 4) }
	valid := func(count, off, size int) bool {
		return count > 0 && count < 256 && off >= 0 && off+count*size <= len(pmt)
	}

	for c := 0; ; c++ {
		n, off := list(slot(pmtWeapons), c)
		if !valid(n, off, weaponSize) {
			break
		}
		if c == 0 {
			continue // class 0 is a placeholder (a copy of the Saber), not an item
		}
		for i := 0; i < n; i++ {
			e := off + i*weaponSize
			add(fmt.Sprintf("00%02X%02X", c, i), "Weapon", u32(e))
			stats(ItemStats{ATPMin: u16(e + 6), ATPMax: u16(e + 8), ATPReq: u16(e + 0x0A), MSTReq: u16(e + 0x0C),
				ATAReq: u16(e + 0x0E), MaxGrind: int(pmt[e+0x10]), ATA: int(pmt[e+0x13])})
		}
	}
	for k, kind := range []string{"Armor", "Shield"} {
		n, off := list(slot(pmtArmor), k)
		if valid(n, off, armorSize) {
			for i := 0; i < n; i++ {
				e := off + i*armorSize
				add(fmt.Sprintf("01%02X%02X", k+1, i), kind, u32(e))
				stats(ItemStats{DFP: u16(e + 4), EVP: u16(e + 6), Level: int(pmt[e+0x0C]),
					DFPRange: int(pmt[e+0x12]), EVPRange: int(pmt[e+0x13])})
			}
		}
	}
	if n, off := list(slot(pmtUnits), 0); valid(n, off, unitSize) {
		for i := 0; i < n; i++ {
			add(fmt.Sprintf("0103%02X", i), "Unit", u32(off+i*unitSize))
		}
	}
	if n, off := list(slot(pmtMags), 0); valid(n, off, magSize) {
		for i := 0; i < n; i++ {
			e := off + i*magSize
			add(fmt.Sprintf("02%02X", i), "Mag", u32(e))
			ft := u16(e + 4)
			cat.Items[len(cat.Items)-1].FeedTable = &ft
		}
	}
	cat.MagFeed = parseMagFeed(pmt, u32(root+4*pmtMagFeed))
	for t := 0; t < 16; t++ {
		n, off := list(slot(pmtTools), t)
		if !valid(n, off, toolSize) {
			continue
		}
		for i := 0; i < n; i++ {
			add(fmt.Sprintf("03%02X%02X", t, i), "Tool", u32(off+i*toolSize))
		}
	}
	if len(cat.Items) < 100 || cat.Items[0].Name != "Saber" {
		return nil, fmt.Errorf("item table: unexpected layout (%d items)", len(cat.Items))
	}
	// Weapon specials follow the generic weapon names ("Draw" .. "Demon's").
	items := text[textItems]
	for i, n := range items {
		if n == "Draw" {
			cat.Specials = append([]string{""}, items[i:min(i+40, len(items))]...)
			break
		}
	}
	if len(text) > 274 {
		cat.Techniques = text[274]
	}
	return cat, nil
}

// texSet resolves texture names to images.
type texSet map[string]*image.NRGBA

func (s texSet) addPVM(d []byte) {
	ts, err := pvr.PVM(d)
	if err != nil {
		return
	}
	for _, t := range ts {
		if t.Texture != nil && t.Name != "" {
			if _, dup := s[t.Name]; !dup {
				s[t.Name] = t.Image
			}
		}
	}
}

// part parses an NJ file and resolves its textures by name.
func (s texSet) part(file []byte) (ninja.Part, error) {
	m, err := ninja.Parse(file)
	if err != nil {
		return ninja.Part{}, err
	}
	var tex []*image.NRGBA
	for _, n := range ninja.TextureNames(file) {
		tex = append(tex, s[n])
	}
	return ninja.Part{Model: m, Tex: tex}, nil
}

func writePNG(path string, img image.Image) error {
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return err
	}
	return os.WriteFile(path, b.Bytes(), 0o644)
}

// renderItem draws a model at a three-quarter view.
func renderItem(path string, p ninja.Part, size int) error {
	parts := []ninja.Part{p}
	img := ninja.Render(parts, ninja.Frame(parts, 35, -25, size, size), size, size)
	return writePNG(path, img)
}

// extractItems writes data/items: items.json and a picture per weapon
// class, mag and dropped-item box.
func extractItems(img *disc.Image, text Text, dir string, res *Result) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := img.ReadFile("PSO/ITEMPMT.PRS")
	if err != nil {
		return err
	}
	pmt, err := prs.Decompress(raw, 4<<20)
	if err != nil {
		return fmt.Errorf("item table: %w", err)
	}
	cat, err := parseItems(pmt, text)
	if err != nil {
		return err
	}
	tex := texSet{}
	if raw, err := img.ReadFile("PSO/ITEMTEXTURE.AFS"); err == nil {
		ents, _ := pvr.AFS(raw)
		for _, e := range ents {
			if d, err := prs.Decompress(e, 4<<20); err == nil {
				tex.addPVM(d)
			}
		}
	}
	var models [][]byte
	if raw, err := img.ReadFile("PSO/ITEMMODEL.AFS"); err == nil {
		models, _ = pvr.AFS(raw)
	}
	drawn := map[int]string{}
	draw := func(model int, file string) string {
		if f, ok := drawn[model]; ok {
			return f
		}
		drawn[model] = ""
		if model < 0 || model >= len(models) {
			return ""
		}
		d, err := prs.Decompress(models[model], 4<<20)
		if err != nil {
			return ""
		}
		p, err := tex.part(d)
		if err != nil || len(p.Model.Groups) == 0 {
			return ""
		}
		if renderItem(filepath.Join(dir, file), p, 160) != nil {
			return ""
		}
		drawn[model] = file
		res.Images++
		return file
	}
	for i := range cat.Items {
		it := &cat.Items[i]
		var c, n int
		switch it.Kind {
		case "Weapon":
			fmt.Sscanf(it.Code[2:4], "%X", &c)
			it.Image = draw(c-1, fmt.Sprintf("w%02x.png", c))
		case "Mag":
			fmt.Sscanf(it.Code[2:4], "%X", &n)
			it.Image = draw(magModels+n, fmt.Sprintf("m%02x.png", n))
		}
	}
	// Dropped items show as boxes (ITEM.BML ixm_box01-04).
	if raw, err := img.ReadFile("PSO/ITEM.BML"); err == nil {
		if files, err := arc.BML(raw); err == nil {
			for i := 1; i <= 4; i++ {
				name := fmt.Sprintf("box%d.png", i)
				f, ok := arc.Find(files, fmt.Sprintf("ixm_box%02d.nj", i))
				if !ok {
					break
				}
				nj, err1 := f.Unpack()
				tx, err2 := f.TexData()
				if err1 != nil || err2 != nil {
					break
				}
				ts := texSet{}
				ts.addPVM(tx)
				p, err := ts.part(nj)
				if err != nil || renderItem(filepath.Join(dir, name), p, 96) != nil {
					break
				}
				cat.Boxes = append(cat.Boxes, name)
				res.Images++
			}
		}
	}
	res.Items = len(cat.Items)
	return saveJSON(filepath.Join(dir, "items.json"), cat)
}

// LoadCatalog reads data/items/items.json.
func LoadCatalog(dataDir string) (*Catalog, error) {
	b, err := os.ReadFile(filepath.Join(dataDir, "items", "items.json"))
	if err != nil {
		return nil, err
	}
	c := &Catalog{}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, err
	}
	c.index()
	return c, nil
}

// index builds the code lookup.
func (c *Catalog) index() {
	c.byCode = map[string]*Item{}
	for i := range c.Items {
		c.byCode[c.Items[i].Code] = &c.Items[i]
	}
}

// item finds a catalog entry by code (catalogs made by hand, without
// index, are searched).
// Lookup finds an item by its six-digit code (nil when unknown or c is nil).
func (c *Catalog) Lookup(code string) *Item { return c.item(code) }

func (c *Catalog) item(code string) *Item {
	if c == nil {
		return nil
	}
	if c.byCode != nil {
		return c.byCode[code]
	}
	for i := range c.Items {
		if c.Items[i].Code == code {
			return &c.Items[i]
		}
	}
	return nil
}

// Described is an inventory item as the dashboard shows it.
type Described struct {
	Code     string `json:"code"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Detail   string `json:"detail,omitempty"` // grind, special, stack, percentages
	Image    string `json:"image,omitempty"`
	Equipped bool   `json:"equipped,omitempty"`
}

// Describe names an item from its 12 data bytes (nil catalog: kind only).
func (c *Catalog) Describe(d [12]byte) Described {
	out := Described{Kind: kindOf(d)}
	code := fmt.Sprintf("%02X%02X%02X", d[0], d[1], d[2])
	switch d[0] {
	case 0x01:
		code = fmt.Sprintf("01%02X%02X", d[1], d[2])
	case 0x02:
		code = fmt.Sprintf("02%02X", d[1])
	case 0x03:
		if d[1] == 0x02 {
			code = "0302" + fmt.Sprintf("%02X", d[4]) // disks: technique in byte 4, level in byte 2
		}
	case 0x04:
		code = "04"
	}
	out.Code = code
	if d[0] == 0x04 {
		out.Name = "Meseta"
		return out
	}
	var it *Item
	if c != nil {
		it = c.item(code)
		if it == nil && d[0] == 0x03 && d[1] == 0x02 {
			it = c.item("030200")
		}
	}
	if it != nil {
		out.Name, out.Image = it.Name, it.Image
	} else {
		out.Name = out.Kind + " " + code
	}
	var det []string
	switch d[0] {
	case 0x00:
		if c != nil && int(d[4]&0x3F) > 0 && int(d[4]&0x3F) < len(c.Specials) {
			out.Name = c.Specials[d[4]&0x3F] + " " + out.Name
		}
		if d[3] > 0 {
			det = append(det, fmt.Sprintf("+%d", d[3]))
		}
		var pct [6]int // native, a.beast, machine, dark, hit
		any := false
		for k := 0; k < 3; k++ {
			a, v := d[6+2*k], int8(d[7+2*k])
			if a >= 1 && a <= 5 {
				pct[a] = int(v)
				any = true
			}
		}
		if any {
			det = append(det, fmt.Sprintf("%d/%d/%d/%d|%d", pct[1], pct[2], pct[3], pct[4], pct[5]))
		}
	case 0x01:
		if d[1] == 0x01 && d[5] > 0 {
			det = append(det, fmt.Sprintf("%d slots", d[5]))
		}
	case 0x02:
		det = append(det, fmt.Sprintf("Lv.%d", d[2]))
	case 0x03:
		if d[1] == 0x02 {
			if c != nil && int(d[4]) < len(c.Techniques) {
				out.Name = "Disk:" + c.Techniques[d[4]]
			}
			det = append(det, fmt.Sprintf("Lv.%d", int(d[2])+1))
		} else if d[5] > 1 {
			det = append(det, fmt.Sprintf("x%d", d[5]))
		}
	}
	out.Detail = strings.Join(det, " ")
	return out
}

func kindOf(d [12]byte) string {
	switch d[0] {
	case 0:
		return "Weapon"
	case 1:
		switch d[1] {
		case 2:
			return "Shield"
		case 3:
			return "Unit"
		}
		return "Armor"
	case 2:
		return "Mag"
	case 3:
		return "Tool"
	case 4:
		return "Meseta"
	}
	return "Unknown"
}
