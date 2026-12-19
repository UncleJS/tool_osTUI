// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package security

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func cmdline(name string, args []string) string { return name + " " + strings.Join(args, " ") }

func TestParseAVC(t *testing.T) {
	n, avcs := ParseAVC([]byte(read(t, "testdata/avc.json")), Keep)
	if n != 3 || len(avcs) != 3 {
		t.Fatalf("count %d len %d, want 3 (granted and junk skipped)", n, len(avcs))
	}
	a := avcs[0] // newest: httpd
	if a.Comm != "httpd" || a.Perm != "read write" || a.TClass != "file" || a.Target != "index.html" || !a.Permissive ||
		a.SContext != "system_u:system_r:httpd_t:s0" || a.TContext != "unconfined_u:object_r:user_home_t:s0" {
		t.Fatalf("httpd avc = %+v", a)
	}
	b := avcs[1]
	if b.Comm != "chcon" || b.Perm != "mac_admin" || b.TClass != "capability2" || b.Permissive {
		t.Fatalf("chcon avc = %+v", b)
	}
	c := avcs[2] // byte-array MESSAGE
	if c.Comm != "rsync" || c.Perm != "getattr" || c.TClass != "dir" || c.Target != "/srv/data" {
		t.Fatalf("rsync avc = %+v", c)
	}
	if n, l := ParseAVC([]byte(read(t, "testdata/avc.json")), 1); n != 3 || len(l) != 1 {
		t.Fatalf("keep 1: %d %d", n, len(l))
	}
}

func TestParseFailed(t *testing.T) {
	n, f := ParseFailed([]byte(read(t, "testdata/failed.json")), Keep)
	if n != 6 {
		t.Fatalf("count %d, want 6 (pam sshd, sshd \"Invalid user\" and unrelated skipped): %+v", n, f)
	}
	want := []FailedLogin{
		{Service: "sshd", User: "admin", Source: "198.51.100.9"},
		{Service: "sshd", User: "oracle", Source: "198.51.100.10"},
		{Service: "sshd", User: "root", Source: "203.0.113.7"},
		{Service: "gdm-password", User: "alice", Source: "/dev/tty1"},
		{Service: "su", User: "root", Source: "pts/3"},
		{Service: "sudo", User: "alice", Source: "/dev/pts/2"},
	}
	for i, w := range want {
		g := f[i]
		if g.Service != w.Service || g.User != w.User || g.Source != w.Source {
			t.Errorf("[%d] = %+v, want %+v", i, g, w)
		}
	}
	if !f[0].Time.After(f[1].Time) {
		t.Error("not newest first")
	}
}

// sshd logs "Invalid user X from H" and "Failed password for invalid user X
// from H" for one attempt; it must be counted once.
func TestParseFailedInvalidUserCountedOnce(t *testing.T) {
	in := `{"__REALTIME_TIMESTAMP":"1","MESSAGE":"Invalid user bob from 192.0.2.1 port 1"}
{"__REALTIME_TIMESTAMP":"2","MESSAGE":"Failed password for invalid user bob from 192.0.2.1 port 1 ssh2"}`
	n, f := ParseFailed([]byte(in), Keep)
	if n != 1 || f[0].User != "bob" || f[0].Source != "192.0.2.1" {
		t.Fatalf("%d %+v", n, f)
	}
	if strings.Contains(FailedPattern, "Invalid user") {
		t.Error("journal filter still matches the Invalid user line")
	}
}

// Journal fields (string or byte-array form) must come out without
// terminal control characters.
func TestJournalFieldsSanitized(t *testing.T) {
	msg := "Failed password for \x1b]0;x\x07evil\x1b[1z from 203.0.113.9\x1b]52;c;cm0K\a port 1 ssh2"
	nums := make([]string, 0, len(msg))
	for _, c := range []byte(msg) {
		nums = append(nums, strconv.Itoa(int(c)))
	}
	in := `{"__REALTIME_TIMESTAMP":"1","MESSAGE":[` + strings.Join(nums, ",") + `]}`
	n, f := ParseFailed([]byte(in), Keep)
	if n != 1 {
		t.Fatalf("count %d", n)
	}
	for _, s := range []string{f[0].User, f[0].Source, f[0].Message} {
		if strings.ContainsAny(s, "\x1b\x07") {
			t.Errorf("control character in %q", s)
		}
	}
}

func TestParseLast(t *testing.T) {
	l := ParseLast([]byte(read(t, "testdata/last.txt")), 10)
	if len(l) != 6 {
		t.Fatalf("len %d: %+v", len(l), l)
	}
	if l[0].User != "alice" || l[0].TTY != "pts/2" || l[0].Host != "203.0.113.24" || l[0].Duration != "00:05" || l[0].End.IsZero() {
		t.Errorf("l0 = %+v", l[0])
	}
	if l[1].TTY != "web console" || l[1].Host != "::ffff:203.0.113.24" {
		t.Errorf("l1 = %+v", l[1])
	}
	if !l[2].Active() || l[2].Host != "local" {
		t.Errorf("l2 = %+v", l[2])
	}
	if l[3].Status != "down" || l[4].Status != "crash" || l[4].User != "bob" {
		t.Errorf("l3/l4 = %+v / %+v", l[3], l[4])
	}
	// "gone - no logout" has no end time and must not look like a normal
	// ended session.
	if l[5].User != "carol" || l[5].Status != "gone" || !l[5].End.IsZero() || l[5].Active() {
		t.Errorf("l5 = %+v", l[5])
	}
	if got := ParseLast([]byte(read(t, "testdata/last.txt")), 2); len(got) != 2 {
		t.Errorf("keep 2: %d", len(got))
	}
}

func TestSELinux(t *testing.T) {
	s := ReadSELinux("testdata/root", "testdata/root")
	if s.Mode != ModeEnforcing || s.ConfigMode != "enforcing" || s.Policy != "targeted" || s.PolicyVers != "35" || s.MLS {
		t.Errorf("root = %+v", s)
	}
	if s := ReadSELinux("testdata/permissive", "testdata/permissive"); s.Mode != ModePermissive || s.ConfigMode != "" {
		t.Errorf("permissive = %+v", s)
	}
	if s := ReadSELinux("testdata/disabled", "testdata/disabled"); s.Mode != ModeDisabled {
		t.Errorf("disabled = %+v", s)
	}
}

func TestParseIsEnabled(t *testing.T) {
	cases := []struct{ in, timer, state string }{
		{"not-found\nnot-found\nnot-found\n", "", "not installed"},
		{"disabled\nnot-found\nnot-found\n", "", "disabled"},
		{"not-found\nenabled\nnot-found\n", "dnf-automatic.timer", "enabled"},
		{"static\nlinked\nnot-found\n", "", "not installed"},
		{"disabled\nstatic\nenabled-runtime\n", Timers[2], "enabled"},
	}
	for _, c := range cases {
		if tm, st := ParseIsEnabled([]byte(c.in)); tm != c.timer || st != c.state {
			t.Errorf("%q = %q %q", c.in, tm, st)
		}
	}
}

func TestZoneSettings(t *testing.T) {
	z := ParseZoneSettings("public", map[string]dbus.Variant{
		"target":     dbus.MakeVariant("default"),
		"services":   dbus.MakeVariant([]string{"ssh", "dhcpv6-client"}),
		"interfaces": dbus.MakeVariant([]string{"eth0"}),
		"ports":      dbus.MakeVariant([][]any{{"8080", "tcp"}, {"53", "udp"}}),
		"masquerade": dbus.MakeVariant(true),
	})
	if z.Target != "default" || strings.Join(z.Services, ",") != "dhcpv6-client,ssh" || z.Interfaces[0] != "eth0" ||
		strings.Join(z.Ports, ",") != "8080/tcp,53/udp" || !z.Masquerade {
		t.Errorf("zone = %+v", z)
	}
	zs := []Zone{{Name: "libvirt"}, {Name: "FedoraWorkstation"}, {Name: "home"}}
	SortZones(zs, "home")
	if zs[0].Name != "home" || !zs[0].Default || zs[1].Name != "FedoraWorkstation" {
		t.Errorf("sorted = %+v", zs)
	}
}

func TestDBusErrText(t *testing.T) {
	if got := DBusErrText(dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"}); got != NeedsPriv {
		t.Error(got)
	}
	if got := DBusErrText(&dbus.Error{Name: "org.freedesktop.DBus.Error.ServiceUnknown"}); got != NotAvailable {
		t.Error(got)
	}
	if got := DBusErrText(errors.New("boom")); got != "boom" {
		t.Error(got)
	}
}

type fakeFW struct {
	fw  Firewall
	err error
}

func (f fakeFW) ReadFirewall(context.Context) (Firewall, error) { return f.fw, f.err }

func fullFake(t *testing.T) *execx.Fake {
	f := execx.NewFake()
	f.Set(cmdline("journalctl", AVCArgs), read(t, "testdata/avc.json"), 0)
	f.Set(cmdline("journalctl", FailedArgs), read(t, "testdata/failed.json"), 0)
	f.Set(cmdline("last", LastArgs), read(t, "testdata/last.txt"), 0)
	f.Set("systemctl is-enabled "+strings.Join(Timers, " "), "not-found\nnot-found\nnot-found\n", 4)
	f.Set("gsettings get org.gnome.software download-updates", "true\n", 0)
	f.Set("gsettings get org.gnome.software allow-updates", "true\n", 0)
	return f
}

func TestCollect(t *testing.T) {
	col := &Collector{SysRoot: "testdata/root", EtcRoot: "testdata/root", Run: fullFake(t), Firewall: fakeFW{fw: Firewall{
		State: "RUNNING", DefaultZone: "FedoraWorkstation", Zones: []Zone{{Name: "FedoraWorkstation", Default: true}, {Name: "libvirt"}},
	}}}
	s, err := col.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.SELinux.Mode != ModeEnforcing || s.AVCCount != 3 || s.FailedCount != 6 || len(s.Logins) != 6 ||
		s.Firewall.DefaultZone != "FedoraWorkstation" || s.AVCErr != "" || s.FailedErr != "" || s.LoginsErr != "" {
		t.Fatalf("snapshot = %+v", s)
	}
	if s.AutoUpdates.Timer != "" || s.AutoUpdates.TimerState != "not installed" || s.AutoUpdates.Gnome != "on" || !s.AutoUpdates.Enabled() {
		t.Errorf("auto updates = %+v", s.AutoUpdates)
	}
	if !strings.Contains(s.AutoUpdates.Summary(), "GNOME Software downloads updates") {
		t.Error(s.AutoUpdates.Summary())
	}
}

func TestCollectDegraded(t *testing.T) {
	f := execx.NewFake()
	f.Results[cmdline("journalctl", AVCArgs)] = execx.Result{Stderr: []byte("Hint: You are currently not seeing messages from other users and the system.\n")}
	f.Results[cmdline("journalctl", FailedArgs)] = execx.Result{ExitCode: 1} // no matches
	f.Set("wtmpdb "+strings.Join(WtmpdbArgs, " "), "", 1)
	col := &Collector{SysRoot: "testdata/disabled", EtcRoot: "testdata/disabled", Run: f,
		Firewall: fakeFW{err: dbus.Error{Name: "org.freedesktop.DBus.Error.ServiceUnknown"}}}
	s, _ := col.Collect(context.Background())
	if s.AVCErr != NeedsPriv || s.FailedErr != "" || s.FailedCount != 0 || s.Firewall.Err != NotAvailable ||
		s.SELinux.Mode != ModeDisabled || s.AutoUpdates.TimerState != NotAvailable || s.LoginsErr != NotAvailable {
		t.Fatalf("degraded = %+v", s)
	}
	if !strings.Contains(strings.Join(f.Calls, "\n"), "wtmpdb last") {
		t.Error("wtmpdb not preferred")
	}
	// Nothing installed at all.
	s, _ = (&Collector{SysRoot: "testdata/root", Run: execx.NewFake()}).Collect(context.Background())
	if s.AVCErr != NotAvailable || s.FailedErr != NotAvailable || s.Firewall.Err != NotAvailable {
		t.Fatalf("empty = %+v", s)
	}
}

func TestTileBody(t *testing.T) {
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
	check := func(want string) {
		t.Helper()
		out := TileBody(c, 30, 4)
		lines := strings.Split(out, "\n")
		if len(lines) != 4 {
			t.Fatalf("%d lines", len(lines))
		}
		for _, l := range lines {
			if ansi.StringWidth(l) != 30 {
				t.Fatalf("width %d: %q", ansi.StringWidth(l), l)
			}
		}
		if !strings.Contains(ansi.Strip(out), want) {
			t.Errorf("missing %q in\n%s", want, ansi.Strip(out))
		}
	}
	check("checking")
	s, _ := (&Collector{SysRoot: "testdata/root", EtcRoot: "testdata/root", Run: fullFake(t),
		Firewall: fakeFW{fw: Firewall{State: "RUNNING", DefaultZone: "public"}}}).Collect(context.Background())
	core.Put(c.Store, Key, s, nil)
	check("Enforcing")
	check("public")
	s.Firewall = Firewall{Err: NeedsPriv}
	core.Put(c.Store, Key, s, nil)
	check("n/a (needs")
}
