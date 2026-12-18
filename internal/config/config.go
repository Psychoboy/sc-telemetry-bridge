package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync"
)

type Config struct {
	Bind        string   `json:"bind"`
	Port        int      `json:"port"`
	GameAddress string   `json:"gameAddress"`
	Passphrase  string   `json:"passphrase"`
	APIToken    string   `json:"apiToken"`
	AllowedIPs  []string `json:"allowedIps"`

	ActionsEnabled bool                  `json:"actionsEnabled"`
	Actions        map[string]ActionRule `json:"actions"`

	// Texts are custom /api/text/{name} replies: templates with {field|filter} placeholders.
	Texts map[string]string `json:"texts"`

	// OverlayKey lets OBS browser sources read overlay data (only that) with ?key= in the URL.
	OverlayKey string             `json:"overlayKey"`
	Overlays   map[string]Overlay `json:"overlays"`
}

// Overlay is one OBS browser source page: live text lines, or pop-up alerts from events.
type Overlay struct {
	Kind    string       `json:"kind"`              // "text" or "alerts"
	Lines   []string     `json:"lines,omitempty"`   // text: one template per line
	ShowIf  string       `json:"showIf,omitempty"`  // text: field path that must be set and non-zero; !path for the opposite
	Events  []string     `json:"events,omitempty"`  // alerts: event types to show, empty for all
	Seconds int          `json:"seconds,omitempty"` // alerts: how long each one stays
	Style   OverlayStyle `json:"style"`
}

type OverlayStyle struct {
	Font       string `json:"font,omitempty"`
	Size       int    `json:"size,omitempty"`
	Color      string `json:"color,omitempty"`
	Background string `json:"background,omitempty"`
	Align      string `json:"align,omitempty"`
	Padding    int    `json:"padding,omitempty"`
	Radius     int    `json:"radius,omitempty"`
	Shadow     bool   `json:"shadow,omitempty"`
	CSS        string `json:"css,omitempty"`
}

// ActionRule allows one game action to be triggered through the API.
type ActionRule struct {
	Enabled     bool   `json:"enabled"`
	CooldownSec int    `json:"cooldownSec"`
	HoldMs      uint32 `json:"holdMs,omitempty"`
	Label       string `json:"label,omitempty"`
}

func defaults() Config {
	return Config{
		Bind:           "0.0.0.0",
		Port:           8742,
		GameAddress:    "127.0.0.1:2942",
		ActionsEnabled: true,
		Actions:        map[string]ActionRule{},
		Texts:          map[string]string{},
		Overlays:       map[string]Overlay{},
	}
}

type Store struct {
	path string
	mu   sync.RWMutex
	cfg  Config
}

// Load reads the config file, creating it with defaults and a fresh API token when missing.
func Load(path string) (*Store, error) {
	s := &Store{path: path, cfg: defaults()}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(data, &s.cfg); err != nil {
			return nil, err
		}
	}
	if s.cfg.APIToken == "" || s.cfg.OverlayKey == "" {
		if s.cfg.APIToken == "" {
			s.cfg.APIToken = NewToken()
		}
		if s.cfg.OverlayKey == "" {
			s.cfg.OverlayKey = NewToken()[:16]
		}
		if err := s.save(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.cfg
	c.AllowedIPs = append([]string(nil), s.cfg.AllowedIPs...)
	c.Actions = maps.Clone(s.cfg.Actions)
	c.Texts = maps.Clone(s.cfg.Texts)
	c.Overlays = maps.Clone(s.cfg.Overlays)
	return c
}

func (s *Store) Update(fn func(*Config)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.cfg)
	return s.save()
}

func (s *Store) save() error {
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func NewToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
