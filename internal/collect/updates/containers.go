// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package updates

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/UncleJS/tool_osTUI/internal/execx"
)

var podmanAutoUpdateArgs = []string{"auto-update", "--dry-run", "--format", "json"}

// Containers checks rootless container images with podman auto-update. It
// only covers running containers labelled io.containers.autoupdate.
type Containers struct{}

// Name implements Source.
func (Containers) Name() string { return SrcContainers }

// Check implements Source. podman auto-update exits non-zero when one
// container fails (e.g. its registry is unreachable) but still prints the
// results of the others; those are used, with the failure in the Note.
func (Containers) Check(ctx context.Context, r execx.Runner) (SourceResult, error) {
	res, err := r.Run(ctx, "podman", podmanAutoUpdateArgs...)
	if err != nil {
		return SourceResult{}, err
	}
	var partial string
	if res.ExitCode != 0 {
		if len(bytes.TrimSpace(res.Stdout)) == 0 {
			if needsPrivilege(res.Stderr) {
				return SourceResult{Skipped: SkipPrivilege}, nil
			}
			return SourceResult{}, cmdErr("podman auto-update", res)
		}
		partial = cmdErr("podman auto-update", res).Error()
	}
	items, total, err := ParsePodmanAutoUpdate(res.Stdout)
	if err != nil {
		if partial != "" {
			return SourceResult{}, errors.New(partial)
		}
		return SourceResult{}, err
	}
	out := SourceResult{Items: items}
	if total == 0 {
		out.Note = "no containers labelled io.containers.autoupdate"
	} else {
		out.Note = fmt.Sprintf("%d labelled container(s) checked", total)
	}
	if partial != "" {
		out.Note += "; " + partial
	}
	return out, nil
}

type autoUpdateEntry struct {
	Unit          string `json:"Unit"`
	Container     string `json:"Container"`
	ContainerName string `json:"ContainerName"`
	Image         string `json:"Image"`
	Policy        string `json:"Policy"`
	Updated       string `json:"Updated"`
}

// ParsePodmanAutoUpdate parses `podman auto-update --dry-run --format json`.
// It returns the entries whose Updated is "pending" and the number of
// labelled containers checked. podman prints nothing when no container is
// labelled for auto-update.
func ParsePodmanAutoUpdate(b []byte) ([]Item, int, error) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil, 0, nil
	}
	if i := bytes.IndexByte(b, '['); i > 0 {
		b = b[i:]
	}
	var entries []autoUpdateEntry
	if err := json.Unmarshal(b, &entries); err != nil {
		return nil, 0, fmt.Errorf("unexpected podman auto-update output: %w", err)
	}
	var items []Item
	for _, e := range entries {
		if e.Updated != "pending" {
			continue
		}
		name := e.ContainerName
		if name == "" {
			name = e.Container
		}
		items = append(items, Item{
			Source: SrcContainers, Name: name, To: "pending", Repo: e.Image, Type: e.Policy,
		})
	}
	sortItems(items)
	return items, len(entries), nil
}
