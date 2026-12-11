// Package quest models PSO v2 quests: a .bin (script + title/descriptions)
// and a .dat (per-floor objects, enemies and wave events). It can
//
//   - generate BoGoma's built-in starter quests entirely in Go,
//   - import existing DC quests (PRS-compressed .bin/.dat pairs),
//   - edit titles, descriptions, dialogue and enemy waves, and
//   - serialize back to PRS-compressed files the Dreamcast can load.
package quest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"bogoma/internal/prs"
)

// Quest is the editable representation of one quest.
type Quest struct {
	ID       string `json:"id"`
	Number   uint16 `json:"number"`
	Category string `json:"category"`
	Name     string `json:"name"`
	Short    string `json:"short_description"`
	Long     string `json:"long_description"`
	// Generated quests build their script from Dialogue on every save.
	Generated bool     `json:"generated"`
	Dialogue  []string `json:"dialogue,omitempty"`
	// Imported quests keep their original bytecode; Strings lists editable text.
	Code    []byte         `json:"code,omitempty"`
	Labels  []uint32       `json:"labels,omitempty"`
	Strings []ScriptString `json:"strings,omitempty"`
	Floors  []FloorData    `json:"floors"`
	Source  string         `json:"source"` // "builtin", "imported:<file>", "edited"
}

// Files is a compiled quest ready to send.
type Files struct {
	Bin, Dat           []byte // PRS-compressed
	BinPlain, DatPlain []byte
}

// Build compiles the quest to .bin/.dat (plain and PRS-compressed).
func (q *Quest) Build() (Files, error) {
	h := Header{Number: q.Number, Name: q.Name, Short: q.Short, Long: q.Long}
	var code []byte
	var labels []uint32
	if q.Generated {
		code, labels = generateScript(q.Dialogue)
	} else {
		if len(q.Code) == 0 {
			return Files{}, fmt.Errorf("quest %s has no script", q.ID)
		}
		edits := map[int]string{}
		for _, s := range FindStrings(q.Code) {
			for _, e := range q.Strings {
				if e.Offset == s.Offset && e.Text != s.Text {
					edits[s.Offset] = e.Text
				}
			}
		}
		code, labels = ReplaceStrings(q.Code, q.Labels, edits)
	}
	bin := BuildBin(h, code, labels)
	dat := SerializeDat(q.Floors)
	return Files{Bin: prs.Compress(bin), Dat: prs.Compress(dat), BinPlain: bin, DatPlain: dat}, nil
}

// Filenames used in the 44/13 download commands (max 16 chars, .bin/.dat).
func (q *Quest) BinFilename() string { return fmt.Sprintf("quest%d.bin", q.Number) }
func (q *Quest) DatFilename() string { return fmt.Sprintf("quest%d.dat", q.Number) }

// EnemyCount returns the number of enemies across all floors.
func (q *Quest) EnemyCount() int {
	n := 0
	for _, f := range q.Floors {
		n += len(f.Enemies)
	}
	return n
}

// Import builds a Quest from PRS-compressed .bin/.dat files.
func Import(id string, binPRS, datPRS []byte) (*Quest, error) {
	bin, err := prs.Decompress(binPRS, 1<<20)
	if err != nil {
		return nil, fmt.Errorf("%s.bin: %w", id, err)
	}
	dat, err := prs.Decompress(datPRS, 4<<20)
	if err != nil {
		return nil, fmt.Errorf("%s.dat: %w", id, err)
	}
	h, code, labels, err := ParseBin(bin)
	if err != nil {
		return nil, fmt.Errorf("%s.bin: %w", id, err)
	}
	floors, err := ParseDat(dat)
	if err != nil {
		return nil, fmt.Errorf("%s.dat: %w", id, err)
	}
	return &Quest{
		ID: id, Number: h.Number, Category: "Imported", Name: h.Name, Short: h.Short, Long: h.Long,
		Code: code, Labels: labels, Strings: FindStrings(code), Floors: floors, Source: "imported",
	}, nil
}

// Catalog holds all known quests and persists edits to dir.
type Catalog struct {
	mu     sync.RWMutex
	dir    string
	quests map[string]*Quest
	cache  map[string]Files
}

// NewCatalog loads built-in quests, imported .bin/.dat pairs and .qst files
// found in dir, and saved edits (<id>.quest.json) which take precedence.
func NewCatalog(dir string) (*Catalog, []error) {
	c := &Catalog{dir: dir, quests: map[string]*Quest{}, cache: map[string]Files{}}
	var errs []error
	for _, q := range Builtins() {
		c.quests[q.ID] = q
	}
	if dir == "" {
		return c, nil
	}
	os.MkdirAll(dir, 0o755)
	bins, _ := filepath.Glob(filepath.Join(dir, "*.bin"))
	for _, binPath := range bins {
		base := strings.TrimSuffix(filepath.Base(binPath), ".bin")
		datPath := filepath.Join(dir, base+".dat")
		if _, err := os.Stat(datPath); err != nil {
			// newserv-style names: q058-dc-e.bin + q058-dc.dat
			if i := strings.LastIndex(base, "-"); i > 0 {
				datPath = filepath.Join(dir, base[:i]+".dat")
			}
		}
		b, err1 := os.ReadFile(binPath)
		d, err2 := os.ReadFile(datPath)
		if err1 != nil || err2 != nil {
			errs = append(errs, fmt.Errorf("quest %s: missing .dat", base))
			continue
		}
		q, err := Import(base, b, d)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		q.Source = "imported:" + filepath.Base(binPath)
		c.quests[q.ID] = q
	}
	qsts, _ := filepath.Glob(filepath.Join(dir, "*.qst"))
	for _, p := range qsts {
		data, err := os.ReadFile(p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		base := strings.TrimSuffix(filepath.Base(p), ".qst")
		q, err := ImportQST(base, data)
		if err != nil {
			errs = append(errs, fmt.Errorf("quest %s: %w", filepath.Base(p), err))
			continue
		}
		q.Source = "imported:" + filepath.Base(p)
		c.quests[q.ID] = q
	}
	saved, _ := filepath.Glob(filepath.Join(dir, "*.quest.json"))
	for _, p := range saved {
		data, err := os.ReadFile(p)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var q Quest
		if err := json.Unmarshal(data, &q); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p, err))
			continue
		}
		c.quests[q.ID] = &q
	}
	return c, errs
}

// List returns all quests sorted by category then name.
func (c *Catalog) List() []*Quest {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]*Quest, 0, len(c.quests))
	for _, q := range c.quests {
		out = append(out, q)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Get returns a deep copy of a quest.
func (c *Catalog) Get(id string) (*Quest, bool) {
	c.mu.RLock()
	q, ok := c.quests[id]
	c.mu.RUnlock()
	if !ok {
		return nil, false
	}
	data, _ := json.Marshal(q)
	var cp Quest
	json.Unmarshal(data, &cp)
	return &cp, true
}

// Files returns the compiled (cached) files for a quest.
func (c *Catalog) Files(id string) (Files, error) {
	c.mu.RLock()
	f, ok := c.cache[id]
	q := c.quests[id]
	c.mu.RUnlock()
	if ok {
		return f, nil
	}
	if q == nil {
		return Files{}, fmt.Errorf("no quest %q", id)
	}
	f, err := q.Build()
	if err != nil {
		return Files{}, err
	}
	c.mu.Lock()
	c.cache[id] = f
	c.mu.Unlock()
	return f, nil
}

// Save validates, compiles and stores a quest (persisting it as JSON plus the
// exported .bin/.dat and .qst under dir/export for use with other tools).
func (c *Catalog) Save(q *Quest) (Files, error) {
	if q.ID == "" {
		return Files{}, fmt.Errorf("quest id required")
	}
	if len(q.Name) > nameLen-1 {
		return Files{}, fmt.Errorf("title is limited to %d characters", nameLen-1)
	}
	if len(q.Short) > shortLen-1 || len(q.Long) > longLen-1 {
		return Files{}, fmt.Errorf("description too long (short <= %d, long <= %d)", shortLen-1, longLen-1)
	}
	f, err := q.Build()
	if err != nil {
		return Files{}, err
	}
	q.Source = "edited"
	c.mu.Lock()
	c.quests[q.ID] = q
	c.cache[q.ID] = f
	c.mu.Unlock()
	if c.dir != "" {
		data, _ := json.MarshalIndent(q, "", "  ")
		if err := os.WriteFile(filepath.Join(c.dir, q.ID+".quest.json"), data, 0o644); err != nil {
			return f, err
		}
		exp := filepath.Join(c.dir, "export")
		os.MkdirAll(exp, 0o755)
		os.WriteFile(filepath.Join(exp, q.ID+".bin"), f.Bin, 0o644)
		os.WriteFile(filepath.Join(exp, q.ID+".dat"), f.Dat, 0o644)
		os.WriteFile(filepath.Join(exp, q.ID+".qst"), EncodeQST(q.Name, map[string][]byte{q.BinFilename(): f.Bin, q.DatFilename(): f.Dat}), 0o644)
	}
	return f, nil
}

// Reset discards saved edits for a built-in quest.
func (c *Catalog) Reset(id string) error {
	for _, b := range Builtins() {
		if b.ID == id {
			c.mu.Lock()
			c.quests[id] = b
			delete(c.cache, id)
			c.mu.Unlock()
			if c.dir != "" {
				os.Remove(filepath.Join(c.dir, id+".quest.json"))
			}
			return nil
		}
	}
	return fmt.Errorf("%s is not a built-in quest", id)
}
