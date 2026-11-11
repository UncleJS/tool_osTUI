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

// dnf5 command lines. check-upgrade --json prints {"upgrades":[…]} (or {}
// when there is nothing) and exits 0; without --json it exits 100 when
// upgrades are available, so both 0 and 100 are accepted.
var (
	dnfCheckArgs    = []string{"check-upgrade", "--json"}
	dnfAdvisoryArgs = []string{"advisory", "list", "--updates", "--json"}
	rpmQueryArgs    = []string{"-qa", "--queryformat", `%{NAME}.%{ARCH} %{EVR}\n`}
)

// DNF checks pending RPM upgrades with dnf5 as the current user (using the
// user's own metadata cache, no root needed).
type DNF struct{}

// Name implements Source.
func (DNF) Name() string { return SrcDNF }

// Check implements Source.
func (DNF) Check(ctx context.Context, r execx.Runner) (SourceResult, error) {
	res, err := r.Run(ctx, "dnf", dnfCheckArgs...)
	if err != nil {
		return SourceResult{}, err
	}
	if res.ExitCode != 0 && res.ExitCode != 100 {
		if needsPrivilege(res.Stderr) {
			return SourceResult{Skipped: SkipPrivilege}, nil
		}
		return SourceResult{}, cmdErr("dnf check-upgrade", res)
	}
	items, perr := ParseDNFCheckUpgrade(res.Stdout)
	if perr != nil {
		return SourceResult{}, fmt.Errorf("dnf check-upgrade: %w", perr)
	}
	out := SourceResult{Items: items}
	if len(items) == 0 {
		return out, nil
	}

	// Installed versions ("from"); optional.
	if rr, err := r.Run(ctx, "rpm", rpmQueryArgs...); err == nil && rr.ExitCode == 0 {
		inst := ParseRPMInstalled(rr.Stdout)
		for i := range items {
			items[i].From = inst[items[i].Name]
		}
	}

	// Advisory types; optional (the count of security advisories needs it).
	ar, err := r.Run(ctx, "dnf", dnfAdvisoryArgs...)
	if err != nil || (ar.ExitCode != 0 && len(bytes.TrimSpace(ar.Stdout)) == 0) {
		out.Note = "advisories unavailable"
		return out, nil
	}
	advs, err := ParseDNFAdvisories(ar.Stdout)
	if err != nil {
		out.Note = "advisories unavailable"
		return out, nil
	}
	out.Security = ApplyAdvisories(items, advs)
	return out, nil
}

type dnfUpgrade struct {
	Name       string `json:"name"`
	Arch       string `json:"arch"`
	EVR        string `json:"evr"`
	Repository string `json:"repository"`
}

// ParseDNFCheckUpgrade parses `dnf check-upgrade --json` (dnf5). Item.Name
// is "name.arch" so it matches rpm/dnf conventions.
func ParseDNFCheckUpgrade(b []byte) ([]Item, error) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil, fmt.Errorf("empty output")
	}
	if i := bytes.IndexByte(b, '{'); i > 0 {
		b = b[i:]
	}
	var doc struct {
		Upgrades []dnfUpgrade `json:"upgrades"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("unexpected output: %w", err)
	}
	items := make([]Item, 0, len(doc.Upgrades))
	for _, u := range doc.Upgrades {
		items = append(items, Item{
			Source: SrcDNF, Name: u.Name + "." + u.Arch, To: u.EVR, Repo: u.Repository,
		})
	}
	sortItems(items)
	return items, nil
}

// ParseRPMInstalled parses `rpm -qa --queryformat '%{NAME}.%{ARCH} %{EVR}\n'`
// into name.arch → evr. For install-only packages (kernel) the last line wins.
func ParseRPMInstalled(b []byte) map[string]string {
	m := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) == 2 {
			m[f[0]] = f[1]
		}
	}
	return m
}

// Advisory is one entry of `dnf advisory list --json`.
type Advisory struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Severity string `json:"severity"`
	NEVRA    string `json:"nevra"`
}

// ParseDNFAdvisories parses `dnf advisory list --updates --json` (dnf5).
func ParseDNFAdvisories(b []byte) ([]Advisory, error) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 {
		return nil, nil
	}
	if i := bytes.IndexByte(b, '['); i > 0 {
		b = b[i:]
	}
	var advs []Advisory
	if err := json.Unmarshal(b, &advs); err != nil {
		return nil, fmt.Errorf("unexpected advisory output: %w", err)
	}
	return advs, nil
}

// nevra builds "name-evr.arch" for a dnf item (Name is "name.arch").
func nevra(it Item) []string {
	name, arch := it.Name, ""
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		name, arch = name[:i], name[i+1:]
	}
	evr := it.To
	keys := []string{name + "-" + evr + "." + arch}
	if j := strings.IndexByte(evr, ':'); j >= 0 {
		keys = append(keys, name+"-"+evr[j+1:]+"."+arch)
	} else {
		keys = append(keys, name+"-0:"+evr+"."+arch)
	}
	return keys
}

// ApplyAdvisories sets Type/Security on dnf items and returns the number of
// distinct security advisories that apply to them.
func ApplyAdvisories(items []Item, advs []Advisory) int {
	byNEVRA := map[string][]Advisory{}
	for _, a := range advs {
		byNEVRA[a.NEVRA] = append(byNEVRA[a.NEVRA], a)
	}
	security := map[string]bool{}
	for i := range items {
		var list []Advisory
		for _, k := range nevra(items[i]) {
			if l, ok := byNEVRA[k]; ok {
				list = l
				break
			}
		}
		best := Advisory{}
		for _, a := range list {
			if a.Type == "security" {
				security[a.Name] = true
				if best.Type != "security" || sevRank(a.Severity) > sevRank(best.Severity) {
					best = a
				}
			} else if best.Type == "" {
				best = a
			}
		}
		if best.Type == "" {
			continue
		}
		items[i].Type = best.Type
		if best.Type == "security" {
			items[i].Security = true
			if s := best.Severity; s != "" && !strings.EqualFold(s, "none") {
				items[i].Type += " (" + s + ")"
			}
		}
	}
	return len(security)
}

func sevRank(s string) int {
	switch strings.ToLower(s) {
	case "critical":
		return 4
	case "important":
		return 3
	case "moderate":
		return 2
	case "low":
		return 1
	}
	return 0
}
