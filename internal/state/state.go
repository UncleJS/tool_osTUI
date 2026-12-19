// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

// Package state handles the user config (~/.config/ostui/config.toml) and
// persisted state (~/.local/state/ostui/*.json).
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// Paths are the per-user directories ostui writes to.
type Paths struct {
	ConfigDir string
	StateDir  string
}

// DefaultPaths resolves XDG directories with the usual fallbacks.
func DefaultPaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		cfg = filepath.Join(home, ".config")
	}
	st := os.Getenv("XDG_STATE_HOME")
	if st == "" {
		st = filepath.Join(home, ".local", "state")
	}
	return Paths{ConfigDir: filepath.Join(cfg, "ostui"), StateDir: filepath.Join(st, "ostui")}, nil
}

// ConfigFile is the TOML config path.
func (p Paths) ConfigFile() string { return filepath.Join(p.ConfigDir, "config.toml") }

// StateFile returns a JSON state file path inside StateDir.
func (p Paths) StateFile(name string) string { return filepath.Join(p.StateDir, name) }

// Config is the user configuration. Zero values are replaced by defaults.
type Config struct {
	// Theme is "dark" (default) or "light".
	Theme string `toml:"theme"`
	// UpdateCheckHours: auto-check updates on start if the last check is older.
	UpdateCheckHours int `toml:"update_check_hours"`
	// Mouse enables mouse clicks and wheel scrolling (default true). With it
	// on, hold Shift while dragging to select text in most terminals.
	Mouse *bool `toml:"mouse"`
	// Refresh intervals in seconds.
	Refresh RefreshConfig `toml:"refresh"`

	// loadErr records that the config file exists but could not be read;
	// SaveConfig then refuses to overwrite it with defaults.
	loadErr error
}

// LoadErr returns why the config file could not be loaded (nil if it
// loaded or does not exist). The config then holds the defaults.
func (c *Config) LoadErr() error {
	if c == nil {
		return nil
	}
	return c.loadErr
}

// MouseEnabled reports whether mouse support is on (the default).
func (c *Config) MouseEnabled() bool { return c == nil || c.Mouse == nil || *c.Mouse }

// RefreshConfig holds collector intervals in seconds.
type RefreshConfig struct {
	Fast     int `toml:"fast"`     // CPU, RAM, network
	Procs    int `toml:"procs"`    // processes
	Medium   int `toml:"medium"`   // disk, sensors, podman
	Systemd  int `toml:"systemd"`  // systemd units/timers
	Security int `toml:"security"` // security signals
}

// Defaults returns the default config.
func Defaults() Config {
	return Config{
		Theme:            "dark",
		UpdateCheckHours: 6,
		Refresh:          RefreshConfig{Fast: 1, Procs: 2, Medium: 5, Systemd: 30, Security: 300},
	}
}

func (c *Config) fill() {
	d := Defaults()
	if c.Theme != "light" {
		c.Theme = d.Theme
	}
	if c.UpdateCheckHours <= 0 {
		c.UpdateCheckHours = d.UpdateCheckHours
	}
	r := &c.Refresh
	for _, f := range []struct {
		v   *int
		def int
	}{{&r.Fast, d.Refresh.Fast}, {&r.Procs, d.Refresh.Procs}, {&r.Medium, d.Refresh.Medium}, {&r.Systemd, d.Refresh.Systemd}, {&r.Security, d.Refresh.Security}} {
		if *f.v <= 0 {
			*f.v = f.def
		}
	}
}

// LoadConfig reads the config, returning defaults if the file is missing.
// If the file exists but cannot be read or parsed, it returns the defaults
// together with the error, and the returned config remembers the failure
// (see LoadErr) so it is never saved over the user's file.
func LoadConfig(p Paths) (*Config, error) {
	c := Defaults()
	_, err := toml.DecodeFile(p.ConfigFile(), &c)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		d := Defaults()
		d.loadErr = fmt.Errorf("config %s: %w", p.ConfigFile(), err)
		return &d, d.loadErr
	}
	c.fill()
	return &c, nil
}

// ErrConfigInvalid is returned by SaveConfig for a config whose file failed
// to load: saving would replace the user's file with defaults.
var ErrConfigInvalid = errors.New("config file has errors; fix it first (not overwriting)")

// SaveConfig writes the config atomically. It refuses (ErrConfigInvalid)
// when the config came from a file that failed to load.
func SaveConfig(p Paths, c *Config) error {
	if c.LoadErr() != nil {
		return ErrConfigInvalid
	}
	if err := os.MkdirAll(p.ConfigDir, 0o755); err != nil {
		return err
	}
	return writeAtomic(p.ConfigFile(), func(f *os.File) error { return toml.NewEncoder(f).Encode(c) })
}

// LoadJSON decodes a state file into v. A missing file leaves v untouched.
func LoadJSON(p Paths, name string, v any) error {
	b, err := os.ReadFile(p.StateFile(name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// SaveJSON writes v to a state file atomically.
func SaveJSON(p Paths, name string, v any) error {
	if err := os.MkdirAll(p.StateDir, 0o755); err != nil {
		return err
	}
	return writeAtomic(p.StateFile(name), func(f *os.File) error {
		enc := json.NewEncoder(f)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	})
}

func writeAtomic(path string, write func(*os.File) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := write(tmp); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
