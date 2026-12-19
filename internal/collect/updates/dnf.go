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
//
// dnf4 (EL9/EL10) has no --json and rejects it with exit 2 and "unrecognized
// arguments"; the dnf4 lines are its text equivalents.
var (
	dnfCheckArgs     = []string{"check-upgrade", "--json"}
	dnfAdvisoryArgs  = []string{"advisory", "list", "--updates", "--json"}
	dnf4CheckArgs    = []string{"-q", "check-update"}
	dnf4AdvisoryArgs = []string{"-q", "updateinfo", "list", "--updates"}
	rpmQueryArgs     = []string{"-qa", "--queryformat", `%{NAME}.%{ARCH} %{EVR}\n`}
)

// DNF checks pending RPM upgrades with dnf5, or dnf4 when dnf5's JSON output
// is not available, as the current user (using the user's own metadata
// cache, no root needed).
type DNF struct{}

// unknownArgs reports whether dnf4 rejected its command line: its argparse
// wording ("unrecognized arguments") differs from dnf5's ("Unknown
// argument"), so a dnf5 without --json is not mistaken for dnf4.
func unknownArgs(res execx.Result) bool {
	return strings.Contains(string(res.Stderr)+string(res.Stdout), "unrecognized arguments")
}

// Name implements Source.
func (DNF) Name() string { return SrcDNF }

// Check implements Source.
func (DNF) Check(ctx context.Context, r execx.Runner) (SourceResult, error) {
	res, err := r.Run(ctx, "dnf", dnfCheckArgs...)
	if err != nil {
		return SourceResult{}, err
	}
	dnf4 := res.ExitCode != 0 && res.ExitCode != 100 && unknownArgs(res)
	cmdName := "dnf check-upgrade"
	if dnf4 {
		cmdName = "dnf check-update"
		if res, err = r.Run(ctx, "dnf", dnf4CheckArgs...); err != nil {
			return SourceResult{}, err
		}
	}
	if res.ExitCode != 0 && res.ExitCode != 100 {
		if needsPrivilege(res.Stderr) {
			return SourceResult{Skipped: SkipPrivilege}, nil
		}
		return SourceResult{}, cmdErr(cmdName, res)
	}
	var items []Item
	if dnf4 {
		items = ParseDNFCheckUpdate(res.Stdout)
		if res.ExitCode == 100 && len(items) == 0 {
			return SourceResult{}, fmt.Errorf("%s: unexpected output", cmdName)
		}
	} else {
		var perr error
		if items, perr = ParseDNFCheckUpgrade(res.Stdout); perr != nil {
			return SourceResult{}, fmt.Errorf("%s: %w", cmdName, perr)
		}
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
	advArgs := dnfAdvisoryArgs
	if dnf4 {
		advArgs = dnf4AdvisoryArgs
	}
	ar, err := r.Run(ctx, "dnf", advArgs...)
	if err != nil || (ar.ExitCode != 0 && len(bytes.TrimSpace(ar.Stdout)) == 0) {
		out.Note = "advisories unavailable"
		return out, nil
	}
	var advs []Advisory
	if dnf4 {
		advs = ParseDNFUpdateinfo(ar.Stdout)
		if len(advs) == 0 && len(bytes.TrimSpace(ar.Stdout)) > 0 {
			err = fmt.Errorf("unexpected updateinfo output")
		}
	} else {
		advs, err = ParseDNFAdvisories(ar.Stdout)
	}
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

// ParseDNFCheckUpdate parses dnf4 `dnf -q check-update` text:
//
//	name.arch    [epoch:]version-release    repo
//
// dnf4 wraps a long name onto its own line and indents the rest on the next,
// so indented lines continue the current record. Under "Obsoleting
// Packages" the unindented rows are the new packages (dnf upgrade installs
// them, and they alone make dnf exit 100); the indented rows under each are
// the installed packages they replace and are skipped. A package listed
// twice (the same version in two repos) is kept once. Any line that is not a
// package is ignored.
func ParseDNFCheckUpdate(b []byte) []Item {
	var items []Item
	var fields []string
	seen := map[string]bool{}
	obsoleting := false
	flush := func() {
		if len(fields) == 3 && strings.Contains(fields[0], ".") && strings.Contains(fields[1], "-") {
			if k := fields[0] + " " + fields[1]; !seen[k] {
				seen[k] = true
				items = append(items, Item{Source: SrcDNF, Name: fields[0], To: fields[1], Repo: fields[2]})
			}
		}
		fields = nil
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Obsoleting Packages") {
			flush()
			obsoleting = true
			continue
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			flush()
			continue
		}
		indented := line[0] == ' ' || line[0] == '\t'
		if obsoleting && indented && len(fields) == 0 {
			continue // an installed package being obsoleted
		}
		if !indented || len(fields) == 0 || len(fields)+len(f) > 3 {
			flush()
		}
		fields = append(fields, f...)
		if len(fields) >= 3 {
			flush()
		}
	}
	flush()
	sortItems(items)
	return items
}

// ParseDNFUpdateinfo parses dnf4 `dnf -q updateinfo list --updates` text:
//
//	ADVISORY-ID  Important/Sec.  name-[epoch:]version-release.arch
//	ADVISORY-ID  bugfix          name-version-release.arch
//
// "<severity>/Sec." becomes type "security" with that severity.
func ParseDNFUpdateinfo(b []byte) []Advisory {
	var advs []Advisory
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		a := Advisory{Name: f[0], Type: strings.ToLower(f[1]), NEVRA: f[2]}
		if sev, ok := strings.CutSuffix(f[1], "/Sec."); ok {
			a.Type, a.Severity = "security", sev
		}
		advs = append(advs, a)
	}
	return advs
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
			if s := best.Severity; s != "" && !strings.EqualFold(s, "none") && !strings.EqualFold(s, "unknown") {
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
