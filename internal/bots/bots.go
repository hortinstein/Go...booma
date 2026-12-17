// Package bots defines BoGoma's server-side bots: characters the server
// itself puts in a lobby or game. A bot has no Dreamcast behind it; the
// server sends the packets a real client would (joining, chat, movement)
// so players see it standing in the lobby, and it can drop items the server
// makes up.
//
// This package holds what a bot *is*: its definition (saved in
// data/bots.json), its behaviour script, its chat rules and the item
// descriptions it drops. internal/server runs them.
package bots

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"bogoma/internal/gamedata"
	"bogoma/internal/protocol"
)

// Def is one bot, as saved and as the dashboard edits it.
type Def struct {
	ID        string `json:"id"`   // short slug, set on create
	Name      string `json:"name"` // character name, up to 12 characters
	Class     int    `json:"class"`
	SectionID int    `json:"section_id"`
	Level     int    `json:"level"`
	// Where the bot stands: ship index, block (1-based) and lobby (1-15).
	Ship  int `json:"ship"`
	Block int `json:"block"`
	Lobby int `json:"lobby"`
	// Autostart puts the bot in its lobby when the server starts.
	Autostart bool `json:"autostart"`
	// Greeting is said when a player enters the bot's room ("" says nothing).
	Greeting string `json:"greeting"`
	// Script is the behaviour loop (see ParseScript).
	Script string `json:"script"`
	// Rules answer chat; the first rule that matches wins.
	Rules []Rule `json:"rules"`
	// Tag marks the weapons this bot drops (see SetTag). 0 leaves them
	// unmarked.
	Tag byte `json:"tag"`
	// Look is what the bot looks like; nil gives a look picked from its
	// name. Clamped to what its class can wear when saved.
	Look *protocol.Appearance `json:"look,omitempty"`
}

// Rule is one chat response.
type Rule struct {
	// Match is a list of words or phrases separated by "|", matched
	// case-insensitively anywhere in the line. "*" matches any line.
	Match string `json:"match"`
	// Reply is said back; {name} is the speaker, {bot} the bot, {item} the
	// item dropped (if any).
	Reply string `json:"reply"`
	// Drop is an item to drop for the speaker (see ParseItem); "" drops none.
	Drop string `json:"drop"`
	// Cooldown is the seconds before the same player can trigger this rule
	// again (0: no limit).
	Cooldown int `json:"cooldown"`
}

// Matches reports whether the rule answers text: one of its words or
// phrases appears in it as whole words ("hi" doesn't match "this").
func (r Rule) Matches(text string) bool {
	text = " " + strings.Join(words(text), " ") + " "
	for _, w := range strings.Split(r.Match, "|") {
		if strings.TrimSpace(w) == "*" {
			return true
		}
		if ws := words(w); len(ws) > 0 && strings.Contains(text, " "+strings.Join(ws, " ")+" ") {
			return true
		}
	}
	return false
}

// words lowercases s and splits it at anything but letters and digits.
func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// Fill replaces {name}, {bot} and {item} in a reply.
func Fill(tmpl, speaker, bot, item string) string {
	return strings.NewReplacer("{name}", speaker, "{bot}", bot, "{item}", item).Replace(tmpl)
}

// MaxNameLen is the longest character name the client shows.
const MaxNameLen = 12

// Validate checks a definition and fills defaults. parse reads the items
// it drops (Store.Resolve; nil: ParseItem with the built-in names).
func (d *Def) Validate(parse func(string) (Item, error)) error {
	if parse == nil {
		parse = func(spec string) (Item, error) { return ParseItem(spec, nil) }
	}
	d.Name = strings.TrimSpace(d.Name)
	if d.Name == "" {
		return errors.New("a bot needs a name")
	}
	if utf8.RuneCountInString(d.Name) > MaxNameLen {
		return fmt.Errorf("name %q is longer than %d characters", d.Name, MaxNameLen)
	}
	if d.Class < 0 || d.Class > 8 {
		return fmt.Errorf("class %d is not 0-8", d.Class)
	}
	if d.SectionID < 0 || d.SectionID > 9 {
		return fmt.Errorf("section ID %d is not 0-9", d.SectionID)
	}
	if d.Level < 1 {
		d.Level = 1
	}
	if d.Level > 200 {
		d.Level = 200
	}
	if d.Block < 1 {
		d.Block = 1
	}
	if d.Lobby < 1 || d.Lobby > 15 {
		d.Lobby = 1
	}
	if d.Ship < 0 {
		d.Ship = 0
	}
	if d.Look != nil {
		l := d.Look.Clamp(d.Class)
		d.Look = &l
	}
	steps, err := ParseScript(d.Script)
	if err != nil {
		return err
	}
	for _, st := range steps {
		if st.Op == "drop" {
			if _, err := parse(st.Item); err != nil {
				return fmt.Errorf("script line %d: %v", st.Line, err)
			}
		}
	}
	for i, r := range d.Rules {
		if strings.TrimSpace(r.Match) == "" {
			return fmt.Errorf("chat rule %d has nothing to match", i+1)
		}
		if r.Drop != "" {
			if _, err := parse(r.Drop); err != nil {
				return fmt.Errorf("chat rule %d: %v", i+1, err)
			}
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Store: data/bots.json

// Store keeps the bot definitions and saves them to a JSON file.
type Store struct {
	mu   sync.Mutex
	path string // "" keeps them in memory only
	defs map[string]Def

	// Catalog names items when checking drops; nil (or returning nil)
	// uses the built-in list.
	Catalog func() *gamedata.Catalog
	// Library holds the items made in the item workshop ("@id"); nil: none.
	Library *Library
}

// Open loads path (a missing file is an empty store).
func Open(path string) (*Store, error) {
	s := &Store{path: path, defs: map[string]Def{}}
	if path == "" {
		return s, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Def
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, d := range list {
		s.defs[d.ID] = d
	}
	return s, nil
}

// List returns every definition, by name.
func (s *Store) List() []Def {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Def, 0, len(s.defs))
	for _, d := range s.defs {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// Get returns one definition.
func (s *Store) Get(id string) (Def, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.defs[id]
	return d, ok
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// Put validates and saves d. A new bot (empty ID) gets an ID and, if it
// has none, a free tag.
func (s *Store) Put(d Def) (Def, error) {
	var cat *gamedata.Catalog
	if s.Catalog != nil {
		cat = s.Catalog()
	}
	if err := d.Validate(func(spec string) (Item, error) { return s.Resolve(spec, cat) }); err != nil {
		return d, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.defs {
		if o.ID != d.ID && strings.EqualFold(o.Name, d.Name) {
			return d, fmt.Errorf("another bot is already called %s", d.Name)
		}
		if o.ID != d.ID && d.Tag != 0 && o.Tag == d.Tag {
			return d, fmt.Errorf("tag %d is already %s's", d.Tag, o.Name)
		}
	}
	if d.ID == "" {
		base := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(d.Name), "-"), "-")
		if base == "" {
			base = "bot"
		}
		d.ID = base
		for n := 2; s.defs[d.ID].ID != ""; n++ {
			d.ID = fmt.Sprintf("%s-%d", base, n)
		}
		if d.Tag == 0 {
			d.Tag = s.freeTagLocked()
		}
	}
	s.defs[d.ID] = d
	return d, s.saveLocked()
}

func (s *Store) freeTagLocked() byte {
	used := map[byte]bool{}
	for _, d := range s.defs {
		used[d.Tag] = true
	}
	for t := 1; t < 256; t++ {
		if !used[byte(t)] {
			return byte(t)
		}
	}
	return 0
}

// Delete removes a definition.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.defs, id)
	return s.saveLocked()
}

// ByTag finds the bot that owns a tag.
func (s *Store) ByTag(tag byte) (Def, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.defs {
		if tag != 0 && d.Tag == tag {
			return d, true
		}
	}
	return Def{}, false
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	list := make([]Def, 0, len(s.defs))
	for _, d := range s.defs {
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Example is the bot the dashboard offers to create first.
func Example() Def {
	return Def{
		Name: "Gifty", Class: 3, SectionID: 6, Level: 20, Block: 1, Lobby: 1,
		Greeting: "Welcome, {name}! Say \"gift\" in a game and I'll find you something.",
		Script:   "# runs top to bottom, then starts over\nwait 5\nsay Ask me for a gift!\nwait 60\n",
		Rules: []Rule{
			{Match: "hello|hi|hey", Reply: "Hi {name}!", Cooldown: 10},
			{Match: "gift|present", Reply: "Here you go, {name}: {item}!", Drop: "Saber +3", Cooldown: 60},
		},
		Look: &protocol.Appearance{NameColor: 0xFFFFFFFF, Costume: 2, Skin: 1, Face: 2, Hair: 3,
			HairRGB: [3]uint16{220, 140, 40}, ProportionX: 0.5, ProportionY: 0.6},
	}
}
