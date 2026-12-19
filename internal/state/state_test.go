// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package state

import (
	"errors"
	"os"
	"testing"
)

func TestConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := Paths{ConfigDir: dir + "/cfg", StateDir: dir + "/st"}

	c, err := LoadConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Theme != "dark" || c.UpdateCheckHours != 6 || c.Refresh.Fast != 1 {
		t.Fatalf("defaults wrong: %+v", c)
	}
	c.Theme = "light"
	if err := SaveConfig(p, c); err != nil {
		t.Fatal(err)
	}
	c2, err := LoadConfig(p)
	if err != nil || c2.Theme != "light" {
		t.Fatalf("reload: %+v %v", c2, err)
	}
}

func TestBadConfigFallsBack(t *testing.T) {
	dir := t.TempDir()
	p := Paths{ConfigDir: dir, StateDir: dir}
	if err := os.WriteFile(p.ConfigFile(), []byte("theme = ["), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(p)
	if err == nil {
		t.Fatal("expected error")
	}
	if c.Theme != "dark" {
		t.Fatalf("fallback theme = %q", c.Theme)
	}
	if c.LoadErr() == nil {
		t.Fatal("load failure not recorded")
	}
	// Saving (e.g. after a theme toggle) must not replace the broken file.
	c.Theme = "light"
	if err := SaveConfig(p, c); !errors.Is(err, ErrConfigInvalid) {
		t.Fatalf("save err = %v", err)
	}
	b, err := os.ReadFile(p.ConfigFile())
	if err != nil || string(b) != "theme = [" {
		t.Fatalf("file overwritten: %q %v", b, err)
	}
	// A fresh default config still saves.
	d := Defaults()
	if d.LoadErr() != nil || SaveConfig(Paths{ConfigDir: t.TempDir()}, &d) != nil {
		t.Fatal("defaults must save")
	}
}

func TestJSONState(t *testing.T) {
	p := Paths{StateDir: t.TempDir()}
	var v struct{ N int }
	if err := LoadJSON(p, "x.json", &v); err != nil || v.N != 0 {
		t.Fatalf("missing file: %v %v", v, err)
	}
	v.N = 7
	if err := SaveJSON(p, "x.json", v); err != nil {
		t.Fatal(err)
	}
	var w struct{ N int }
	if err := LoadJSON(p, "x.json", &w); err != nil || w.N != 7 {
		t.Fatalf("reload: %v %v", w, err)
	}
}
