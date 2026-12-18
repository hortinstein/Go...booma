package bots

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"bogoma/internal/gamedata"
)

// The item library: items made in the dashboard's item workshop (a catalog
// item plus its rolls: grind, special, attributes, slots, bonuses, stack…),
// saved by name so bots can drop them. A bot refers to one as "@id" in a
// chat answer, a script drop line or a manual drop.

// CustomItem is one saved item.
type CustomItem struct {
	ID    string             `json:"id"`    // slug from the label, set on create
	Label string             `json:"label"` // what bots call it in chat ({item})
	Note  string             `json:"note,omitempty"`
	Spec  gamedata.BuildSpec `json:"spec"`
	Hex   string             `json:"hex"`            // data1 as built when saved; what is dropped
	Hex2  string             `json:"hex2,omitempty"` // data2 (mags)
}

// MaxLabelLen bounds a custom item's label (it goes into chat lines).
const MaxLabelLen = 40

// Library keeps custom items and saves them to a JSON file.
type Library struct {
	mu    sync.Mutex
	path  string // "" keeps them in memory only
	items map[string]CustomItem

	// Catalog checks items against the disc's item table when saving; nil
	// (or returning nil) checks only the layouts.
	Catalog func() *gamedata.Catalog
}

// OpenLibrary loads path (a missing file is an empty library).
func OpenLibrary(path string) (*Library, error) {
	l := &Library{path: path, items: map[string]CustomItem{}}
	if path == "" {
		return l, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	var list []CustomItem
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, it := range list {
		l.items[it.ID] = it
	}
	return l, nil
}

func (l *Library) catalog() *gamedata.Catalog {
	if l.Catalog == nil {
		return nil
	}
	return l.Catalog()
}

// List returns every item, by label.
func (l *Library) List() []CustomItem {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]CustomItem, 0, len(l.items))
	for _, it := range l.items {
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Label) < strings.ToLower(out[j].Label) })
	return out
}

// Get returns one item.
func (l *Library) Get(id string) (CustomItem, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	it, ok := l.items[id]
	return it, ok
}

// Put builds and saves it. A new item (empty ID) gets an ID from its label.
func (l *Library) Put(it CustomItem) (CustomItem, error) {
	it.Label = strings.TrimSpace(it.Label)
	if it.Label == "" {
		return it, errors.New("give the item a name")
	}
	if utf8.RuneCountInString(it.Label) > MaxLabelLen {
		return it, fmt.Errorf("name is longer than %d characters", MaxLabelLen)
	}
	if strings.ContainsAny(it.Label, "\t\n") {
		return it, errors.New("the name can't have tabs or line breaks")
	}
	built, err := l.catalog().Build(it.Spec)
	if err != nil {
		return it, err
	}
	it.Hex, it.Hex2 = built.Hex, built.Hex2
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, o := range l.items {
		if o.ID != it.ID && strings.EqualFold(o.Label, it.Label) {
			return it, fmt.Errorf("there is already an item called %s", it.Label)
		}
	}
	if it.ID == "" {
		base := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(it.Label), "-"), "-")
		if base == "" {
			base = "item"
		}
		it.ID = base
		for n := 2; l.items[it.ID].ID != ""; n++ {
			it.ID = fmt.Sprintf("%s-%d", base, n)
		}
	} else if _, ok := l.items[it.ID]; !ok {
		return it, fmt.Errorf("no item @%s", it.ID)
	}
	l.items[it.ID] = it
	return it, l.saveLocked()
}

// Delete removes an item.
func (l *Library) Delete(id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.items[id]; !ok {
		return fmt.Errorf("no item @%s", id)
	}
	delete(l.items, id)
	return l.saveLocked()
}

// item turns a saved item into a drop.
func (it CustomItem) item() (Item, error) {
	b, err := hex.DecodeString(it.Hex)
	if err != nil || len(b) != 12 {
		return Item{}, fmt.Errorf("@%s: its saved bytes are damaged; save it again in the item workshop", it.ID)
	}
	var out Item
	copy(out.Data1[:], b)
	if it.Hex2 != "" {
		b2, err := hex.DecodeString(it.Hex2)
		if err != nil || len(b2) != 4 {
			return Item{}, fmt.Errorf("@%s: its saved bytes are damaged; save it again in the item workshop", it.ID)
		}
		copy(out.Data2[:], b2)
	}
	out.Name = it.Label
	return out, nil
}

func (l *Library) saveLocked() error {
	if l.path == "" {
		return nil
	}
	list := make([]CustomItem, 0, len(l.items))
	for _, it := range l.items {
		list = append(list, it)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o755); err != nil {
		return err
	}
	tmp := l.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, l.path)
}

// Resolve reads an item spec as ParseItem does, plus "@id" for a library
// item.
func (s *Store) Resolve(spec string, cat *gamedata.Catalog) (Item, error) {
	t := strings.TrimSpace(spec)
	if id, ok := strings.CutPrefix(t, "@"); ok {
		if s.Library == nil {
			return Item{}, errors.New("there is no item library on this server")
		}
		it, ok := s.Library.Get(strings.ToLower(strings.TrimSpace(id)))
		if !ok {
			return Item{}, fmt.Errorf("no item @%s in the item library", id)
		}
		return it.item()
	}
	return ParseItem(spec, cat)
}

// UsesItem lists the bots whose answers or script drop library item id.
func (s *Store) UsesItem(id string) []string {
	var out []string
	for _, d := range s.List() {
		used := false
		for _, r := range d.Rules {
			used = used || refers(r.Drop, id)
		}
		if steps, err := ParseScript(d.Script); err == nil {
			for _, st := range steps {
				used = used || (st.Op == "drop" && refers(st.Item, id))
			}
		}
		if used {
			out = append(out, d.Name)
		}
	}
	return out
}

func refers(spec, id string) bool {
	return strings.EqualFold(strings.TrimSpace(spec), "@"+id)
}
