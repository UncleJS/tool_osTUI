// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package net

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

func readFixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "proc", "net", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseNetDev(t *testing.T) {
	names, c := ParseNetDev(readFixture(t, "dev"))
	if strings.Join(names, ",") != "lo,wlp0s20f3,veth0" {
		t.Fatalf("names %v", names)
	}
	if c["wlp0s20f3"] != (Counters{1000000, 200000}) || c["veth0"] != (Counters{300, 400}) {
		t.Fatalf("counters %v", c)
	}
	if Rate(100, 300, 2) != 100 || Rate(300, 100, 2) != 0 || Rate(1, 2, 0) != 0 {
		t.Fatal("Rate")
	}
}

func TestRoutes(t *testing.T) {
	v4, v6 := DefaultRoutes("testdata/proc")
	if len(v4) != 1 || v4[0] != (Route{Iface: "wlp0s20f3", Gateway: "192.168.1.1", Metric: 600}) {
		t.Fatalf("v4 %+v", v4)
	}
	if len(v6) != 1 || v6[0].Iface != "wlp0s20f3" || v6[0].Gateway != "fe80::1" || v6[0].Metric != 600 || !v6[0].V6 {
		t.Fatalf("v6 %+v", v6)
	}
	if v4, v6 := DefaultRoutes(t.TempDir()); len(v4)+len(v6) != 0 {
		t.Fatal("no files should mean no routes")
	}
}

func TestHexIP(t *testing.T) {
	cases := map[string]string{
		"0100007F":                         "127.0.0.1",
		"0101A8C0":                         "192.168.1.1",
		"00000000000000000000000001000000": "::1",
		"B80D0120000000000000000001000000": "2001:db8::1",
	}
	for in, want := range cases {
		if got := hexIP(in).String(); got != want {
			t.Errorf("%s: %s want %s", in, got, want)
		}
	}
	if hexIP("xyz") != nil || hexIP("0102") != nil {
		t.Fatal("bad input should give nil")
	}
}

func TestParseSockets(t *testing.T) {
	tcp := ParseSockets(readFixture(t, "tcp"), "tcp")
	if len(tcp) != 2 || tcp[0].Addr != "127.0.0.53" || tcp[0].Port != 53 || tcp[0].UID != 193 || tcp[0].Inode != 23456 ||
		tcp[1].Addr != "*" || tcp[1].Port != 22 {
		t.Fatalf("tcp %+v", tcp)
	}
	tcp6 := ParseSockets(readFixture(t, "tcp6"), "tcp6")
	if len(tcp6) != 1 || tcp6[0].Addr != "::1" || tcp6[0].Port != 631 {
		t.Fatalf("tcp6 %+v", tcp6)
	}
	udp := ParseSockets(readFixture(t, "udp"), "udp")
	if len(udp) != 1 || udp[0].Port != 5353 || udp[0].Addr != "*" {
		t.Fatalf("udp (connected must be skipped) %+v", udp)
	}
	if len(ParseSockets(readFixture(t, "udp6"), "udp6")) != 0 {
		t.Fatal("udp6 header only")
	}
}

// fakeProc builds a procfs root with the fixture net files plus processes
// whose fd dirs hold socket links.
func fakeProc(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "net"), 0o755)
	for _, f := range []string{"tcp", "tcp6", "udp", "udp6", "route", "ipv6_route", "dev"} {
		os.WriteFile(filepath.Join(root, "net", f), readFixture(t, f), 0o644)
	}
	mkProc(t, root, 1000, "cupsd", "/dev/null", "socket:[33333]", "socket:[77777]")
	mkProc(t, root, 1001, "avahi-daemon", "pipe:[5]", "socket:[44444]")
	mkProc(t, root, 1002, "bash", "/dev/pts/0")
	return root
}

func mkProc(t *testing.T, root string, pid int, comm string, links ...string) {
	t.Helper()
	fd := filepath.Join(root, strconv.Itoa(pid), "fd")
	os.MkdirAll(fd, 0o755)
	os.WriteFile(filepath.Join(root, strconv.Itoa(pid), "comm"), []byte(comm+"\n"), 0o644)
	for i, l := range links {
		if err := os.Symlink(l, filepath.Join(fd, strconv.Itoa(i))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSocketOwners(t *testing.T) {
	root := fakeProc(t)
	root0 := 0
	c := &SocketCollector{ProcRoot: root, UID: &root0, LookupUser: func(uid int) string { return "u" + strconv.Itoa(uid) }}
	s, err := c.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.List) != 4 || s.Resolved != 2 {
		t.Fatalf("sockets %+v", s)
	}
	by := map[int]Socket{}
	for _, x := range s.List {
		by[x.Port] = x
	}
	if by[631].PID != 1000 || by[631].Process != "cupsd" || by[631].User != "u1000" {
		t.Fatalf("631 %+v", by[631])
	}
	if by[5353].Process != "avahi-daemon" || by[53].PID != 0 || by[53].Process != "-" || by[22].Process != "-" {
		t.Fatalf("owners %+v", by)
	}
	if s.List[0].Port != 22 || s.List[3].Port != 5353 {
		t.Fatalf("order %+v", s.List)
	}
	// No new inodes: the cached owners are used without rescanning.
	os.RemoveAll(filepath.Join(root, "1000"))
	s, _ = c.Collect(context.Background())
	for _, x := range s.List {
		if x.Port == 631 && x.Process != "cupsd" {
			t.Fatal("owner should come from cache")
		}
	}
	// A vanished socket drops out of the cache.
	os.WriteFile(filepath.Join(root, "net", "tcp6"), readFixture(t, "udp6"), 0o644)
	c.Collect(context.Background())
	if _, ok := c.owners[33333]; ok {
		t.Fatal("stale owner kept")
	}
	// As a normal user only own sockets are looked up (avahi's uid 70 is not).
	me := 1000
	os.WriteFile(filepath.Join(root, "net", "tcp6"), readFixture(t, "tcp6"), 0o644)
	mkProc(t, root, 1000, "cupsd", "socket:[33333]")
	u := &SocketCollector{ProcRoot: root, UID: &me, LookupUser: lookupUser}
	s, _ = u.Collect(context.Background())
	if s.Resolved != 1 {
		t.Fatalf("as uid 1000: resolved %d", s.Resolved)
	}
	for _, x := range s.List {
		if (x.Port == 631) != (x.Process == "cupsd") {
			t.Fatalf("as uid 1000: %+v", x)
		}
	}
	// No socket files at all is an error.
	if _, err := (&SocketCollector{ProcRoot: t.TempDir()}).Collect(context.Background()); err == nil {
		t.Fatal("expected error")
	}
}

// A scan cut short by cancellation must not cache the inodes it did not
// reach as "not visible".
func TestSocketOwnersCancelledScan(t *testing.T) {
	root := fakeProc(t)
	root0 := 0
	c := &SocketCollector{ProcRoot: root, UID: &root0, LookupUser: func(uid int) string { return "u" + strconv.Itoa(uid) }}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s, err := c.Collect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.Resolved != 0 || len(c.owners) != 0 {
		t.Fatalf("cancelled scan cached %+v", c.owners)
	}
	s, _ = c.Collect(context.Background())
	if s.Resolved != 2 {
		t.Fatalf("next scan resolved %d, want 2", s.Resolved)
	}
}

func TestSocketOwnerNameSanitized(t *testing.T) {
	root := fakeProc(t)
	os.WriteFile(filepath.Join(root, "1000", "comm"), []byte("evil\x1b]0;x\x07\n"), 0o644)
	root0 := 0
	c := &SocketCollector{ProcRoot: root, UID: &root0, LookupUser: func(uid int) string { return "u" + strconv.Itoa(uid) }}
	s, _ := c.Collect(context.Background())
	for _, x := range s.List {
		if x.PID == 1000 && x.Process != "evil?]0;x?" {
			t.Fatalf("process %q", x.Process)
		}
	}
}

func TestIsVirtual(t *testing.T) {
	sys := t.TempDir()
	os.MkdirAll(filepath.Join(sys, "class", "net"), 0o755)
	os.Symlink("../../devices/virtual/net/eth9", filepath.Join(sys, "class", "net", "eth9"))
	os.Symlink("../../devices/pci0000:00/0000:00:14.3/net/wlp0s20f3", filepath.Join(sys, "class", "net", "wlp0s20f3"))
	if !IsVirtual(sys, "eth9") || IsVirtual(sys, "wlp0s20f3") {
		t.Fatal("sysfs detection")
	}
	if !IsVirtual(sys, "veth1a2b") || !IsVirtual(sys, "podman0") || !IsVirtual(sys, "lo") || IsVirtual(sys, "enp3s0") {
		t.Fatal("name fallback")
	}
}

func TestSamplerRates(t *testing.T) {
	root := fakeProc(t)
	meta := []IfaceInfo{
		{Name: "lo", Up: true, Running: true, MTU: 65536, Loopback: true, V4: []string{"127.0.0.1/8"}, V6: []string{"::1/128"}},
		{Name: "wlp0s20f3", Up: true, Running: true, MTU: 1500, MAC: "aa:bb:cc:dd:ee:ff", V4: []string{"192.168.1.10/24"}, V6: []string{"fe80::2/64", "2001:db8::10/64"}},
		{Name: "veth0", Up: true, MTU: 1500},
	}
	calls := 0
	s := &Sampler{ProcRoot: root, SysRoot: "/nonexistent", List: func() ([]IfaceInfo, error) { calls++; return meta, nil }}
	t0 := time.Unix(1000, 0)
	snap, err := s.collect(t0)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Ifaces[0].Name != "wlp0s20f3" || snap.Ifaces[0].Virtual || !snap.Ifaces[1].Virtual || !snap.Ifaces[2].Virtual {
		t.Fatalf("order/virtual %+v", snap.Ifaces)
	}
	if snap.RxRate != 0 || len(snap.RxHist) != 0 {
		t.Fatal("first sample has no rate")
	}
	if snap.Primary != "wlp0s20f3" || snap.PrimaryIP != "192.168.1.10" || snap.Gateway != "192.168.1.1" {
		t.Fatalf("primary %q %q %q", snap.Primary, snap.PrimaryIP, snap.Gateway)
	}

	// 2s later: wlp +2 MB rx / +100 kB tx, veth +1 MB rx (excluded from totals).
	dev := strings.NewReplacer("1000000    2000", "3000000    2000", "200000    1500", "300000    1500",
		" 300       3", " 1000300       3").Replace(string(readFixture(t, "dev")))
	os.WriteFile(filepath.Join(root, "net", "dev"), []byte(dev), 0o644)
	snap, _ = s.collect(t0.Add(2 * time.Second))
	w := snap.Ifaces[0]
	if w.RxRate != 1e6 || w.TxRate != 5e4 || w.State != "up" || w.MAC != "aa:bb:cc:dd:ee:ff" || len(w.RxHist) != 1 {
		t.Fatalf("wlp %+v", w)
	}
	var veth Iface
	for _, i := range snap.Ifaces {
		if i.Name == "veth0" {
			veth = i
		}
	}
	if veth.RxRate != 500000 || veth.State != "no-carrier" {
		t.Fatalf("veth %+v", veth)
	}
	if snap.RxRate != 1e6 || snap.TxRate != 5e4 || len(snap.RxHist) != 1 {
		t.Fatalf("totals %v %v", snap.RxRate, snap.TxRate)
	}
	if calls != 1 {
		t.Fatalf("metadata refreshed %d times, want 1 within MetaEvery", calls)
	}
}

func TestChecker(t *testing.T) {
	ok := func(context.Context, string) ([]string, error) { return []string{"1.2.3.4"}, nil }
	fail := func(context.Context, string) ([]string, error) { return nil, errors.New("timeout") }
	o, _ := (&Checker{ProcRoot: "testdata/proc", Lookup: ok}).Check(context.Background())
	if o.Status != StatusOnline || !o.Route4 || !o.Route6 || o.Iface != "wlp0s20f3" || o.Host != DefaultHost {
		t.Fatalf("%+v", o)
	}
	o, _ = (&Checker{ProcRoot: "testdata/proc", Lookup: fail}).Check(context.Background())
	if o.Status != StatusDNS || o.DNSError != "timeout" {
		t.Fatalf("%+v", o)
	}
	n := 0
	flaky := func(ctx context.Context, h string) ([]string, error) {
		if n++; n == 1 {
			return fail(ctx, h)
		}
		return ok(ctx, h)
	}
	o, _ = (&Checker{ProcRoot: "testdata/proc", Lookup: flaky}).Check(context.Background())
	if o.Status != StatusOnline || n != 2 {
		t.Fatalf("retry: n=%d %+v", n, o)
	}
	o, _ = (&Checker{ProcRoot: t.TempDir(), Lookup: fail}).Check(context.Background())
	if o.Status != StatusNoRoute {
		t.Fatalf("%+v", o)
	}
	if Classify(false, true) != StatusOnline {
		t.Fatal("dns ok without route counts as online")
	}
}

func TestSum(t *testing.T) {
	got := Sum([]float64{1, 2, 3}, []float64{10, 20})
	if len(got) != 3 || got[0] != 1 || got[1] != 12 || got[2] != 23 {
		t.Fatalf("%v", got)
	}
}

func TestDashTile(t *testing.T) {
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
	tile := DashTile(c)
	if tile.Title != "Network" || !strings.Contains(ansi.Strip(tile.Body(30, 4)), "sampling") {
		t.Fatal("placeholder")
	}
	core.Put(c.Store, Key, Snapshot{RxRate: 1 << 20, TxRate: 2048, RxHist: []float64{1, 5, 3}, TxHist: []float64{0, 1, 1},
		Primary: "wlp0s20f3", PrimaryIP: "192.168.1.10"}, nil)
	core.Put(c.Store, OnlineKey, Online{Status: StatusOnline, Latency: 23 * time.Millisecond}, nil)
	out := ansi.Strip(tile.Body(30, 4))
	for _, want := range []string{"↓ 1.0 MiB/s", "↑ 2.0 KiB/s", "wlp0s20f3 192.168.1.10", "● online · dns 23 ms"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	for _, l := range strings.Split(out, "\n") {
		if ansi.StringWidth(l) > 30 {
			t.Fatalf("too wide %q", l)
		}
	}
	core.Put(c.Store, OnlineKey, Online{Status: StatusNoRoute}, nil)
	if !strings.Contains(ansi.Strip(tile.Body(30, 4)), "● no route") {
		t.Fatal("offline status")
	}
}

func TestModuleComposite(t *testing.T) {
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
	m := NewModule(c).(*module)
	if len(m.parts) != 3 || m.Init() == nil {
		t.Fatal("module parts")
	}
}

// BenchmarkSockets measures a steady-state socket collection (owners cached).
func BenchmarkSockets(b *testing.B) {
	c := NewSocketCollector()
	for i := 0; i < b.N; i++ {
		if _, err := c.Collect(context.Background()); err != nil {
			b.Skip(err)
		}
	}
}

// BenchmarkSocketsColdScan measures a full /proc/*/fd owner scan.
func BenchmarkSocketsColdScan(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if _, err := NewSocketCollector().Collect(context.Background()); err != nil {
			b.Skip(err)
		}
	}
}

// BenchmarkInterfaces measures one rate sample including metadata.
func BenchmarkInterfaces(b *testing.B) {
	s := NewSampler()
	s.MetaEvery = time.Nanosecond
	for i := 0; i < b.N; i++ {
		if _, err := s.Sample(context.Background()); err != nil {
			b.Skip(err)
		}
	}
}
