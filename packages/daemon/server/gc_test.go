//go:build !js

package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// gcBench is a daemon whose temporary directory, build cache and disk belong to the test.
type gcBench struct {
	d     *Daemon
	cl    *client.Client
	ctx   context.Context
	tmp   string
	cache string
	free  uint64
}

func newGCBench(t *testing.T) *gcBench {
	t.Helper()
	b := &gcBench{tmp: t.TempDir(), cache: t.TempDir(), free: 100 << 30}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", GCBuildCaches: []string{b.cache}, GCDiskFree: func(string) uint64 { return b.free }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	b.d, b.ctx = d, ctx
	b.cl = client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := b.cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.cl.Close() })
	// Only the collection looks here; the daemon has its own files elsewhere.
	t.Setenv("TMPDIR", b.tmp)
	t.Setenv("TMP", b.tmp)
	t.Setenv("GOTMPDIR", "")
	return b
}

// file writes a file that was last used hours ago.
func (b *gcBench) file(t *testing.T, path string, size, hours int) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o700); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Duration(hours) * time.Hour)
	for _, p := range []string{path, filepath.Dir(path)} {
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func (b *gcBench) cacheEntry(t *testing.T, n, size, hours int) string {
	hash := fmt.Sprintf("%02x%062x", n, n)
	return b.file(t, filepath.Join(b.cache, hash[:2], hash+"-d"), size, hours)
}

func (b *gcBench) configure(t *testing.T, fn func(*protocol.GCConfig)) {
	t.Helper()
	if _, err := b.d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { fn(&c.GC) }); err != nil {
		t.Fatal(err)
	}
}

func gcPaths(items []protocol.GCItem) map[protocol.GCKind][]string {
	out := map[protocol.GCKind][]string{}
	for _, it := range items {
		out[it.Kind] = append(out[it.Kind], it.Path)
	}
	return out
}

func TestGarbageCollection(t *testing.T) {
	repo := seedCheckoutRepo(t)
	writeFile(t, repo, ".gitignore", ".env\n")
	gitCmd(t, repo, "add", ".gitignore")
	gitCmd(t, repo, "commit", "-m", "chore: ignore env")
	b := newGCBench(t)
	d, cl, ctx := b.d, b.cl, b.ctx

	create := func(branch string) protocol.Workspace {
		t.Helper()
		resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: branch, CreateWorktree: true, BranchName: branch, BaseBranch: "main"})
		if err != nil {
			t.Fatal(err)
		}
		waitSetupDone(t, d, resp.Workspace.ID)
		return resp.Workspace
	}
	archive := func(ws protocol.Workspace, days int) {
		t.Helper()
		if _, err := cl.ArchiveWorkspace(ctx, ws.ID, false, false); err != nil {
			t.Fatal(err)
		}
		ws = backdateWorkspace(t, d, ws.ID, days)
		at := ws.CreatedAt
		ws.ArchivedAt = &at
		if _, err := d.store.SaveWorkspace(ws); err != nil {
			t.Fatal(err)
		}
	}
	done, dirty, unpushed, local, recent, active := create("feat/done"), create("feat/dirty"), create("feat/unpushed"), create("feat/local"), create("feat/recent"), create("feat/active")
	writeFile(t, dirty.Cwd, "app.txt", "half done\n")
	writeFile(t, unpushed.Cwd, "new.txt", "work\n")
	gitCmd(t, unpushed.Cwd, "add", ".")
	gitCmd(t, unpushed.Cwd, "commit", "-m", "feat: only here")
	writeFile(t, local.Cwd, ".env", "TOKEN=1\n")
	for _, ws := range []protocol.Workspace{done, dirty, unpushed, local} {
		archive(ws, 8)
	}
	archive(recent, 2)
	backdateWorkspace(t, d, active.ID, 100)

	builds := filepath.Join(d.cfgMgr.HomeDir(), "daemon-builds")
	b.file(t, filepath.Join(builds, "versions", "newest", "kaji-cli"), 3000, 5)
	b.file(t, filepath.Join(builds, "versions", "previous", "kaji-cli"), 3000, 7)
	oldBuild := filepath.Dir(b.file(t, filepath.Join(builds, "versions", "old", "kaji-cli"), 3000, 10))
	oldDownload := filepath.Dir(b.file(t, filepath.Join(builds, "downloads", "v0.0.0.1", "kaji-cli"), 3000, 10))
	oldTemp := filepath.Dir(b.file(t, filepath.Join(b.tmp, "go-build123", "x"), 3000, 48))
	oldEntry, newEntry := b.cacheEntry(t, 1, 4096, 100), b.cacheEntry(t, 2, 4096, 1)
	b.configure(t, func(c *protocol.GCConfig) { c.BuildCacheMaxGB = 4096.0 / (1 << 30) })

	want := map[protocol.GCKind][]string{
		protocol.GCDaemonBuild: {oldBuild}, protocol.GCDownload: {oldDownload}, protocol.GCTemp: {oldTemp},
		protocol.GCWorktree: {done.Cwd}, protocol.GCBuildCache: {b.cache},
	}
	check := func(rep protocol.GCReport) {
		t.Helper()
		got := gcPaths(rep.Items)
		for _, kind := range protocol.GCKinds {
			if !slices.Equal(got[kind], want[kind]) {
				t.Errorf("%s: %v, want %v", kind, got[kind], want[kind])
			}
		}
		kept := map[string]protocol.WorkspaceCleanupKeepCause{}
		for _, k := range rep.Kept {
			kept[k.WorkspaceID] = k.Keep
		}
		wantKept := map[string]protocol.WorkspaceCleanupKeepCause{dirty.ID: protocol.KeepUncommitted, unpushed.ID: protocol.KeepUnpushed, local.ID: protocol.KeepLocalFiles, recent.ID: protocol.KeepWaiting}
		for id, cause := range wantKept {
			if kept[id] != cause {
				t.Errorf("%s was kept because of %q, want %q", id, kept[id], cause)
			}
		}
		if len(kept) != len(wantKept) || len(rep.Errors) > 0 || rep.FreedBytes < 4*3000 {
			t.Errorf("report = %+v", rep)
		}
	}

	plan, err := cl.CollectGarbage(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	check(plan)
	for _, paths := range want {
		if _, err := os.Stat(paths[0]); err != nil {
			t.Fatalf("a dry run removed %s", paths[0])
		}
	}
	if st := d.gcStatus(); st.LastRunAt != nil || !st.Auto {
		t.Fatalf("status after a dry run = %+v", st)
	}

	rep, err := cl.CollectGarbage(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	check(rep)
	for _, path := range []string{oldBuild, oldDownload, oldTemp, done.Cwd, oldEntry} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", path, err)
		}
	}
	for _, path := range []string{newEntry, filepath.Join(dirty.Cwd, "app.txt"), unpushed.Cwd, filepath.Join(local.Cwd, ".env"), recent.Cwd, active.Cwd} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s is gone", path)
		}
	}

	// The status, the control center and a new daemon on the same home know of it.
	raw, err := cl.DaemonStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := raw["gc"].(map[string]any); st == nil || st["totalFreedBytes"] != float64(rep.FreedBytes) {
		t.Fatalf("daemon status = %v", raw["gc"])
	}
	if host := d.control.status(ctx).Hosts[0]; host.GC == nil || host.GC.FreedBytes != rep.FreedBytes || host.GC.Freed[protocol.GCWorktree] == 0 {
		t.Fatalf("control status = %+v", host.GC)
	}
	if last := newCollector(d.cfgMgr.HomeDir()).lastFreed(); last == nil || last.FreedBytes != rep.FreedBytes {
		t.Fatalf("after a restart: %+v", last)
	}

	// A collection that finds nothing keeps what is known of the last one.
	if rep, err = cl.CollectGarbage(ctx, false); err != nil || rep.FreedBytes != 0 {
		t.Fatalf("second collection = %+v, %v", rep, err)
	}
	if st := d.gcStatus(); st.LastFreed == nil || st.LastRunAt.Before(st.LastFreed.At) {
		t.Fatalf("status = %+v", st)
	}
}

func TestGarbageCollectionOnALowDisk(t *testing.T) {
	b := newGCBench(t)
	entries := []string{b.cacheEntry(t, 1, 4096, 300), b.cacheEntry(t, 2, 4096, 200), b.cacheEntry(t, 3, 4096, 100)}
	cfg := b.d.cfgMgr.Config().GC
	if b.d.gcDiskLow(cfg) {
		t.Fatal("100 GB are not low")
	}
	b.free = 20 << 30
	if rep, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerScheduled, false); err != nil || len(rep.Items) != 0 {
		t.Fatalf("a small cache on a disk with space: %+v, %v", rep, err)
	}
	// Two blocks short of half as much again as the threshold.
	b.configure(t, func(c *protocol.GCConfig) { c.LowDiskGB = 21 })
	cfg = b.d.cfgMgr.Config().GC
	if !b.d.gcDiskLow(cfg) {
		t.Fatal("20 GB of 21 are low")
	}
	b.configure(t, func(c *protocol.GCConfig) { c.BuildCacheMaxGB = 0 })
	if rep, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerLowDisk, true); err != nil || len(rep.Items) != 0 {
		t.Fatalf("caches are to be left alone: %+v, %v", rep, err)
	}
	b.configure(t, func(c *protocol.GCConfig) { c.BuildCacheMaxGB = 20 })
	rep, err := b.d.collectGarbage(b.ctx, protocol.GCTriggerLowDisk, false)
	if err != nil || rep.Trigger != protocol.GCTriggerLowDisk || len(rep.Items) != 1 || rep.Items[0].Files != len(entries) {
		t.Fatalf("report = %+v, %v", rep, err)
	}
	b.configure(t, func(c *protocol.GCConfig) { c.LowDiskGB = 0 })
	if b.d.gcDiskLow(b.d.cfgMgr.Config().GC) {
		t.Fatal("0 switches the check off")
	}
}

func TestGarbageCollectionSettings(t *testing.T) {
	b := newGCBench(t)
	if got := b.d.cfgMgr.Config().GC; got != protocol.DefaultGCConfig() {
		t.Fatalf("defaults = %+v", got)
	}
	// A setting that is changed alone leaves the others at their defaults.
	if _, err := b.d.cfgMgr.SetConfigValue("gc.archived_worktree_days", 3); err != nil {
		t.Fatal(err)
	}
	want := protocol.DefaultGCConfig()
	want.ArchivedWorktreeDays = 3
	// A client saves the settings it sees, which these are not among.
	cfg, err := b.cl.GetDaemonConfig(b.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.cl.SetDaemonConfig(b.ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if got := b.d.cfgMgr.Config().GC; got != want {
		t.Fatalf("settings = %+v, want %+v", got, want)
	}
	for key, bad := range map[string]any{"interval_hours": 0, "low_disk_gb": -1, "archived_worktree_days": -1, "build_cache_max_gb": -0.5, "temp_hours": -1} {
		if _, err := b.d.cfgMgr.SetConfigValue("gc."+key, bad); err == nil || !strings.Contains(err.Error(), "gc."+key) {
			t.Errorf("gc.%s = %v: %v", key, bad, err)
		}
	}
}

// The schedule goes on after a restart instead of starting over.
func TestGarbageCollectionSchedule(t *testing.T) {
	g := newCollector(t.TempDir())
	start, cfg := time.Now(), protocol.GCConfig{IntervalHours: 6}
	g.started = start
	if got := g.due(cfg); !got.Equal(start.Add(gcStartupDelay)) {
		t.Fatalf("first = %v", got.Sub(start))
	}
	last := start.Add(-time.Hour)
	g.record.LastRunAt = &last
	if got := g.due(cfg); !got.Equal(start.Add(5 * time.Hour)) {
		t.Fatalf("an hour after the last one = %v", got.Sub(start))
	}
	// A changed interval counts at once.
	if got := g.due(protocol.GCConfig{IntervalHours: 12}); !got.Equal(start.Add(11 * time.Hour)) {
		t.Fatalf("with a longer interval = %v", got.Sub(start))
	}
	last = start.Add(-100 * time.Hour)
	if got := g.due(cfg); !got.Equal(start.Add(gcStartupDelay)) {
		t.Fatalf("overdue = %v", got.Sub(start))
	}
}

func TestControlCenterReportsGarbageCollection(t *testing.T) {
	b := newFilterBench(t, "[host.gc]")
	b.host(protocol.HookEvent{Type: protocol.HookHostGC})
	b.host(protocol.HookEvent{Type: protocol.HookHostGC, GC: &protocol.GCSummary{FreedBytes: 7}})
	select {
	case ev := <-b.got:
		if ev.Type != protocol.HookHostGC || ev.GC == nil || ev.GC.FreedBytes != 7 || ev.HostName != "alpha" {
			t.Fatalf("event = %+v", ev)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no event")
	}
	if b.h.gc == nil || b.h.gc.FreedBytes != 7 {
		t.Fatalf("host = %+v", b.h.gc)
	}
}
