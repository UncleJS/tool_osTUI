// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package updates

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/UncleJS/tool_osTUI/internal/execx"
)

// fwupdmgr flags: --no-unreported-check and --no-metadata-check stop it from
// asking interactive questions (upload reports, refresh metadata now?).
// Metadata refresh is left to fwupd-refresh.timer.
var fwupdArgs = []string{"get-updates", "--json", "--no-unreported-check", "--no-metadata-check"}

// Firmware checks firmware updates via fwupd.
type Firmware struct{}

// Name implements Source.
func (Firmware) Name() string { return SrcFirmware }

// Check implements Source.
func (Firmware) Check(ctx context.Context, r execx.Runner) (SourceResult, error) {
	res, err := r.Run(ctx, "fwupdmgr", fwupdArgs...)
	if err != nil {
		return SourceResult{}, err
	}
	items, perr := ParseFwupdUpdates(res.Stdout)
	if perr == nil {
		return SourceResult{Items: items, Security: securityCount(items)}, nil
	}
	all := append(append([]byte{}, res.Stdout...), res.Stderr...)
	if fwupdNothing(all) || res.ExitCode == 2 {
		// fwupd exits 2 (FWUPD_ERROR_NOTHING_TO_DO) for "No updatable
		// devices" / "No updates available": that is zero, not an error.
		return SourceResult{}, nil
	}
	if needsPrivilege(all) {
		return SourceResult{Skipped: SkipPrivilege}, nil
	}
	if res.ExitCode != 0 {
		return SourceResult{}, cmdErr("fwupdmgr get-updates", res)
	}
	return SourceResult{}, fmt.Errorf("fwupdmgr get-updates: %w", perr)
}

func fwupdNothing(out []byte) bool {
	s := strings.ToLower(string(out))
	for _, k := range []string{"no updatable devices", "no updates available", "no upgrades for", "devices with the latest available firmware"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

type fwRelease struct {
	Version  string   `json:"Version"`
	RemoteID string   `json:"RemoteId"`
	Name     string   `json:"Name"`
	Summary  string   `json:"Summary"`
	Urgency  string   `json:"Urgency"`
	Issues   []string `json:"Issues"`
}

type fwDevice struct {
	Name     string      `json:"Name"`
	Vendor   string      `json:"Vendor"`
	Version  string      `json:"Version"`
	DeviceID string      `json:"DeviceId"`
	Releases []fwRelease `json:"Releases"`
}

// ParseFwupdUpdates parses `fwupdmgr get-updates --json`: one item per
// device with at least one release (the first release is the newest).
// A release listing CVEs ("Issues") counts as a security update.
func ParseFwupdUpdates(b []byte) ([]Item, error) {
	i := bytes.IndexByte(b, '{')
	if i < 0 {
		return nil, fmt.Errorf("no JSON in output")
	}
	var doc struct {
		Devices []fwDevice `json:"Devices"`
	}
	if err := json.Unmarshal(b[i:], &doc); err != nil {
		return nil, fmt.Errorf("unexpected fwupdmgr output: %w", err)
	}
	var items []Item
	for _, d := range doc.Devices {
		if len(d.Releases) == 0 {
			continue
		}
		rel := d.Releases[0]
		name := d.Name
		if name == "" {
			name = d.DeviceID
		}
		typ := "firmware"
		if rel.Urgency != "" && rel.Urgency != "unknown" {
			typ = "urgency " + rel.Urgency
		}
		it := Item{Source: SrcFirmware, Name: name, From: d.Version, To: rel.Version, Repo: rel.RemoteID, Type: typ}
		if len(rel.Issues) > 0 {
			it.Security = true
			it.Type = fmt.Sprintf("security (%d CVE)", len(rel.Issues))
		}
		items = append(items, it)
	}
	sortItems(items)
	return items, nil
}

// securityCount counts items flagged as security.
func securityCount(items []Item) int {
	n := 0
	for _, it := range items {
		if it.Security {
			n++
		}
	}
	return n
}
