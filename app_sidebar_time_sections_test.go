package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/pkg/daemon/server"
	"github.com/yldm/kaji/pkg/daemon/store"
	"github.com/yldm/kaji/pkg/protocol"
)

// seedSidebarHistory stores four projects and 40 workspaces last active over three months in a fresh daemon home: Checkout with more recent work than its project cap shows, Search and Docs with older work, and Billing with none. It returns the projects by name and the oldest month bucket.
func seedSidebarHistory(t *testing.T, home string) (map[string]protocol.Project, string) {
	t.Helper()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "sidebar-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	projects := map[string]protocol.Project{}
	for _, name := range []string{"Checkout", "Search", "Docs", "Billing"} {
		dir := filepath.Join(root, strings.ToLower(name))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p, err := st.SaveProject(protocol.Project{ID: "proj-" + strings.ToLower(name), Name: name, Path: dir})
		if err != nil {
			t.Fatal(err)
		}
		projects[name] = p
	}

	now := time.Now()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	// Ages: "now" rows are seconds old, the rest hours before a midnight some days back.
	type seed struct {
		project, title string
		daysAgo        int
		parent         string
		auto           bool
	}
	seeds := []seed{
		{"Checkout", "Retry failed payments", -1, "", false},
		{"Checkout", "Payment retry: backoff worker", -1, "Retry failed payments", true},
		{"Checkout", "Coupon stacking rules", -1, "", false},
		{"Checkout", "Cart badge count", -1, "", true},
		{"Search", "Typo tolerance", -1, "", false},
		{"Docs", "API reference refresh", -1, "", false},
		{"Checkout", "Tax rounding", 0, "", false},
		{"Checkout", "Guest checkout copy", 0, "", false},
		{"Search", "Synonym dictionary", 0, "", false},
		{"Docs", "Quickstart screenshots", 0, "", false},
		{"Checkout", "Address autocomplete", 3, "", false},
		{"Checkout", "Saved cards list", 4, "", false},
		{"Search", "Facet counts", 2, "", false},
		{"Search", "Index warmup", 5, "", false},
		{"Docs", "Changelog for 2.4", 3, "", false},
		{"Docs", "Migration guide", 6, "", false},
		{"Checkout", "Shipping estimates", 12, "", false},
		{"Search", "Ranking experiment", 10, "", false},
		{"Search", "Query logging", 18, "", false},
		{"Docs", "Style guide", 14, "", false},
		{"Docs", "Glossary", 22, "", false},
		{"Docs", "Broken link sweep", 26, "", false},
		{"Checkout", "Refund flow", 27, "", false},
		{"Search", "Autocomplete latency", 28, "", false},
	}
	for i := range 16 {
		project := []string{"Search", "Docs", "Checkout", "Search"}[i%4]
		seeds = append(seeds, seed{project, fmt.Sprintf("Archive cleanup %02d", i+1), 35 + i*4, "", false})
	}
	ids := map[string]string{}
	var oldest time.Time
	for i, sd := range seeds {
		p := projects[sd.project]
		w := protocol.Workspace{ID: fmt.Sprintf("ws-hist-%02d", i), ProjectID: p.ID, Title: sd.title, TitleSource: protocol.TitleSourceUser, Cwd: p.Path, Kind: protocol.WorkspaceKindDirectory, ParentWorkspaceID: ids[sd.parent]}
		if sd.auto {
			w.TitleSource = protocol.TitleSourceAuto
		}
		if _, err := st.SaveWorkspace(w); err != nil {
			t.Fatal(err)
		}
		ids[sd.title] = w.ID
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// The store stamps every save with the current time, so the ages are written into the stored rows afterwards.
	db, err := sql.Open("sqlite", filepath.Join(home, "kaji.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i, sd := range seeds {
		at := now.Add(-time.Duration(i) * time.Second)
		if sd.daysAgo >= 0 {
			at = midnight.AddDate(0, 0, -sd.daysAgo).Add(-time.Duration(2+i%5) * time.Hour)
		}
		if at.Before(oldest) || oldest.IsZero() {
			oldest = at
		}
		stamp := at.UTC().Format(time.RFC3339Nano)
		if _, err := db.Exec(`UPDATE workspaces SET data = json_set(data, '$.updatedAt', ?, '$.createdAt', ?) WHERE id = ?`, stamp, stamp, fmt.Sprintf("ws-hist-%02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	return projects, state.SidebarTimeBucket(oldest, now)
}

// TestKajiSidebarTimeSections drives the long sidebar: time sections in the ungrouped list, the scrubber jumping to a bucket, PageDown between buckets, then the project grouping's capped sections with Show all, the folded empty project and the quick filters.
func TestKajiSidebarTimeSections(t *testing.T) {
	home := t.TempDir()
	projects, oldest := seedSidebarHistory(t, home)
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), englishStorage(nil))

	// The ungrouped list sorts rows into Today, Yesterday, Previous 7 Days, Previous 30 Days and one section per older month.
	for _, key := range []string{"time:today", "time:yesterday", "time:week", "time:month", "time:" + oldest} {
		app.WaitFor("id:sidebar-section-"+key, 10*time.Second)
	}
	if got := app.Find("id:sidebar-section-time:week").Props.Label; got != "Previous 7 Days" {
		t.Fatalf("week header %q", got)
	}
	app.Settle()
	app.Screenshot("sidebar-time-01-sections")

	// Choosing the oldest tick on the scrubber scrolls the list to that month's header.
	list := "id:sidebar-workspace-list"
	app.WaitFor("id:sidebar-scrubber", 5*time.Second)
	if app.Find(list).Offset.Y != 0 {
		t.Fatalf("list starts scrolled to %v", app.Find(list).Offset.Y)
	}
	app.Press("id:sidebar-scrubber-tick-" + oldest)
	headerNearTop := func(key string) bool {
		h, l := app.Find("id:sidebar-section-"+key).Bounds(), app.Find(list).Bounds()
		return h.Origin.Y >= l.Origin.Y-1 && h.Origin.Y < l.Origin.Y+40
	}
	// The last month sits at the end of the list, which scrolls only as far as its content goes.
	headerInView := func(key string) bool {
		h, l := app.Find("id:sidebar-section-"+key).Bounds(), app.Find(list).Bounds()
		return h.Origin.Y >= l.Origin.Y-1 && h.Origin.Y+h.Size.Height <= l.Origin.Y+l.Size.Height
	}
	if headerInView("time:" + oldest) {
		t.Fatal("the oldest month is in view before scrolling; the fixture is too short")
	}
	app.WaitUntil(5*time.Second, func() bool { return app.Find(list).Offset.Y > 0 && headerInView("time:"+oldest) })
	app.Settle()
	app.Screenshot("sidebar-time-02-scrubber-jump")

	// Back at the top, PageDown from a row moves from bucket header to bucket header.
	app.Press("id:sidebar-scrubber-tick-today")
	app.WaitUntil(5*time.Second, func() bool { return app.Find(list).Offset.Y < 8 })
	app.Focus("id:ws-row-ws-hist-00")
	app.Key("pagedown")
	app.WaitUntil(5*time.Second, func() bool { return headerNearTop("time:yesterday") })
	app.Key("pagedown")
	app.WaitUntil(5*time.Second, func() bool { return headerNearTop("time:week") })
	app.Key("pageup")
	app.WaitUntil(5*time.Second, func() bool { return headerNearTop("time:yesterday") })

	// The scrubber's popover lists a bucket's projects with their counts. Under -target macos a synthesized hover does not open hover cards inside the rail's buttons, so only headless runs check it.
	if nsgotest.Target() == "" {
		app.Hover("id:sidebar-scrubber-tick-today")
		app.WaitFor("id:sidebar-scrubber-project-today-"+projects["Checkout"].ID, 3*time.Second)
		app.HoverOut()
	}

	// Grouped by project, Checkout shows its five most recent top-level workspaces, the nested worker under its lead, then Show all.
	app.Press("id:btn-sidebar-group")
	app.Press("id:sidebar-group-project")
	checkout := "project:" + projects["Checkout"].ID
	more := app.WaitFor("id:sidebar-more-"+checkout, 5*time.Second)
	if got := more.Props.Label; got != "Show all · 8 more" {
		t.Fatalf("show all row %q", got)
	}
	app.WaitFor("id:sidebar-bucket-"+state.SidebarBucketAnchor(checkout, "time:today"), 3*time.Second)
	if app.Exists("id:ws-row-ws-hist-11") {
		t.Fatal("a row past Checkout's cap is shown")
	}
	app.WaitFor("id:sidebar-section-empty-projects", 3*time.Second)
	if got := app.Find("id:sidebar-section-empty-projects").Props.Label; got != "1 empty project" {
		t.Fatalf("empty projects row %q", got)
	}
	app.Press("id:sidebar-scrubber-tick-today")
	app.Settle()
	app.Screenshot("sidebar-time-03-project-cap")

	app.Press("id:sidebar-more-" + checkout)
	app.WaitFor("id:ws-row-ws-hist-11", 3*time.Second)
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:sidebar-more-"+checkout).Props.Label == "Show less" })
	app.Press("id:sidebar-more-" + checkout)
	app.WaitForGone("id:ws-row-ws-hist-11", 3*time.Second)

	// The empty project unfolds to its name, ready to start a workspace there.
	app.Press("id:sidebar-section-empty-projects")
	app.WaitFor("id:sidebar-empty-project-"+projects["Billing"].ID, 3*time.Second)

	// Not renamed keeps only the workspaces whose titles Kaji chose; the worker, its lead filtered out, shows at the top level.
	app.Press("id:sidebar-quick-filter-not-renamed")
	app.WaitForGone("id:ws-row-ws-hist-00", 3*time.Second)
	app.WaitFor("id:ws-row-ws-hist-01", 3*time.Second)
	app.WaitFor("id:ws-row-ws-hist-03", 3*time.Second)
	app.Settle()
	app.Screenshot("sidebar-time-04-quick-filter")
	app.Press("id:sidebar-quick-filter-not-renamed")
	app.WaitFor("id:ws-row-ws-hist-00", 3*time.Second)
}
