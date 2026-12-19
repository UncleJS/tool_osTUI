// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package systemd

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// ParseDuration parses systemd's human durations such as "41.281s",
// "1min 2.345s", "345ms", "1h 2min" or "780us".
func ParseDuration(s string) (time.Duration, error) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return 0, fmt.Errorf("empty duration")
	}
	var total time.Duration
	for _, f := range fields {
		i := 0
		for i < len(f) && (f[i] >= '0' && f[i] <= '9' || f[i] == '.') {
			i++
		}
		if i == 0 {
			return 0, fmt.Errorf("bad duration %q", s)
		}
		n, err := strconv.ParseFloat(f[:i], 64)
		if err != nil {
			return 0, fmt.Errorf("bad duration %q", s)
		}
		var unit time.Duration
		switch f[i:] {
		case "us", "µs", "usec":
			unit = time.Microsecond
		case "ms", "msec":
			unit = time.Millisecond
		case "s", "sec", "":
			unit = time.Second
		case "min", "m":
			unit = time.Minute
		case "h", "hr":
			unit = time.Hour
		case "d", "day", "days":
			unit = 24 * time.Hour
		case "w", "week", "weeks":
			unit = 7 * 24 * time.Hour
		case "month", "months", "M":
			unit = time.Duration(30.44 * 24 * float64(time.Hour))
		case "y", "year", "years":
			unit = time.Duration(365.25 * 24 * float64(time.Hour))
		default:
			return 0, fmt.Errorf("bad duration unit %q in %q", f[i:], s)
		}
		total += time.Duration(math.Round(n * float64(unit)))
	}
	return total, nil
}

// BootPart is one stage of the boot ("firmware", "kernel", …).
type BootPart struct {
	Name string
	Dur  time.Duration
}

// Boot is the systemd-analyze result.
type Boot struct {
	Finished bool
	Total    time.Duration
	Parts    []BootPart
	Target   string // e.g. "graphical.target reached after 10.785s in userspace."
	Err      string // "boot in progress", tool errors, …
}

// ParseAnalyze parses `systemd-analyze` output:
//
//	Startup finished in 9.620s (firmware) + … + 10.796s (userspace) = 41.281s
func ParseAnalyze(out string, exit int) Boot {
	var b Boot
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Startup finished in "):
			body := strings.TrimPrefix(line, "Startup finished in ")
			eq := strings.LastIndex(body, "=")
			if eq < 0 {
				continue
			}
			tot, err := ParseDuration(strings.TrimSpace(body[eq+1:]))
			if err != nil {
				b.Err = err.Error()
				continue
			}
			b.Finished, b.Total = true, tot
			for _, p := range strings.Split(body[:eq], "+") {
				p = strings.TrimSpace(p)
				o := strings.LastIndex(p, "(")
				if o < 0 || !strings.HasSuffix(p, ")") {
					continue
				}
				d, err := ParseDuration(strings.TrimSpace(p[:o]))
				if err != nil {
					continue
				}
				b.Parts = append(b.Parts, BootPart{Name: p[o+1 : len(p)-1], Dur: d})
			}
		case strings.Contains(line, "reached after"):
			b.Target = line
		case strings.HasPrefix(line, "Bootup is not yet finished"):
			b.Err = "boot in progress"
		}
	}
	if !b.Finished && b.Err == "" {
		if exit != 0 {
			b.Err = firstLine(out)
			if b.Err == "" {
				b.Err = fmt.Sprintf("systemd-analyze: exit status %d", exit)
			}
		} else {
			b.Err = "no startup time reported"
		}
	}
	return b
}

// BlameEntry is one `systemd-analyze blame` line.
type BlameEntry struct {
	Dur  time.Duration
	Unit string
}

// ParseBlame parses `systemd-analyze blame` and keeps the first n entries.
func ParseBlame(out string, n int) []BlameEntry {
	var res []BlameEntry
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() && (n <= 0 || len(res) < n) {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		d, err := ParseDuration(strings.Join(f[:len(f)-1], " "))
		if err != nil {
			continue
		}
		res = append(res, BlameEntry{Dur: d, Unit: f[len(f)-1]})
	}
	return res
}

// Reboot is the reboot-needed verdict.
type Reboot struct {
	Needed bool
	// Reason is short: "kernel 7.3.4-200.fc44.x86_64 installed" or
	// "updated: glibc, systemd".
	Reason string
	// Kernel is true when the running kernel is not the newest installed.
	Kernel   bool
	Running  string // running kernel release
	Newest   string // newest installed kernel-core
	Packages []string
	Source   string // which checks produced the verdict
	Err      string // problems with the checks (verdict may still be valid)
	Checked  time.Time
}

// NeedsRestarting is the `dnf needs-restarting` verdict.
type NeedsRestarting struct {
	Required bool
	Packages []string
}

// ParseNeedsRestarting parses `dnf needs-restarting --json` (dnf5) and
// falls back to the text output (dnf4 `needs-restarting -r`). ok is false when neither form matched, so
// exit codes alone are never trusted (dnf also exits 1 on errors).
func ParseNeedsRestarting(out string) (NeedsRestarting, bool) {
	trim := strings.TrimSpace(out)
	if strings.HasPrefix(trim, "[") {
		var raw []struct {
			Type           string   `json:"type"`
			RebootRequired bool     `json:"reboot_required"`
			Packages       []string `json:"packages"`
		}
		if err := json.Unmarshal([]byte(trim), &raw); err == nil {
			for _, r := range raw {
				if r.Type == "reboot" || r.Type == "" {
					return NeedsRestarting{Required: r.RebootRequired, Packages: r.Packages}, true
				}
			}
		}
	}
	var nr NeedsRestarting
	ok := false
	for _, line := range strings.Split(out, "\n") {
		l := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(l, "Reboot is required"), strings.HasPrefix(l, "Reboot is recommended"):
			nr.Required, ok = true, true
		case strings.HasPrefix(l, "Reboot should not be necessary"):
			ok = true
		case strings.HasPrefix(l, "* "):
			nr.Packages = append(nr.Packages, strings.TrimSpace(l[2:]))
		}
	}
	return nr, ok
}

// InstalledKernel is one kernel-core package.
type InstalledKernel struct {
	Release   string // VERSION-RELEASE.ARCH, same form as uname -r
	Installed time.Time
}

// ParseKernels parses `rpm -q kernel-core --qf '%{VERSION}-%{RELEASE}.%{ARCH} %{INSTALLTIME}\n'`.
func ParseKernels(out string) []InstalledKernel {
	var ks []InstalledKernel
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		ts, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			continue
		}
		ks = append(ks, InstalledKernel{Release: f[0], Installed: time.Unix(ts, 0)})
	}
	return ks
}

// NewestKernel picks the highest kernel version (not the most recently
// installed one: installing an older kernel must not hide a newer one).
func NewestKernel(ks []InstalledKernel) (InstalledKernel, bool) {
	if len(ks) == 0 {
		return InstalledKernel{}, false
	}
	best := ks[0]
	for _, k := range ks[1:] {
		if versionLess(best.Release, k.Release) {
			best = k
		}
	}
	return best, true
}

// KernelOutdated reports whether the running kernel (uname -r) is older than
// the newest installed kernel-core. A "+debug" variant of the newest kernel
// (from kernel-debug-core) counts as current, and so does a running kernel
// newer than every kernel-core (a custom or debug-only build).
func KernelOutdated(running, newest string) bool {
	base := strings.TrimSuffix(running, "+debug")
	if base == newest {
		return false
	}
	return versionLess(base, newest)
}

// versionLess compares release strings segment by segment, numerically
// where both segments are numbers (a simplified rpmvercmp).
func versionLess(a, b string) bool {
	split := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return r == '.' || r == '-' || r == '_' || r == '+' })
	}
	as, bs := split(a), split(b)
	for i := 0; i < len(as) && i < len(bs); i++ {
		if as[i] == bs[i] {
			continue
		}
		ai, aerr := strconv.Atoi(as[i])
		bi, berr := strconv.Atoi(bs[i])
		if aerr == nil && berr == nil {
			return ai < bi
		}
		return as[i] < bs[i]
	}
	return len(as) < len(bs)
}

// PackageName strips version-release.arch from a NEVRA such as
// "kernel-core-7.3.4-200.fc44.x86_64" (names without a version pass through).
func PackageName(nevra string) string {
	parts := strings.Split(nevra, "-")
	if len(parts) < 3 {
		return nevra
	}
	v := parts[len(parts)-2]
	if v == "" || v[0] < '0' || v[0] > '9' {
		// Also strip an epoch ("1:2.3").
		if i := strings.IndexByte(v, ':'); i < 0 || i == len(v)-1 || v[i+1] < '0' || v[i+1] > '9' {
			return nevra
		}
	}
	return strings.Join(parts[:len(parts)-2], "-")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}
