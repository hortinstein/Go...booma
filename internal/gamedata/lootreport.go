package gamedata

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"html"
	"math"
	"os"
	"path/filepath"
	"strconv"
)

// The drop-table report: every table (each difficulty and Section ID) as
// one page and one spreadsheet, written next to loot.json when a disc is
// extracted. The page works opened straight from data/items (the item
// pictures sit beside it) and from the dashboard (/gamedata/items/...).

// Report file names in data/items.
const (
	LootReportHTML = "drop-tables.html"
	LootReportCSV  = "drop-tables.csv"
)

// WriteLootReport writes both reports from what is already extracted in
// dataDir. Item and enemy names are used when they were extracted.
func WriteLootReport(dataDir string) error {
	l, err := LoadLoot(dataDir)
	if err != nil {
		return err
	}
	cat, _ := LoadCatalog(dataDir)
	best, _ := LoadBestiary(dataDir)
	dir := filepath.Join(dataDir, "items")
	if err := os.WriteFile(filepath.Join(dir, LootReportCSV), lootCSV(l, cat, best), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, LootReportHTML), lootHTML(l, cat, best), 0o644)
}

type lootNames struct {
	l    *Loot
	cat  *Catalog
	best *Bestiary
}

func (n lootNames) enemy(kind, diff int) string {
	if n.best != nil {
		if s := n.best.Name(kind, diff == 3); s != "" {
			return s
		}
	}
	return fmt.Sprintf("enemy %d", kind)
}

func (n lootNames) item(code string) (name, image string) {
	if n.cat != nil {
		it := n.cat.item(code)
		if it == nil && len(code) >= 4 {
			it = n.cat.item(code[:4]) // mags
		}
		if it != nil {
			return it.Name, it.Image
		}
	}
	return "item " + code, ""
}

func at(list []string, i int) string {
	if i >= 0 && i < len(list) {
		return list[i]
	}
	return strconv.Itoa(i)
}

// oneIn writes a chance the way the dashboard does: 1/569, or a percent.
func oneIn(r float64) string {
	switch {
	case r <= 0:
		return "never"
	case r >= 0.5:
		return fmt.Sprintf("%d%%", int(math.Round(r*100)))
	}
	return "1/" + commas(int(math.Round(1/r)))
}

func commas(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func lootCSV(l *Loot, cat *Catalog, best *Bestiary) []byte {
	n := lootNames{l, cat, best}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.Write([]string{"difficulty", "section_id", "source", "drop_percent", "usually", "meseta_min", "meseta_max", "rare_code", "rare_item", "rare_rate", "rare_per_kill"})
	f := func(x float64) string { return strconv.FormatFloat(x, 'g', 6, 64) }
	for _, t := range l.Tables {
		d, s := at(l.Difficulties, t.Difficulty), at(l.SectionIDs, t.SectionID)
		for _, e := range t.Enemies {
			row := []string{d, s, n.enemy(e.Kind, t.Difficulty), strconv.Itoa(e.DropPercent), at(l.ItemClasses, e.ItemClass),
				strconv.Itoa(e.Meseta[0]), strconv.Itoa(e.Meseta[1]), "", "", "", ""}
			if e.Rare != nil {
				name, _ := n.item(e.Rare.Code)
				row[7], row[8], row[9], row[10] = e.Rare.Code, name, f(e.Rare.Rate), f(e.Rare.Rate*float64(e.DropPercent)/100)
			}
			w.Write(row)
		}
		for _, r := range t.BoxRares {
			name, _ := n.item(r.Code)
			w.Write([]string{d, s, "box in " + at(l.Areas, r.Area), "", "", "", "", r.Code, name, f(r.Rate), f(r.Rate)})
		}
	}
	w.Flush()
	return buf.Bytes()
}

func lootHTML(l *Loot, cat *Catalog, best *Bestiary) []byte {
	n := lootNames{l, cat, best}
	e := html.EscapeString
	var b bytes.Buffer
	p := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	itemCell := func(code string) string {
		name, img := n.item(code)
		if img != "" {
			return fmt.Sprintf(`<img src="%s" alt=""> %s`, e(img), e(name))
		}
		return e(name)
	}
	p(`<!doctype html><html lang="en"><meta charset="utf-8"><title>PSO Ver.2 drop tables</title>
<style>
body{font:14px system-ui,sans-serif;background:#0d1117;color:#e6edf3;margin:24px}
h1{color:#f0b429;margin:0 0 4px}h2{margin:32px 0 8px;border-bottom:1px solid #2d3542;padding-bottom:6px}
p,.sub{color:#8b949e}a{color:#58a6ff}
table{border-collapse:collapse;margin:8px 0 16px;font-size:13px}th,td{padding:4px 8px;border-bottom:1px solid #2d3542;text-align:left;vertical-align:middle}
th{color:#8b949e;font-weight:600;position:sticky;top:0;background:#0d1117}td.n,th.n{text-align:right}
img{width:22px;height:22px;vertical-align:middle;object-fit:contain}
.m td{min-width:110px}.m td:first-child{min-width:140px;font-weight:600}.k{color:#8b949e;font-size:12px}
details{margin:6px 0}summary{cursor:pointer;color:#58a6ff}
@media print{body{background:#fff;color:#000}th{background:#fff}}
</style>
<h1>PSO Ver.2 drop tables</h1>
<p>Read from this disc's ITEMPT/ITEMRT by BoGoma: %d tables, every difficulty and Section ID. The game leader's Section ID picks the table.
"Per kill" is the chance an enemy's rare drops from one kill: its drop chance times the rare rate.</p>
<p>Jump to: `, len(l.Tables))
	for d, name := range l.Difficulties {
		p(`<a href="#d%d">%s</a> · `, d, e(name))
	}
	p(`<a href="%s">all of it as a spreadsheet (CSV)</a></p>`, LootReportCSV)
	byKey := map[[2]int]LootTable{}
	for _, t := range l.Tables {
		byKey[[2]int{t.Difficulty, t.SectionID}] = t
	}
	for d, dname := range l.Difficulties {
		p(`<h2 id="d%d">%s: each enemy's rare by Section ID</h2><table class="m"><tr><th>Enemy</th>`, d, e(dname))
		for _, s := range l.SectionIDs {
			p(`<th>%s</th>`, e(s))
		}
		p(`</tr>`)
		// Rows in the first table's enemy order; cells match by enemy kind.
		first := byKey[[2]int{d, 0}]
		for _, en := range first.Enemies {
			p(`<tr><td>%s</td>`, e(n.enemy(en.Kind, d)))
			for s := range l.SectionIDs {
				var x *EnemyLoot
				for i, o := range byKey[[2]int{d, s}].Enemies {
					if o.Kind == en.Kind {
						x = &byKey[[2]int{d, s}].Enemies[i]
						break
					}
				}
				if x == nil || x.Rare == nil {
					p(`<td class="k">none</td>`)
					continue
				}
				p(`<td>%s<div class="k">%s per kill</div></td>`, itemCell(x.Rare.Code), oneIn(x.Rare.Rate*float64(x.DropPercent)/100))
			}
			p(`</tr>`)
		}
		p(`</table>`)
		for s, sname := range l.SectionIDs {
			t, ok := byKey[[2]int{d, s}]
			if !ok {
				continue
			}
			p(`<details><summary>%s · %s: the full table</summary><table><tr><th>Enemy</th><th class="n">Drops</th><th>Usually</th><th class="n">Meseta</th><th>Rare</th><th class="n">Rare rate</th><th class="n">Per kill</th></tr>`, e(dname), e(sname))
			for _, x := range t.Enemies {
				p(`<tr><td>%s</td><td class="n">%d%%</td><td>%s</td><td class="n">%d–%d</td>`, e(n.enemy(x.Kind, d)), x.DropPercent, e(at(l.ItemClasses, x.ItemClass)), x.Meseta[0], x.Meseta[1])
				if x.Rare != nil {
					p(`<td>%s</td><td class="n">%s</td><td class="n">%s</td></tr>`, itemCell(x.Rare.Code), oneIn(x.Rare.Rate), oneIn(x.Rare.Rate*float64(x.DropPercent)/100))
				} else {
					p(`<td class="k">none</td><td></td><td></td></tr>`)
				}
			}
			for _, r := range t.BoxRares {
				p(`<tr><td>Box in %s</td><td></td><td></td><td></td><td>%s</td><td class="n">%s</td><td class="n">%s</td></tr>`, e(at(l.Areas, r.Area)), itemCell(r.Code), oneIn(r.Rate), oneIn(r.Rate))
			}
			p(`</table></details>`)
		}
	}
	return b.Bytes()
}
