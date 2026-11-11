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

const (
	flatpakUpdateCols = "--columns=application,name,version,branch,origin,arch"
	flatpakListCols   = "--columns=application,version,branch,arch"
)

// Flatpak checks both the user and the system installation.
type Flatpak struct{}

// Name implements Source.
func (Flatpak) Name() string { return SrcFlatpak }

// FlatpakRef is one row of `flatpak remote-ls --updates`.
type FlatpakRef struct {
	Application string `json:"application_id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Branch      string `json:"branch"`
	Origin      string `json:"origin"`
	Arch        string `json:"arch"`
}

// Check implements Source.
func (Flatpak) Check(ctx context.Context, r execx.Runner) (SourceResult, error) {
	var out SourceResult
	var errs []string
	ok := 0
	for _, inst := range []string{"user", "system"} {
		res, err := r.Run(ctx, "flatpak", "remote-ls", "--"+inst, "--updates", "--json", flatpakUpdateCols)
		if err != nil {
			return SourceResult{}, err // not installed or context expired
		}
		if res.ExitCode != 0 {
			errs = append(errs, inst+": "+cmdErr("flatpak remote-ls", res).Error())
			continue
		}
		refs, err := ParseFlatpakUpdates(res.Stdout)
		if err != nil {
			errs = append(errs, inst+": "+err.Error())
			continue
		}
		ok++
		if len(refs) == 0 {
			continue
		}
		installed := map[string]string{}
		if lr, err := r.Run(ctx, "flatpak", "list", "--"+inst, flatpakListCols); err == nil && lr.ExitCode == 0 {
			installed = ParseFlatpakList(lr.Stdout)
		}
		for _, f := range refs {
			to := f.Version
			if to == "" {
				to = f.Branch
			}
			from := installed[flatpakKey(f.Application, f.Branch, f.Arch)]
			if from == "" {
				from = f.Branch
			}
			out.Items = append(out.Items, Item{
				Source: SrcFlatpak, Name: f.Application, From: from, To: to,
				Repo: f.Origin, Type: inst,
			})
		}
	}
	if ok == 0 {
		return SourceResult{}, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	if len(errs) > 0 {
		out.Note = strings.Join(errs, "; ")
	}
	sortItems(out.Items)
	return out, nil
}

func flatpakKey(app, branch, arch string) string { return app + "/" + arch + "/" + branch }

// ParseFlatpakUpdates parses `flatpak remote-ls --updates --json --columns=…`.
// flatpak prints nothing at all when there are no updates. Tab-separated
// output (older flatpak without --json) is accepted too, in the column order
// application, name, version, branch, origin, arch.
func ParseFlatpakUpdates(b []byte) ([]FlatpakRef, error) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil, nil
	}
	if b[0] == '[' {
		var refs []FlatpakRef
		if err := json.Unmarshal(b, &refs); err != nil {
			return nil, fmt.Errorf("unexpected flatpak output: %w", err)
		}
		return refs, nil
	}
	var refs []FlatpakRef
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(strings.TrimRight(l, "\r"), "\t")
		if len(f) < 6 {
			continue
		}
		refs = append(refs, FlatpakRef{Application: f[0], Name: f[1], Version: f[2], Branch: f[3], Origin: f[4], Arch: f[5]})
	}
	return refs, nil
}

// ParseFlatpakList parses `flatpak list --columns=application,version,branch,arch`
// into app/arch/branch → version.
func ParseFlatpakList(b []byte) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(strings.TrimRight(l, "\r"), "\t")
		if len(f) < 4 {
			continue
		}
		m[flatpakKey(f[0], f[2], f[3])] = f[1]
	}
	return m
}
