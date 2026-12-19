// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package updates

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const (
	cmdDNFCheck    = "dnf check-upgrade --json"
	cmdDNFAdvisory = "dnf advisory list --updates --json"
	cmdRPM         = `rpm -qa --queryformat %{NAME}.%{ARCH} %{EVR}\n`
	cmdFlatUser    = "flatpak remote-ls --user --updates --json --columns=application,name,version,branch,origin,arch"
	cmdFlatSystem  = "flatpak remote-ls --system --updates --json --columns=application,name,version,branch,origin,arch"
	cmdFlatListSys = "flatpak list --system --columns=application,version,branch,arch"
	cmdFwupd       = "fwupdmgr get-updates --json --no-unreported-check --no-metadata-check"
	cmdPodman      = "podman auto-update --dry-run --format json"
)

func fullFake(t *testing.T) *execx.Fake {
	f := execx.NewFake()
	f.Set(cmdDNFCheck, fixture(t, "dnf_check_upgrade.json"), 0)
	f.Set(cmdDNFAdvisory, fixture(t, "dnf_advisory_updates.json"), 0)
	f.Set(cmdRPM, fixture(t, "rpm_qa.txt"), 0)
	f.Set(cmdFlatUser, "", 0)
	f.Set(cmdFlatSystem, fixture(t, "flatpak_updates_system.json"), 0)
	f.Set(cmdFlatListSys, fixture(t, "flatpak_list_system.tsv"), 0)
	f.Set(cmdFwupd, fixture(t, "fwupd_get_updates.json"), 0)
	f.Set(cmdPodman, fixture(t, "podman_auto_update.json"), 0)
	return f
}

func find(items []Item, name string) (Item, bool) {
	for _, it := range items {
		if it.Name == name {
			return it, true
		}
	}
	return Item{}, false
}

func TestParseDNFCheckUpgrade(t *testing.T) {
	items, err := ParseDNFCheckUpgrade([]byte(fixture(t, "dnf_check_upgrade.json")))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 12 {
		t.Fatalf("got %d items", len(items))
	}
	c, ok := find(items, "curl.x86_64")
	if !ok || c.To != "8.18.0-14.fc44" || c.Repo != "updates" || c.Source != SrcDNF {
		t.Fatalf("curl: %+v", c)
	}
	none, err := ParseDNFCheckUpgrade([]byte(fixture(t, "dnf_check_upgrade_none.json")))
	if err != nil || len(none) != 0 {
		t.Fatalf("none: %v %v", none, err)
	}
	if _, err := ParseDNFCheckUpgrade([]byte("Error: Failed to download metadata")); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestParseDNFCheckUpdate(t *testing.T) {
	items := ParseDNFCheckUpdate([]byte(fixture(t, "dnf4_check_update.txt")))
	if len(items) != 6 {
		t.Fatalf("got %d items: %+v", len(items), items)
	}
	nm, ok := find(items, "NetworkManager.x86_64")
	if !ok || nm.To != "1:1.52.0-3.el10_1" || nm.Repo != "baseos" || nm.Source != SrcDNF {
		t.Fatalf("NetworkManager: %+v", nm)
	}
	long, ok := find(items, "python3-perf-debuginfo-common-extra-long.x86_64")
	if !ok || long.To != "6.12.0-264.30.1.el10_3" || long.Repo != "appstream" {
		t.Fatalf("wrapped name: %+v", long)
	}
	if g, ok := find(items, "grub2-tools.x86_64"); !ok || g.To != "1:2.12-20.el10" || g.Repo != "baseos" {
		t.Fatalf("obsoleting package: %+v", g)
	}
	// Obsoletes only (dnf exits 100), and a duplicate row from a second repo.
	obs := "\nObsoleting Packages\nnew-tool.noarch  2.0-1.el10  appstream\n    old-tool.noarch  1.0-1.el10  @appstream\n"
	if got := ParseDNFCheckUpdate([]byte(obs)); len(got) != 1 || got[0].Name != "new-tool.noarch" {
		t.Fatalf("obsoletes only: %+v", got)
	}
	dup := "kernel.x86_64  6.12.0-1.el10  baseos\nkernel.x86_64  6.12.0-1.el10  mirror\n"
	if got := ParseDNFCheckUpdate([]byte(dup)); len(got) != 1 {
		t.Fatalf("duplicate: %+v", got)
	}
	// The dnf5 text form has an "Upgrades" header but the same rows.
	if got := ParseDNFCheckUpdate([]byte(fixture(t, "dnf_check_upgrade.txt"))); len(got) != 12 {
		t.Fatalf("dnf5 text: %d items", len(got))
	}
	if got := ParseDNFCheckUpdate(nil); len(got) != 0 {
		t.Fatalf("empty: %+v", got)
	}
}

func TestParseDNFUpdateinfo(t *testing.T) {
	advs := ParseDNFUpdateinfo([]byte(fixture(t, "dnf4_updateinfo.txt")))
	if len(advs) != 5 {
		t.Fatalf("got %d", len(advs))
	}
	if a := advs[2]; a.Name != "RHSA-2026:10990" || a.Type != "security" || a.Severity != "Moderate" || a.NEVRA != "NetworkManager-1:1.52.0-3.el10_1.x86_64" {
		t.Fatalf("%+v", a)
	}
	if a := advs[3]; a.Type != "bugfix" || a.Severity != "" {
		t.Fatalf("%+v", a)
	}
}

func TestDNF4Fallback(t *testing.T) {
	f := execx.NewFake()
	f.Results[cmdDNFCheck] = execx.Result{ExitCode: 2, Stderr: []byte("dnf check-update: error: unrecognized arguments: --json\n")}
	f.Set("dnf -q check-update", fixture(t, "dnf4_check_update.txt"), 100)
	f.Set("dnf -q updateinfo list --updates", fixture(t, "dnf4_updateinfo.txt"), 0)
	f.Set(cmdRPM, "kernel.x86_64 6.12.0-264.28.1.el10_3\nNetworkManager.x86_64 1:1.50.0-1.el10\n", 0)
	r, err := DNF{}.Check(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Items) != 6 || r.Security != 2 || r.Note != "" {
		t.Fatalf("items %d security %d note %q", len(r.Items), r.Security, r.Note)
	}
	want := map[string][3]string{
		"kernel.x86_64":         {"6.12.0-264.28.1.el10_3", "security (Important)", "true"},
		"NetworkManager.x86_64": {"1:1.50.0-1.el10", "security (Moderate)", "true"},
		"tzdata.noarch":         {"", "enhancement", "false"},
	}
	for name, w := range want {
		it, ok := find(r.Items, name)
		if !ok || it.From != w[0] || it.Type != w[1] || (w[2] == "true") != it.Security {
			t.Errorf("%s: %+v", name, it)
		}
	}

	// updateinfo output that does not parse is flagged, not read as "no advisories".
	f.Set("dnf -q updateinfo list --updates", "Some unexpected header line here\n", 0)
	if r, err := (DNF{}).Check(context.Background(), f); err != nil || r.Note != "advisories unavailable" {
		t.Fatalf("bad advisories: %+v %v", r, err)
	}

	// dnf5 without check-upgrade --json is not treated as dnf4.
	g := execx.NewFake()
	g.Results[cmdDNFCheck] = execx.Result{ExitCode: 2, Stderr: []byte(`Unknown argument "--json" for command "check-upgrade"`)}
	if _, err := (DNF{}).Check(context.Background(), g); err == nil || !strings.Contains(err.Error(), "dnf check-upgrade exited 2") {
		t.Fatalf("dnf5 error: %v", err)
	}
	for _, c := range g.Calls {
		if c == "dnf -q check-update" {
			t.Fatal("dnf5 took the dnf4 path")
		}
	}

	// dnf4 with nothing to do: exit 0, no output.
	f.Set("dnf -q check-update", "", 0)
	if r, err := (DNF{}).Check(context.Background(), f); err != nil || len(r.Items) != 0 {
		t.Fatalf("none: %+v %v", r, err)
	}
	// dnf4 failing for another reason is reported under its own name.
	f.Results["dnf -q check-update"] = execx.Result{ExitCode: 1, Stderr: []byte("Error: Failed to download metadata for repo 'baseos'\n")}
	if _, err := (DNF{}).Check(context.Background(), f); err == nil || !strings.Contains(err.Error(), "dnf check-update exited 1: Error: Failed to download metadata") {
		t.Fatalf("error: %v", err)
	}
}

func TestParseDNFAdvisories(t *testing.T) {
	advs, err := ParseDNFAdvisories([]byte(fixture(t, "dnf_advisory_updates.json")))
	if err != nil || len(advs) != 12 {
		t.Fatalf("%d %v", len(advs), err)
	}
	if advs[0].Type != "security" || advs[0].Severity != "Moderate" || advs[0].NEVRA != "curl-8.18.0-14.fc44.x86_64" {
		t.Fatalf("%+v", advs[0])
	}
	none, err := ParseDNFAdvisories([]byte(fixture(t, "dnf_advisory_none.json")))
	if err != nil || len(none) != 0 {
		t.Fatal(none, err)
	}
}

func TestDNFSource(t *testing.T) {
	r, err := DNF{}.Check(context.Background(), fullFake(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Items) != 12 || r.Security != 2 || r.Note != "" {
		t.Fatalf("items %d security %d note %q", len(r.Items), r.Security, r.Note)
	}
	want := map[string][3]string{
		"curl.x86_64":        {"8.18.0-4.fc44", "security (Moderate)", "true"},
		"sqlite-libs.x86_64": {"3.51.2-1.fc44", "security (Important)", "true"},
		"glib2.x86_64":       {"2.88.0-1.fc44", "enhancement", "false"},
		"tzdata.noarch":      {"2026a-1.fc44", "unspecified", "false"},
	}
	for name, w := range want {
		it, ok := find(r.Items, name)
		if !ok || it.From != w[0] || it.Type != w[1] || (w[2] == "true") != it.Security {
			t.Errorf("%s: %+v", name, it)
		}
	}
}

func TestDNFFailureAndNoAdvisories(t *testing.T) {
	f := execx.NewFake()
	f.Results[cmdDNFCheck] = execx.Result{Stderr: []byte("Updating and loading repositories:\nCurl error (6): Couldn't resolve host name\n"), ExitCode: 1}
	if _, err := (DNF{}).Check(context.Background(), f); err == nil || !strings.Contains(err.Error(), "resolve host") {
		t.Fatalf("want error, got %v", err)
	}

	f = execx.NewFake()
	f.Set(cmdDNFCheck, fixture(t, "dnf_check_upgrade.json"), 0)
	f.Results[cmdDNFAdvisory] = execx.Result{Stderr: []byte("boom"), ExitCode: 1}
	r, err := DNF{}.Check(context.Background(), f)
	if err != nil || len(r.Items) != 12 || r.Note != "advisories unavailable" {
		t.Fatalf("%+v %v", r, err)
	}
	if it, _ := find(r.Items, "curl.x86_64"); it.From != "" {
		t.Fatalf("rpm missing: from should be empty, got %q", it.From)
	}
}

func TestFlatpak(t *testing.T) {
	refs, err := ParseFlatpakUpdates([]byte(fixture(t, "flatpak_updates_system.json")))
	if err != nil || len(refs) != 5 {
		t.Fatal(len(refs), err)
	}
	tsv, err := ParseFlatpakUpdates([]byte(fixture(t, "flatpak_updates_system.tsv")))
	if err != nil || len(tsv) != 5 || tsv[0] != refs[0] {
		t.Fatalf("tsv %v %v", tsv, err)
	}
	r, err := Flatpak{}.Check(context.Background(), fullFake(t))
	if err != nil || len(r.Items) != 5 {
		t.Fatalf("%+v %v", r, err)
	}
	d, _ := find(r.Items, "org.darktable.Darktable")
	if d.From != "5.6.1" || d.To != "5.6.1" || d.Repo != "fedora" || d.Type != "system" {
		t.Fatalf("darktable %+v", d)
	}
	m, _ := find(r.Items, "org.fedoraproject.Platform.GL.default")
	if m.From != "f45" || m.To != "f45" {
		t.Fatalf("mesa %+v", m)
	}
	// One installation failing is a note, both failing is an error.
	f := fullFake(t)
	f.Results[cmdFlatUser] = execx.Result{Stderr: []byte("error: oops"), ExitCode: 1}
	r, err = Flatpak{}.Check(context.Background(), f)
	if err != nil || len(r.Items) != 5 || !strings.Contains(r.Note, "user") {
		t.Fatalf("%+v %v", r, err)
	}
	f.Results[cmdFlatSystem] = execx.Result{Stderr: []byte("error: oops"), ExitCode: 1}
	if _, err = (Flatpak{}).Check(context.Background(), f); err == nil {
		t.Fatal("want error")
	}
}

func TestFirmware(t *testing.T) {
	items, err := ParseFwupdUpdates([]byte(fixture(t, "fwupd_get_updates.json")))
	if err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	sf, _ := find(items, "System Firmware")
	if sf.From != "0.1.42" || sf.To != "0.1.48" || !sf.Security || sf.Repo != "lvfs" {
		t.Fatalf("%+v", sf)
	}
	r, err := Firmware{}.Check(context.Background(), fullFake(t))
	if err != nil || len(r.Items) != 2 || r.Security != 1 {
		t.Fatalf("%+v %v", r, err)
	}

	f := execx.NewFake().Set(cmdFwupd, fixture(t, "fwupd_get_updates_none.json"), 0)
	if r, err := (Firmware{}).Check(context.Background(), f); err != nil || len(r.Items) != 0 {
		t.Fatalf("none: %+v %v", r, err)
	}
	for _, msg := range []string{"No updatable devices", "No updates available"} {
		f = execx.NewFake()
		f.Results[cmdFwupd] = execx.Result{Stdout: []byte("Idle…\n" + msg + "\n"), ExitCode: 2}
		if r, err := (Firmware{}).Check(context.Background(), f); err != nil || len(r.Items) != 0 || r.Skipped != "" {
			t.Fatalf("%s: %+v %v", msg, r, err)
		}
	}
	f = execx.NewFake()
	f.Results[cmdFwupd] = execx.Result{Stderr: []byte("Failed to connect to daemon: not authorized"), ExitCode: 1}
	if r, err := (Firmware{}).Check(context.Background(), f); err != nil || r.Skipped != SkipPrivilege {
		t.Fatalf("privilege: %+v %v", r, err)
	}
}

func TestContainers(t *testing.T) {
	items, total, err := ParsePodmanAutoUpdate([]byte(fixture(t, "podman_auto_update.json")))
	if err != nil || total != 2 || len(items) != 1 {
		t.Fatal(items, total, err)
	}
	if items[0].Name != "ostui-fixture-au2" || items[0].Repo != "registry.fedoraproject.org/fedora:43" || items[0].Type != "registry" {
		t.Fatalf("%+v", items[0])
	}
	f := execx.NewFake().Set(cmdPodman, "", 0)
	r, err := Containers{}.Check(context.Background(), f)
	if err != nil || len(r.Items) != 0 || !strings.Contains(r.Note, "no containers labelled") {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestContainersPartialFailure(t *testing.T) {
	// One container's registry failed: podman exits 125 but still prints JSON.
	f := execx.NewFake()
	f.Results[cmdPodman] = execx.Result{
		Stdout:   []byte(fixture(t, "podman_auto_update.json")),
		Stderr:   []byte("Error: checking image updates for container x: registry unreachable\n"),
		ExitCode: 125,
	}
	r, err := Containers{}.Check(context.Background(), f)
	if err != nil || len(r.Items) != 1 || !strings.Contains(r.Note, "2 labelled") || !strings.Contains(r.Note, "registry unreachable") {
		t.Fatalf("%+v %v", r, err)
	}
	// Non-zero exit without JSON is still an error (or a privilege skip).
	f.Results[cmdPodman] = execx.Result{Stderr: []byte("Error: boom"), ExitCode: 125}
	if _, err := (Containers{}).Check(context.Background(), f); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err %v", err)
	}
	f.Results[cmdPodman] = execx.Result{Stdout: []byte("garbage"), Stderr: []byte("Error: bad"), ExitCode: 125}
	if _, err := (Containers{}).Check(context.Background(), f); err == nil || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("garbage err %v", err)
	}
	f.Results[cmdPodman] = execx.Result{Stderr: []byte("permission denied"), ExitCode: 125}
	if r, err := (Containers{}).Check(context.Background(), f); err != nil || r.Skipped != SkipPrivilege {
		t.Fatalf("privilege %+v %v", r, err)
	}
}

func TestCheckSkipsMissingToolsAndKeepsStaleOnError(t *testing.T) {
	f := execx.NewFake()
	f.Set(cmdDNFCheck, fixture(t, "dnf_check_upgrade_none.json"), 0)
	f.Errors[cmdPodman] = errors.New("podman exited: boom")
	prevChecked := time.Date(2026, 11, 10, 8, 0, 0, 0, time.UTC)
	prev := Snapshot{Sources: []SourceResult{{Name: SrcContainers, Count: 3, Items: make([]Item, 3), Checked: prevChecked}}}
	s := Check(context.Background(), f, DefaultSources(), prev)
	if len(s.Sources) != 4 || s.LastChecked.IsZero() {
		t.Fatalf("%+v", s)
	}
	if d, _ := s.Source(SrcDNF); d.Count != 0 || d.Err != "" || d.Skipped != "" || d.Checked.IsZero() {
		t.Errorf("dnf %+v", d)
	}
	for _, n := range []string{SrcFlatpak, SrcFirmware} {
		if r, _ := s.Source(n); r.Skipped != SkipNotInstalled {
			t.Errorf("%s %+v", n, r)
		}
	}
	c, _ := s.Source(SrcContainers)
	if c.Err == "" || c.Count != 3 || !c.Checked.Equal(prevChecked) {
		t.Errorf("containers should keep stale values: %+v", c)
	}
}

func TestCheckAndSaveRoundTrip(t *testing.T) {
	p := state.Paths{StateDir: t.TempDir()}
	snap, err := CheckAndSave(context.Background(), fullFake(t), p)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Total() != 12+5+2+1 || snap.SecurityTotal() != 3 {
		t.Fatalf("total %d security %d", snap.Total(), snap.SecurityTotal())
	}
	raw, err := os.ReadFile(p.StateFile(StateFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"last_checked_UTC": "2`, `"checked_UTC": "2`, `"packages"`, `"skipped"`, `"error"`, `Z"`} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Errorf("state file missing %s", want)
		}
	}
	back, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if back.Total() != snap.Total() || !back.LastChecked.Equal(snap.LastChecked.Truncate(time.Second)) {
		t.Fatalf("round trip: %v vs %v", back.LastChecked, snap.LastChecked)
	}
	if d, _ := back.Source(SrcDNF); len(d.Items) != 12 || d.Items[0].From == "" {
		t.Fatalf("dnf items lost: %+v", d)
	}
	empty, err := Load(state.Paths{StateDir: t.TempDir()})
	if err != nil || !empty.LastChecked.IsZero() || len(empty.Sources) != 0 {
		t.Fatal("missing file should give empty snapshot")
	}
}

func TestReport(t *testing.T) {
	now := time.Date(2026, 11, 11, 20, 10, 0, 0, time.Local)
	snap := Snapshot{Sources: []SourceResult{
		{Name: SrcDNF, Count: 12, Security: 3},
		{Name: SrcFlatpak, Count: 0},
		{Name: SrcFirmware, Skipped: SkipNotInstalled},
		{Name: SrcContainers, Err: "podman exited 125: boom"},
	}}
	var out, errb bytes.Buffer
	if code := report(&out, &errb, snap, nil, now); code != 0 {
		t.Fatalf("code %d", code)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{
		"2026-11-11 20:10:00 dnf: 12 pending (3 security)",
		"2026-11-11 20:10:00 flatpak: 0 pending",
		"2026-11-11 20:10:00 firmware: skipped (not installed)",
		"2026-11-11 20:10:00 containers: error: podman exited 125: boom",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s", out.String())
	}
	allFail := Snapshot{Sources: []SourceResult{{Name: SrcDNF, Err: "x"}, {Name: SrcFirmware, Skipped: SkipNotInstalled}}}
	if code := report(&out, &errb, allFail, nil, now); code != 1 {
		t.Fatalf("all failed: code %d", code)
	}
	if code := report(&out, &errb, snap, errors.New("disk full"), now); code != 1 || !strings.Contains(errb.String(), "disk full") {
		t.Fatalf("save error: code %d %q", code, errb.String())
	}
}

func testCtx(t *testing.T) *core.Ctx {
	th := ui.Dark()
	cfg := state.Defaults()
	return &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg, Paths: state.Paths{StateDir: t.TempDir()}, Run: execx.NewFake()}
}

func storeSnap(t *testing.T, c *core.Ctx) Snapshot {
	t.Helper()
	it, ok := core.Get[Snapshot](c.Store, Key)
	if !ok {
		t.Fatal("no snapshot in store")
	}
	return it.Value
}

func TestModuleLifecycle(t *testing.T) {
	c := testCtx(t)
	calls := 0
	done := Snapshot{LastChecked: time.Now().UTC(), Sources: []SourceResult{{Name: SrcDNF, Count: 4, Security: 1}}}
	m := NewModule(c).(*module)
	m.check = func(ctx context.Context, r execx.Runner, p state.Paths) (Snapshot, error) {
		calls++
		return done, Save(p, done)
	}
	// Never checked: Init starts a check and marks it running.
	if cmd := m.Init(); cmd == nil {
		t.Fatal("Init should return commands")
	}
	if !m.running || !storeSnap(t, c).Running {
		t.Fatal("check should be running after Init with no state")
	}
	if m.Update(core.CheckUpdatesMsg{}) != nil {
		t.Fatal("no second check while running")
	}
	if m.Update(core.RefreshMsg{}) != nil {
		t.Fatal("RefreshMsg must be ignored")
	}
	// Simulate the check finishing: run the check command synchronously.
	m.running = false
	m.Update(m.start()())
	s := storeSnap(t, c)
	if s.Running || s.Total() != 4 || calls != 1 {
		t.Fatalf("after done: %+v calls %d", s, calls)
	}
	if m.Update(core.CheckUpdatesMsg{}) == nil || !storeSnap(t, c).Running {
		t.Fatal("u should start a check")
	}

	// A fresh state file: Init must not auto-check.
	c2 := testCtx(t)
	if err := Save(c2.Paths, done); err != nil {
		t.Fatal(err)
	}
	m2 := NewModule(c2).(*module)
	m2.Init()
	if m2.running || storeSnap(t, c2).Total() != 4 {
		t.Fatal("fresh state should load without checking")
	}
	// The timer rewrites the file: the reload picks it up.
	if m2.reload()() != nil {
		t.Fatal("unchanged mtime should not reload")
	}
	newer := Snapshot{LastChecked: time.Now().UTC(), Sources: []SourceResult{{Name: SrcDNF, Count: 9}}}
	if err := Save(c2.Paths, newer); err != nil {
		t.Fatal(err)
	}
	m2.mtime = time.Time{}.Add(1)
	rm := m2.reload()()
	if rm == nil {
		t.Fatal("changed mtime should reload")
	}
	m2.Update(rm)
	if storeSnap(t, c2).Total() != 9 {
		t.Fatal("reload not applied")
	}

	// A stale state file: Init auto-checks.
	c3 := testCtx(t)
	old := done
	old.LastChecked = time.Now().Add(-7 * time.Hour)
	if err := Save(c3.Paths, old); err != nil {
		t.Fatal(err)
	}
	m3 := NewModule(c3).(*module)
	m3.check = m.check
	m3.Init()
	if !m3.running {
		t.Fatal("stale state should auto-check")
	}
}

func TestTileBody(t *testing.T) {
	c := testCtx(t)
	now := time.Date(2026, 11, 11, 20, 0, 0, 0, time.UTC)
	if out := ansi.Strip(tileBody(c, 26, 4, now)); !strings.Contains(out, "loading") {
		t.Fatalf("empty store: %q", out)
	}
	snap := Snapshot{LastChecked: now.Add(-3 * time.Hour), Sources: []SourceResult{
		{Name: SrcDNF, Count: 12, Security: 3, Checked: now},
		{Name: SrcFlatpak, Count: 5, Checked: now},
		{Name: SrcFirmware, Skipped: SkipNotInstalled},
		{Name: SrcContainers, Err: "boom"},
	}}
	core.Put(c.Store, Key, snap, nil)
	for _, sz := range [][2]int{{26, 4}, {40, 4}, {60, 4}, {10, 2}} {
		out := tileBody(c, sz[0], sz[1], now)
		lines := strings.Split(out, "\n")
		if len(lines) > sz[1] {
			t.Fatalf("%v: %d lines", sz, len(lines))
		}
		for i, l := range lines {
			if w := ansi.StringWidth(l); w > sz[0] {
				t.Fatalf("%v: line %d width %d: %q", sz, i, w, ansi.Strip(l))
			}
		}
	}
	out := ansi.Strip(tileBody(c, 60, 4, now))
	for _, want := range []string{"dnf 12 (3 sec)", "flatpak 5", "firmware –", "containers ✗", "last checked: ", "(3h 0m ago)"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	snap.Running = true
	core.Put(c.Store, Key, snap, nil)
	if out := ansi.Strip(tileBody(c, 26, 4, now)); !strings.Contains(out, "checking…") {
		t.Errorf("running: %q", out)
	}
	if DashTile(c).Title != "Updates" {
		t.Fatal("title")
	}
}
