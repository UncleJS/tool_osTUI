// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package podman

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

// Fixtures were recorded on the dev host (Fedora 44, podman 5.8) with the
// read-only commands named in each test, trimmed to a few pods.

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const (
	cmdPs      = "podman ps -a --format json"
	cmdPods    = "podman pod ps --format json"
	cmdStats   = "podman stats --no-stream --format {{json .}}"
	cmdImages  = "podman images --format json"
	cmdDf      = "podman system df --format json"
	cmdInspect = "podman container inspect d73b76c98376ef32f9667696027ddceeca2d41151b02c1d48ac5af59c3806507 --format json"
)

func fakeAll(t *testing.T) *execx.Fake {
	return execx.NewFake().
		Set(cmdPs, fixture(t, "ps.json"), 0).
		Set(cmdPods, fixture(t, "pod_ps.json"), 0).
		Set(cmdStats, fixture(t, "stats.ndjson"), 0).
		Set(cmdImages, fixture(t, "images.json"), 0).
		Set(cmdDf, fixture(t, "system_df.json"), 0)
}

func TestParseContainers(t *testing.T) {
	cs, err := ParseContainers([]byte(fixture(t, "ps.json")))
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 12 {
		t.Fatalf("got %d containers", len(cs))
	}
	var db, infra *Container
	for i := range cs {
		switch cs[i].Name {
		case "bookmark-db":
			db = &cs[i]
		case "systemd-bookmark-infra":
			infra = &cs[i]
		}
	}
	if db == nil || infra == nil {
		t.Fatal("bookmark-db or infra missing")
	}
	if db.State != "running" || db.Health != "healthy" || db.Image != "docker.io/library/mariadb:11" {
		t.Errorf("db = %+v", *db)
	}
	if db.Created.IsZero() || db.Started.IsZero() || !db.Exited.IsZero() {
		t.Errorf("db times: created %v started %v exited %v", db.Created, db.Started, db.Exited)
	}
	if !infra.Infra || infra.Image != "" {
		t.Errorf("infra = %+v", *infra)
	}
	if db.PodID == "" || db.PodID != infra.PodID {
		t.Errorf("pod ids differ: %q %q", db.PodID, infra.PodID)
	}
}

func TestHealthFromStatus(t *testing.T) {
	cases := map[string]string{
		"Up 14 hours (healthy)":           "healthy",
		"Up 2 minutes (unhealthy)":        "unhealthy",
		"Up 3 seconds (starting)":         "starting",
		"Up 3 seconds (health: starting)": "starting",
		"Exited (1) 3 hours ago":          "",
		"Up 10 hours":                     "",
	}
	for in, want := range cases {
		if got := healthFromStatus(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestPortString(t *testing.T) {
	cases := []struct {
		p    Port
		want string
	}{
		{Port{HostIP: "127.0.0.1", HostPort: 39043, ContainerPort: 39043, Range: 1, Protocol: "tcp"}, "127.0.0.1:39043->39043/tcp"},
		{Port{HostPort: 8081, ContainerPort: 80, Range: 1, Protocol: "tcp"}, "8081->80/tcp"},
		{Port{HostPort: 8000, ContainerPort: 9000, Range: 3, Protocol: "udp"}, "8000-8002->9000-9002/udp"},
		{Port{ContainerPort: 80, Range: 1}, "80/tcp"},
	}
	for _, c := range cases {
		if got := c.p.String(); got != c.want {
			t.Errorf("got %q want %q", got, c.want)
		}
	}
}

func TestParsePodsImagesDf(t *testing.T) {
	pods, err := ParsePods([]byte(fixture(t, "pod_ps.json")))
	if err != nil || len(pods) != 4 {
		t.Fatalf("pods %d %v", len(pods), err)
	}
	if pods[0].Name != "dev_pegxit" || pods[0].Containers != 15 || pods[0].Running != 15 {
		t.Errorf("pod[0] = %+v", pods[0])
	}
	imgs, err := ParseImages([]byte(fixture(t, "images.json")))
	if err != nil {
		t.Fatal(err)
	}
	// 43 entries, phpmyadmin:latest/:5 is listed twice under one ID.
	if len(imgs) != 42 {
		t.Fatalf("images %d", len(imgs))
	}
	if !imgs[len(imgs)-1].Dangling || imgs[0].Dangling {
		t.Error("dangling images must sort last")
	}
	snap := Snapshot{Images: imgs}
	if n, sz := snap.Dangling(); n != 5 || sz == 0 {
		t.Errorf("dangling %d %d", n, sz)
	}
	df, err := ParseDiskUsage([]byte(fixture(t, "system_df.json")))
	if err != nil || len(df) != 3 {
		t.Fatalf("df %v %v", df, err)
	}
	if df[0].Type != "Images" || df[0].Reclaimable != 3435730535 || df[2].Type != "Local Volumes" {
		t.Errorf("df = %+v", df)
	}
}

func TestParseStats(t *testing.T) {
	st, err := ParseStats([]byte(fixture(t, "stats.ndjson")))
	if err != nil || len(st) != 12 {
		t.Fatalf("stats %d %v", len(st), err)
	}
	for _, s := range st {
		if s.ID == "" || s.MemLimit == 0 || s.SystemNano == 0 {
			t.Errorf("bad stat %+v", s)
		}
	}
	arr, err := ParseStats([]byte(`[{"ContainerID":"a","CPU":1.5}]`))
	if err != nil || len(arr) != 1 || arr[0].CPU != 1.5 {
		t.Errorf("array form: %v %v", arr, err)
	}
}

func TestCollectSchedule(t *testing.T) {
	f := fakeAll(t)
	now := time.Date(2026, 11, 11, 18, 0, 0, 0, time.UTC)
	col := &Collector{Run: f, Now: func() time.Time { return now }}
	snap, err := col.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	n := snap.Counts()
	if n.Total != 10 || n.Running != 10 || n.Infra != 2 || n.Failed != 0 {
		t.Errorf("counts %+v", n)
	}
	var db Container
	for _, c := range snap.Containers {
		if c.Name == "bookmark-db" {
			db = c
		}
	}
	if db.PodName != "systemd-bookmark" {
		t.Errorf("pod name not resolved: %q", db.PodName)
	}
	if !db.HasStats || db.Mem == 0 {
		t.Errorf("stats not merged: %+v", db)
	}
	if len(snap.Images) == 0 || len(snap.Disk) != 3 {
		t.Fatal("slow parts missing on first collection")
	}

	// Second run 5s later: ps, pods and stats run, images and df do not.
	f.Calls = nil
	now = now.Add(5 * time.Second)
	if _, err := col.Collect(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(f.Calls, "|")
	if strings.Contains(got, "images") || strings.Contains(got, "system df") || !strings.Contains(got, "stats") {
		t.Errorf("calls = %s", got)
	}
	// Force refreshes the slow parts too.
	f.Calls = nil
	col.Force()
	if _, err := col.Collect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.Calls, "|"); !strings.Contains(got, "images") || !strings.Contains(got, "system df") {
		t.Errorf("forced calls = %s", got)
	}
}

func TestCollectLiveCPU(t *testing.T) {
	f := execx.NewFake().
		Set(cmdPs, `[{"Id":"a","Names":["web"],"State":"running","Status":"Up 1 hour"}]`, 0).
		Set(cmdPods, `[]`, 0).Set(cmdImages, `[]`, 0).Set(cmdDf, `[]`, 0).
		Set(cmdStats, `{"ContainerID":"a","CPU":3,"CPUNano":1000000000,"SystemNano":10000000000,"MemUsage":100}`, 0)
	col := &Collector{Run: f}
	s, _ := col.Collect(context.Background())
	if s.Containers[0].CPU != 3 {
		t.Fatalf("first sample should use podman's average, got %v", s.Containers[0].CPU)
	}
	// 0.5s of CPU over 2s wall = 25%.
	f.Set(cmdStats, `{"ContainerID":"a","CPU":3,"CPUNano":1500000000,"SystemNano":12000000000,"MemUsage":100}`, 0)
	s, _ = col.Collect(context.Background())
	if got := s.Containers[0].CPU; got < 24.9 || got > 25.1 {
		t.Fatalf("live cpu = %v", got)
	}
	// Failing stats keep the last sample and record the error.
	f.Set(cmdStats, "", 125)
	s, _ = col.Collect(context.Background())
	if s.StatsErr == "" || !s.Containers[0].HasStats {
		t.Fatalf("stats error handling: %+v", s)
	}
}

func TestCollectNoRunningSkipsStats(t *testing.T) {
	f := execx.NewFake().
		Set(cmdPs, `[{"Id":"a","Names":["job"],"State":"exited","ExitCode":2,"Status":"Exited (2) 3 hours ago"}]`, 0).
		Set(cmdPods, `[]`, 0).Set(cmdImages, `[]`, 0).Set(cmdDf, `[]`, 0)
	col := &Collector{Run: f}
	s, err := col.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range f.Calls {
		if strings.Contains(c, "stats") {
			t.Fatal("stats must not run without running containers")
		}
	}
	if n := s.Counts(); n.Exited != 1 || n.Failed != 1 {
		t.Errorf("counts %+v", n)
	}
}

func TestCollectNotInstalled(t *testing.T) {
	col := &Collector{Run: execx.NewFake()}
	if _, err := col.Collect(context.Background()); err == nil {
		t.Fatal("expected error")
	}
}

// Container names, images and commands are free text; escape sequences in
// them must not survive parsing.
func TestParseSanitizes(t *testing.T) {
	esc := `\u001b]0;x\u0007\u001b[1z`
	cs, err := ParseContainers([]byte(`[{"Id":"abc","Names":["n` + esc + `"],"Image":"img` + esc + `","Command":["sh","-c","` + esc + `"],"PodName":"p` + esc + `","State":"running"}]`))
	if err != nil || len(cs) != 1 {
		t.Fatalf("%v %+v", err, cs)
	}
	c := cs[0]
	for _, s := range append([]string{c.Name, c.Image, c.PodName}, c.Command...) {
		if strings.ContainsAny(s, "\x1b\x07") {
			t.Errorf("control character in %q", s)
		}
	}
	ps, _ := ParsePods([]byte(`[{"Id":"p","Name":"pod` + esc + `"}]`))
	is, _ := ParseImages([]byte(`[{"Id":"i","Names":["x` + esc + `"]}]`))
	d, _ := ParseInspect([]byte(`[{"Id":"abc","Name":"n","Path":"/bin/` + esc + `","Args":["` + esc + `"]}]`))
	for _, s := range []string{ps[0].Name, is[0].Names[0], d.CommandLine()} {
		if strings.ContainsAny(s, "\x1b\x07") {
			t.Errorf("control character in %q", s)
		}
	}
}

func TestParseInspect(t *testing.T) {
	d, err := ParseInspect([]byte(fixture(t, "inspect.json")))
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "bookmark-db" || d.ImageName != "docker.io/library/mariadb:11" || d.CommandLine() != "docker-entrypoint.sh mariadbd" {
		t.Errorf("detail %+v", d)
	}
	if len(d.Mounts) != 1 || d.Mounts[0].Name != "bookmark-db-data" || d.Mounts[0].Destination != "/var/lib/mysql" {
		t.Errorf("mounts %+v", d.Mounts)
	}
	if d.Health != "healthy" || d.Started.IsZero() || !d.Finished.IsZero() || d.Labels == 0 {
		t.Errorf("state %+v", d)
	}
	f := execx.NewFake().Set(cmdInspect, fixture(t, "inspect.json"), 0)
	if _, err := Inspect(context.Background(), f, "d73b76c98376ef32f9667696027ddceeca2d41151b02c1d48ac5af59c3806507"); err != nil {
		t.Fatal(err)
	}
}

func TestDashTile(t *testing.T) {
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg, Run: fakeAll(t)}
	tile := DashTile(c)
	if tile.Title != "Podman" {
		t.Fatal(tile.Title)
	}
	check := func(want ...string) {
		t.Helper()
		out := tile.Body(30, 4)
		lines := strings.Split(out, "\n")
		if len(lines) != 4 {
			t.Fatalf("height %d", len(lines))
		}
		for i, l := range lines {
			if ansi.StringWidth(l) != 30 {
				t.Fatalf("line %d width %d", i, ansi.StringWidth(l))
			}
		}
		plain := ansi.Strip(out)
		for _, w := range want {
			if !strings.Contains(plain, w) {
				t.Errorf("missing %q in\n%s", w, plain)
			}
		}
	}
	check("collecting")
	col := &Collector{Run: c.Run}
	s, err := col.Collect(context.Background())
	core.Put(c.Store, Key, s, err)
	check("10 running", "0 failed", "4 pods", "42 images", "5 dangling", "3.2 GiB recl", "0 unhealthy")

	c2 := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg}
	_, err = (&Collector{Run: execx.NewFake()}).Collect(context.Background())
	core.Put(c2.Store, Key, Snapshot{}, err)
	c = c2
	tile = DashTile(c2)
	check("podman not installed")
}
