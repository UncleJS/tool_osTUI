// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package security

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
)

// SELinux modes.
const (
	ModeEnforcing  = "enforcing"
	ModePermissive = "permissive"
	ModeDisabled   = "disabled"
)

// SELinux is the current SELinux state.
type SELinux struct {
	Mode       string // enforcing | permissive | disabled
	ConfigMode string // SELINUX= in /etc/selinux/config ("" if unreadable)
	Policy     string // SELINUXTYPE= (targeted, mls…)
	PolicyVers string // kernel policy version
	MLS        bool
	Err        string
}

// ReadSELinux reads selinuxfs below sysRoot (default "/") and the config
// file below etcRoot (default "/"). A missing selinuxfs means disabled.
func ReadSELinux(sysRoot, etcRoot string) SELinux {
	var s SELinux
	fsDir := filepath.Join(or(sysRoot, "/"), "sys/fs/selinux")
	b, err := os.ReadFile(filepath.Join(fsDir, "enforce"))
	switch {
	case err == nil && strings.TrimSpace(string(b)) == "1":
		s.Mode = ModeEnforcing
	case err == nil:
		s.Mode = ModePermissive
	case os.IsNotExist(err):
		s.Mode = ModeDisabled
	default:
		s.Mode = "unknown"
		s.Err = err.Error()
	}
	if v, err := os.ReadFile(filepath.Join(fsDir, "policyvers")); err == nil {
		s.PolicyVers = strings.TrimSpace(string(v))
	}
	if v, err := os.ReadFile(filepath.Join(fsDir, "mls")); err == nil {
		s.MLS = strings.TrimSpace(string(v)) == "1"
	}
	if cfg, err := os.ReadFile(filepath.Join(or(etcRoot, "/"), "etc/selinux/config")); err == nil {
		s.ConfigMode, s.Policy = parseSELinuxConfig(cfg)
	}
	return s
}

func parseSELinuxConfig(b []byte) (mode, policy string) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch strings.TrimSpace(k) {
		case "SELINUX":
			mode = strings.ToLower(v)
		case "SELINUXTYPE":
			policy = v
		}
	}
	return mode, policy
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
