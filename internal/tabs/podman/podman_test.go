// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 UncleJS

package podmantab

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/UncleJS/tool_osTUI/internal/collect/podman"
	"github.com/UncleJS/tool_osTUI/internal/core"
	"github.com/UncleJS/tool_osTUI/internal/execx"
	"github.com/UncleJS/tool_osTUI/internal/state"
	"github.com/UncleJS/tool_osTUI/internal/ui"
)

const bookmarkDB = "d73b76c98376ef32f9667696027ddceeca2d41151b02c1d48ac5af59c3806507"

var now = time.Date(2026, 11, 11, 20, 0, 0, 0, time.UTC)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "collect", "podman", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// testCtx collects a snapshot from the real host fixtures through the
// collector (so pod names are resolved) and adds one failed container.
func testCtx(t *testing.T) *core.Ctx {
	t.Helper()
	f := execx.NewFake().
		Set("podman ps -a --format json", fixture(t, "ps.json"), 0).
		Set("podman pod ps --format json", fixture(t, "pod_ps.json"), 0).
		Set("podman stats --no-stream --format {{json .}}", fixture(t, "stats.ndjson"), 0).
		Set("podman images --format json", fixture(t, "images.json"), 0).
		Set("podman system df --format json", fixture(t, "system_df.json"), 0).
		Set("podman container inspect "+bookmarkDB+" --format json", fixture(t, "inspect.json"), 0)
	col := &podman.Collector{Run: f, Now: func() time.Time { return now }}
	snap, err := col.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	snap.Containers = append(snap.Containers, podman.Container{
		ID: "ffff00000000aaaa", Name: "backup-job", Image: "localhost/backup:latest",
		State: "exited", Status: "Exited (2) 3 hours ago", ExitCode: 2,
		Exited: now.Add(-3 * time.Hour),
	})
	th := ui.Dark()
	cfg := state.Defaults()
	c := &core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg, Run: f}
	core.Put(c.Store, podman.Key, snap, nil)
	return c
}

func newTab(c *core.Ctx) *Tab {
	tab := NewTab(c).(*Tab)
	tab.now = func() time.Time { return now }
	return tab
}

func key(s string) tea.KeyMsg {
	switch s {
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func checkSize(t *testing.T, out string, w, h int) {
	t.Helper()
	lines := strings.Split(out, "\n")
	if len(lines) != h {
		t.Fatalf("%dx%d: height %d", w, h, len(lines))
	}
	for i, l := range lines {
		if lw := ansi.StringWidth(l); lw != w {
			t.Fatalf("%dx%d: line %d width %d: %q", w, h, i, lw, ansi.Strip(l))
		}
	}
}

var sizes = [][2]int{{80, 24}, {120, 40}, {200, 60}, {60, 12}, {40, 10}, {40, 3}, {20, 1}, {10, 5}}

func TestViewExactSize(t *testing.T) {
	tab := newTab(testCtx(t))
	for _, sec := range []string{"c", "p", "i"} {
		tab.Update(key(sec))
		for _, sz := range sizes {
			checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
		}
	}
	th := ui.Dark()
	cfg := state.Defaults()
	empty := newTab(&core.Ctx{Store: core.NewStore(), Theme: &th, Config: &cfg})
	for _, sz := range sizes {
		checkSize(t, empty.View(sz[0], sz[1]), sz[0], sz[1])
	}
	if !strings.Contains(ansi.Strip(empty.View(80, 5)), "collecting") {
		t.Error("expected collecting placeholder")
	}
}

func TestContainersView(t *testing.T) {
	tab := newTab(testCtx(t))
	out := ansi.Strip(tab.View(160, 30))
	for _, want := range []string{
		"[c] Containers 11", "[p] Pods 4", "[i] Images 42", "2 infra hidden",
		"images 8.6 GiB", "reclaimable", "5 dangling",
		"backup-job", "exit 2", "bookmark-db", "systemd-bookmark", "mariadb:11", "healthy",
		"podmantui-ui-dev", "golang:1.25-alpine", "running",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "3c9328149aa9-infra") {
		t.Error("infra container should be hidden")
	}
	// Failed containers sort first.
	if tab.ctrs[0].Name != "backup-job" {
		t.Errorf("first row %q, want backup-job", tab.ctrs[0].Name)
	}
}

func TestPodsAndImages(t *testing.T) {
	tab := newTab(testCtx(t))
	tab.Update(key("p"))
	out := ansi.Strip(tab.View(140, 20))
	for _, want := range []string{"NAME", "RUNNING", "systemd-bookmark", "superset", "dev_pegxit"} {
		if !strings.Contains(out, want) {
			t.Errorf("pods: missing %q in:\n%s", want, out)
		}
	}
	tab.Update(key("i"))
	out = ansi.Strip(tab.View(140, 60))
	for _, want := range []string{"IMAGE", "SIZE", "<none> dangling", "mariadb:12.3"} {
		if !strings.Contains(out, want) {
			t.Errorf("images: missing %q in:\n%s", want, out)
		}
	}
}

func TestFilter(t *testing.T) {
	tab := newTab(testCtx(t))
	tab.View(120, 30)
	tab.Update(key("/"))
	if !tab.Capturing() {
		t.Fatal("filter should capture keys")
	}
	for _, r := range "bookmark" {
		tab.Update(key(string(r)))
	}
	if len(tab.ctrs) != 3 {
		t.Fatalf("filtered containers: %d", len(tab.ctrs))
	}
	tab.Update(key("enter"))
	if tab.Capturing() {
		t.Fatal("enter should stop capturing")
	}
	out := ansi.Strip(tab.View(120, 30))
	if !strings.Contains(out, "/ bookmark") || strings.Contains(out, "superset_app") {
		t.Errorf("filter not applied:\n%s", out)
	}
	if len(tab.pods) != 1 {
		t.Errorf("filtered pods: %d", len(tab.pods))
	}
	tab.Update(key("esc"))
	if len(tab.ctrs) != 11 || tab.filter.Value() != "" {
		t.Errorf("esc should clear: %d %q", len(tab.ctrs), tab.filter.Value())
	}
	// esc while typing clears too.
	tab.Update(key("/"))
	tab.Update(key("x"))
	tab.Update(key("esc"))
	if tab.Capturing() || tab.filter.Value() != "" {
		t.Error("esc while typing should clear and stop")
	}
}

func TestDetail(t *testing.T) {
	c := testCtx(t)
	tab := newTab(c)
	tab.View(120, 40)
	idx := -1
	for i, ct := range tab.ctrs {
		if ct.ID == bookmarkDB {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatal("bookmark-db not listed")
	}
	tab.tables[secContainers].Cursor = idx
	cmd := tab.Update(key("enter"))
	if cmd == nil || !tab.detail {
		t.Fatal("enter should open the detail pane and inspect")
	}
	if !strings.Contains(ansi.Strip(tab.View(120, 40)), "loading inspect data") {
		t.Error("expected loading line")
	}
	tab.Update(cmd())
	for _, sz := range sizes {
		checkSize(t, tab.View(sz[0], sz[1]), sz[0], sz[1])
	}
	out := ansi.Strip(tab.View(140, 40))
	for _, want := range []string{
		"bookmark-db", "d73b76c98376", "image", "mariadb:11", "command", "docker-entrypoint.sh",
		"mounts", "/var/lib/mysql", "created", "started", "ports", "labels", "esc closes",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("detail: missing %q in:\n%s", want, out)
		}
	}
	tab.Update(key("esc"))
	if tab.detail {
		t.Error("esc should close the detail pane")
	}
	// Detail is only for containers.
	tab.Update(key("i"))
	if cmd := tab.Update(key("enter")); cmd != nil || tab.detail {
		t.Error("enter on images should do nothing")
	}
}

func TestInspectError(t *testing.T) {
	c := testCtx(t)
	c.Run = execx.NewFake() // podman inspect unknown → not installed
	tab := newTab(c)
	tab.View(120, 30)
	cmd := tab.Update(key("enter"))
	if cmd == nil {
		t.Fatal("expected inspect cmd")
	}
	tab.Update(cmd())
	out := ansi.Strip(tab.View(120, 30))
	if !strings.Contains(out, "backup-job") || !strings.Contains(out, "exit") {
		t.Errorf("detail should still show ps data:\n%s", out)
	}
	if !strings.Contains(out, "not installed") {
		t.Errorf("expected inline inspect error:\n%s", out)
	}
}

func TestPartialErrors(t *testing.T) {
	c := testCtx(t)
	it, _ := core.Get[podman.Snapshot](c.Store, podman.Key)
	s := it.Value
	s.StatsErr = "podman stats: exit status 125"
	core.Put(c.Store, podman.Key, s, nil)
	tab := newTab(c)
	out := ansi.Strip(tab.View(120, 20))
	if !strings.Contains(out, "podman stats: exit status 125") {
		t.Errorf("expected stats error:\n%s", out)
	}
	checkSize(t, tab.View(120, 20), 120, 20)
}

func TestHelp(t *testing.T) {
	tab := newTab(testCtx(t))
	if tab.Title() != "Podman" || len(tab.Help()) == 0 || tab.Init() != nil {
		t.Error("title/help/init")
	}
}

func TestPodPortsShownOnce(t *testing.T) {
	tab := newTab(testCtx(t))
	out := ansi.Strip(tab.View(160, 40))
	var db, pegxit string
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.Contains(l, "bookmark-db"):
			db = l
		case strings.Contains(l, "dev_pegxit_mariadb"):
			pegxit = l
		}
	}
	if strings.Contains(db, "11650") || !strings.Contains(db, "pod") {
		t.Errorf("bookmark-db should show \"pod\", not the pod ports: %q", db)
	}
	// dev_pegxit has no infra container, so its members keep their ports.
	if !strings.Contains(pegxit, "38043") {
		t.Errorf("dev_pegxit_mariadb lost its ports: %q", pegxit)
	}
	tab.Update(key("p"))
	out = ansi.Strip(tab.View(160, 20))
	if !strings.Contains(out, "PORTS") || !strings.Contains(out, "11650") {
		t.Errorf("pods view should list the infra ports:\n%s", out)
	}
}
