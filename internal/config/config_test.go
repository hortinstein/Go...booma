package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadCreatesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "server_config.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("config file not created")
	}
	if s.Get().Ships[0].Name == "" {
		t.Fatal("no default ship")
	}
}

func TestUpdatePersistsAndNotifies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	s, _ := Load(path)
	got := ""
	s.Subscribe(func(c Config) { got = c.Welcome.Banner })
	if _, err := s.Update(func(c *Config) error { c.Welcome.Banner = "$C2Hi"; return nil }); err != nil {
		t.Fatal(err)
	}
	if got != "$C2Hi" {
		t.Fatal("subscriber not notified")
	}
	s2, _ := Load(path)
	if s2.Get().Welcome.Banner != "$C2Hi" {
		t.Fatal("not persisted")
	}
	if _, err := s.Update(func(c *Config) error { c.Ships[0].Name = strings.Repeat("x", 20); return nil }); err == nil {
		t.Fatal("expected validation error")
	}
	if s.Get().Ships[0].Name == strings.Repeat("x", 20) {
		t.Fatal("invalid config applied")
	}
}

func TestWatchReloadsExternalEdits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	s, _ := Load(path)
	stop := make(chan struct{})
	defer close(stop)
	go s.Watch(20*time.Millisecond, stop)
	data, _ := os.ReadFile(path)
	time.Sleep(30 * time.Millisecond) // ensure a newer mtime
	edited := strings.Replace(string(data), `"server_name": "BoGoma"`, `"server_name": "Edited"`, 1)
	os.WriteFile(path, []byte(edited), 0o644)
	future := time.Now().Add(time.Second)
	os.Chtimes(path, future, future)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if s.Get().ServerName == "Edited" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("external edit not reloaded")
}
