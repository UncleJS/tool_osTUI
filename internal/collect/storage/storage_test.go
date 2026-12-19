// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// nvmeNext is the nvme0n1 line of the fixture advanced by fixed deltas.
const nvmeNext = " 259       0 nvme0n1 3363989 23961 127897944 742332 7790835 6522094 253218818 2671242 0 527995 3513634 66669 0 158362016 26029 162844 74029\n"

func TestParseAndRates(t *testing.T) {
	b, err := os.ReadFile("testdata/proc/diskstats.1")
	if err != nil {
		t.Fatal(err)
	}
	stats := ParseDiskstats(b)
	if len(stats) != 6 || stats[0].Name != "nvme0n1" || stats[0].Reads != 3363889 || stats[0].IOTicks != 527745 {
		t.Fatalf("stats = %+v", stats)
	}
	sb := listSysBlock("testdata/sysblock")
	var whole []string
	for _, s := range stats {
		if IsWholeDisk(s.Name, sb) {
			whole = append(whole, s.Name)
		}
	}
	if strings.Join(whole, ",") != "nvme0n1" {
		t.Fatalf("whole disks = %v", whole)
	}
	for name, want := range map[string]bool{"sda": true, "sda1": false, "nvme1n1": true, "nvme1n1p2": false, "mmcblk0": true, "mmcblk0p1": false, "loop0": false, "dm-1": false, "zram0": false} {
		if IsWholeDisk(name, nil) != want {
			t.Errorf("IsWholeDisk(%s) != %v", name, want)
		}
	}

	var s ioSampler
	t0 := time.Unix(1000, 0)
	if d, _, _ := s.sample(stats, sb, t0); d != nil {
		t.Fatal("first sample should have no rates")
	}
	d, r, w := s.sample(ParseDiskstats([]byte(nvmeNext)), sb, t0.Add(time.Second))
	if len(d) != 1 {
		t.Fatalf("disks = %+v", d)
	}
	n := d[0]
	if n.ReadBps != 1<<20 || n.WriteBps != 2<<20 || n.ReadIOPS != 100 || n.WriteIOPS != 50 || n.Util != 25 {
		t.Fatalf("rates = %+v", n)
	}
	if len(r) != 1 || r[0] != 1<<20 || w[0] != 2<<20 || len(n.ReadHistory) != 1 {
		t.Fatalf("history r=%v w=%v", r, w)
	}
}

func TestBtrfs(t *testing.T) {
	fss, err := ReadBtrfs("testdata/btrfs", "testdata/btrfs_sysblock")
	if err != nil {
		t.Fatal(err)
	}
	if len(fss) != 1 {
		t.Fatalf("fss = %+v", fss)
	}
	f := fss[0]
	if f.Label != "fedora" || len(f.Allocs) != 3 || f.Devices[0] != "dm-0" || f.DeviceSize != 1948065792*512 {
		t.Fatalf("fs = %+v", f)
	}
	data, meta := f.Allocs[0], f.Allocs[1]
	if data.Type != "data" || data.Profile != "single" || data.Total != 364006866944 || data.Used != 347412963328 {
		t.Fatalf("data = %+v", data)
	}
	if meta.Profile != "dup" || meta.DiskTotal != 2*meta.Total {
		t.Fatalf("meta = %+v", meta)
	}
	if want := f.DeviceSize - (364006866944 + 8589934592 + 16777216); f.Unallocated != want {
		t.Fatalf("unallocated = %d want %d", f.Unallocated, want)
	}
	if meta.RawRatio() != 2 || data.RawRatio() != 1 {
		t.Fatalf("raw ratio meta=%v data=%v", meta.RawRatio(), data.RawRatio())
	}
	if want := uint64(347412963328 + 2525691904 + 65536); f.Used != want {
		t.Fatalf("used = %d want %d", f.Used, want)
	}
	if want := (364006866944 - 347412963328) + f.Unallocated; f.FreeEst != want {
		t.Fatalf("free = %d want %d", f.FreeEst, want)
	}
	if len(f.DeviceLabels) != 1 || f.DeviceLabels[0] != "nvme0n1p3 (LUKS)" {
		t.Fatalf("labels = %v", f.DeviceLabels)
	}
	if fss, _ := ReadBtrfs("testdata/btrfs", "testdata/none"); fss[0].DeviceLabels[0] != "dm-0" {
		t.Fatalf("fallback label = %v", fss[0].DeviceLabels)
	}
	if fss, err := ReadBtrfs("testdata/none", ""); err != nil || fss != nil {
		t.Fatal("missing root should be empty")
	}
}

type fakeUDisks struct {
	objs    Objects
	err     error
	attrs   map[string]dbus.Variant
	attrErr error
}

func (f fakeUDisks) ManagedObjects(context.Context) (Objects, error) { return f.objs, f.err }
func (f fakeUDisks) NVMeAttributes(context.Context, dbus.ObjectPath) (map[string]dbus.Variant, error) {
	return f.attrs, f.attrErr
}

const nvmePath = dbus.ObjectPath("/org/freedesktop/UDisks2/drives/CT1000P3PSSD8_25054DEC8627")

// hostObjects mirrors what udisksd reported on the development host.
func hostObjects() Objects {
	v := dbus.MakeVariant
	return Objects{
		nvmePath: {
			ifaceDrive: {"Model": v("CT1000P3PSSD8"), "Vendor": v(""), "Serial": v("25054DEC8627"), "Revision": v("P9CR420"),
				"Size": v(uint64(0)), "SortKey": v("00coldplug/00fixed/nvme0"), "Removable": v(false)},
			ifaceNVMe: {"SmartCriticalWarning": v([]string{}), "SmartPowerOnHours": v(uint64(9075)),
				"SmartTemperature": v(uint16(314)), "SmartUpdated": v(uint64(1794420811))},
		},
		"/org/freedesktop/UDisks2/drives/WDC_X": {
			ifaceDrive: {"Model": v("WDC WD40"), "Serial": v("WX123"), "SortKey": v("01hotplug/sda"), "Size": v(uint64(4e12))},
			ifaceAta: {"SmartSupported": v(true), "SmartEnabled": v(true), "SmartFailing": v(true),
				"SmartTemperature": v(310.15), "SmartPowerOnSeconds": v(uint64(7200)), "SmartNumBadSectors": v(int64(8))},
		},
		"/org/freedesktop/UDisks2/block_devices/nvme0n1": {
			ifaceBlock: {"Drive": v(nvmePath), "Size": v(uint64(1000204886016)), "PreferredDevice": v([]byte("/dev/nvme0n1\x00"))},
		},
		"/org/freedesktop/UDisks2/block_devices/nvme0n1p1": {
			ifaceBlock: {"Drive": v(nvmePath), "Size": v(uint64(600 << 20)), "PreferredDevice": v([]byte("/dev/nvme0n1p1\x00"))},
			ifacePart:  {"Number": v(uint32(1))},
		},
		"/org/freedesktop/UDisks2/block_devices/zram0": {
			ifaceBlock: {"Drive": v(dbus.ObjectPath("/")), "Size": v(uint64(8 << 30))},
		},
	}
}

func hostAttrs() map[string]dbus.Variant {
	v := dbus.MakeVariant
	return map[string]dbus.Variant{
		"avail_spare": v(byte(100)), "spare_thresh": v(byte(5)), "percent_used": v(byte(10)),
		"total_data_read": v(uint64(14645873152000)), "total_data_written": v(uint64(37751217152000)),
		"power_cycles": v(uint64(807)), "unsafe_shutdowns": v(uint64(61)), "media_errors": v(uint64(0)),
	}
}

func TestReadHealth(t *testing.T) {
	h := ReadHealth(context.Background(), fakeUDisks{objs: hostObjects(), attrs: hostAttrs()})
	if h.Err != "" || len(h.Drives) != 2 {
		t.Fatalf("health = %+v", h)
	}
	n := h.Drives[0]
	if n.Kind != "NVMe" || n.Device != "/dev/nvme0n1" || n.Size != 1000204886016 || n.Serial != "********8627" ||
		n.Health != HealthOK || n.PercentUsed != 10 || n.AvailSpare != 100 || n.PowerOnHours != 9075 ||
		n.UnsafeShutdowns != 61 || n.MediaErrors != 0 || int(n.TempC) != 40 {
		t.Fatalf("nvme = %+v", n)
	}
	a := h.Drives[1]
	if a.Kind != "ATA" || a.Health != HealthFailing || a.PowerOnHours != 2 || int(a.TempC+0.5) != 37 || len(a.Warnings) != 2 || a.Serial != "*X123" {
		t.Fatalf("ata = %+v", a)
	}

	h = ReadHealth(context.Background(), fakeUDisks{objs: hostObjects(),
		attrErr: dbus.Error{Name: "org.freedesktop.UDisks2.Error.NotAuthorizedCanObtain"}})
	if h.Drives[0].AttrErr != NeedsPriv || h.Drives[0].PercentUsed != -1 || h.Drives[0].Health != HealthOK {
		t.Fatalf("denied attrs = %+v", h.Drives[0])
	}

	objs := hostObjects()
	objs[nvmePath][ifaceNVMe]["SmartCriticalWarning"] = dbus.MakeVariant([]string{"spare"})
	h = ReadHealth(context.Background(), fakeUDisks{objs: objs, attrs: map[string]dbus.Variant{"media_errors": dbus.MakeVariant(uint64(3))}})
	if d := h.Drives[0]; d.Health != HealthWarn || len(d.Warnings) != 2 {
		t.Fatalf("warn = %+v", d)
	}

	h = ReadHealth(context.Background(), fakeUDisks{err: dbus.Error{Name: "org.freedesktop.DBus.Error.ServiceUnknown"}})
	if h.Err != NotAvailable {
		t.Fatalf("err = %q", h.Err)
	}
	if got := DBusErrText(errors.New("weird")); got != "weird" {
		t.Fatal(got)
	}
}

func TestCollectAndTile(t *testing.T) {
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
	if out := ansi.Strip(TileBody(c, 30, 4)); !strings.Contains(out, "sampling") {
		t.Fatal(out)
	}
	col := &Collector{ProcRoot: "testdata/proc", SysBlock: "testdata/sysblock", BtrfsRoot: "testdata/btrfs",
		UDisks: fakeUDisks{objs: hostObjects(), attrs: hostAttrs()}, FirstDelay: time.Millisecond}
	// The fixture has no "diskstats" file name, so point ProcRoot at a temp copy.
	dir := t.TempDir()
	b, _ := os.ReadFile("testdata/proc/diskstats.1")
	if err := os.WriteFile(filepath.Join(dir, "diskstats"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	col.ProcRoot = dir
	s, err := col.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Disks) != 1 || len(s.Btrfs) != 1 || len(s.Health.Drives) != 2 || s.IOErr != "" {
		t.Fatalf("snapshot = %+v", s)
	}
	at := s.Health.At
	s, _ = col.Collect(context.Background())
	if !s.Health.At.Equal(at) {
		t.Fatal("health should be cached")
	}
	col.ForceHealth()
	s, _ = col.Collect(context.Background())
	if s.Health.At.Equal(at) {
		t.Fatal("ForceHealth should re-read")
	}
	core.Put(c.Store, Key, s, nil)
	tile := DashTile(c)
	if tile.Title != "Disk I/O & health" {
		t.Fatal(tile.Title)
	}
	for _, w := range []int{20, 30, 60} {
		lines := strings.Split(tile.Body(w, 4), "\n")
		if len(lines) != 4 {
			t.Fatalf("lines = %d", len(lines))
		}
		for _, l := range lines {
			if ansi.StringWidth(l) != w {
				t.Fatalf("w=%d width=%d %q", w, ansi.StringWidth(l), l)
			}
		}
	}
	out := ansi.Strip(tile.Body(60, 4))
	for _, want := range []string{"R 0 B/s", "nvme0n1 OK · 10% used · 41°C", "FAILING"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}

	col2 := &Collector{ProcRoot: "testdata/none", BtrfsRoot: "testdata/none"}
	s, err = col2.Collect(context.Background())
	if err != nil || s.IOErr == "" || s.Health.Err != NotAvailable {
		t.Fatalf("degraded = %+v err=%v", s, err)
	}
}

func TestScan(t *testing.T) {
	root := t.TempDir()
	mk := func(p string, n int) {
		t.Helper()
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, n)
		_, _ = rand.Read(buf) // incompressible, so allocation ≈ size on btrfs+zstd
		if err := os.WriteFile(full, buf, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("big/a/b/file", 3<<20)
	mk("big/c", 1<<20)
	mk("small/x", 10<<10)
	mk("top.iso", 2<<20)
	if err := os.Symlink(filepath.Join(root, "big"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(root, "big/c"), filepath.Join(root, "small/hard")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "locked/inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(filepath.Join(root, "locked"), 0o000)
	defer os.Chmod(filepath.Join(root, "locked"), 0o755)

	res := RunScan(context.Background(), root)
	if res.Err != nil || res.Canceled || res.Children != 5 {
		t.Fatalf("res = %+v", res)
	}
	var names []string
	for _, d := range res.Top {
		names = append(names, d.Name)
	}
	if len(names) < 3 || names[0] != "big" || names[1] != "top.iso" || names[2] != "small" {
		t.Fatalf("order = %v (%+v)", names, res.Top)
	}
	if res.Top[0].Size < 4<<20 || res.Top[0].Files != 2 {
		t.Fatalf("big = %+v", res.Top[0])
	}
	if res.Top[2].Size > 1<<20 { // the hard link to big/c is not counted twice
		t.Fatalf("small = %+v", res.Top[2])
	}
	for _, d := range res.Top {
		if d.Name == "link" && d.Size != 0 {
			t.Fatal("symlink followed")
		}
	}
	if os.Geteuid() != 0 && res.Skipped == 0 {
		t.Fatal("unreadable dir should be skipped")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if res := RunScan(ctx, root); !res.Canceled {
		t.Fatal("expected cancel")
	}
	if res := RunScan(context.Background(), filepath.Join(root, "missing")); res.Err == nil {
		t.Fatal("expected error")
	}
}

func TestScanCmd(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "f"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	sc := NewScan(7, root)
	sc.Interval = time.Millisecond
	msg := sc.Start()()
	for i := 0; i < 1000; i++ {
		if _, ok := msg.(ScanDoneMsg); ok {
			break
		}
		p, ok := msg.(ScanProgressMsg)
		if !ok || p.ID != 7 {
			t.Fatalf("msg = %#v", msg)
		}
		msg = sc.Wait()()
	}
	done, ok := msg.(ScanDoneMsg)
	if !ok || done.ID != 7 || len(done.Result.Top) != 1 || done.Result.Top[0].Name != "f" {
		t.Fatalf("done = %#v", msg)
	}
	if _, ok := sc.Wait()().(ScanDoneMsg); !ok {
		t.Fatal("Wait after done should repeat the result")
	}
}

func TestScanTimedFromStart(t *testing.T) {
	sc := NewScan(1, t.TempDir())
	if p := sc.Progress(); p.Elapsed != 0 {
		t.Fatalf("elapsed before start = %v", p.Elapsed)
	}
	time.Sleep(50 * time.Millisecond) // queued, not yet started
	before := time.Now()
	msg := sc.Start()()
	for i := 0; i < 1000; i++ {
		if _, ok := msg.(ScanDoneMsg); ok {
			break
		}
		msg = sc.Wait()()
	}
	done, ok := msg.(ScanDoneMsg)
	if !ok {
		t.Fatalf("msg = %#v", msg)
	}
	if done.Result.Started.Before(before) {
		t.Errorf("Started %v is before Start was run (%v)", done.Result.Started, before)
	}
	if done.Result.Duration >= 50*time.Millisecond {
		t.Errorf("duration %v includes the time before Start", done.Result.Duration)
	}
}
