//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/resources"
	"github.com/yldm-ai/kaji/packages/daemon/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// gcStartupDelay lets a daemon that just replaced another one settle first.
	gcStartupDelay = 5 * time.Minute
	// gcTick is how often the loop looks at the disk and the clock.
	gcTick = time.Minute
	// gcLowDiskRetry spaces the collections of a disk that stays low, since what one left behind the next one mostly leaves too.
	gcLowDiskRetry = 30 * time.Minute
)

var errGCRunning = errors.New("a garbage collection is already in progress")

// collector is the daemon's garbage collection (Daemon.StartGC). Its record is in gc.json of the home.
//
// Note: what may go, and what never does, is in .agents/notes/implemented/feature/2026-12-26-garbage-collection.md.
type collector struct {
	path string
	// stopped ends with the daemon, and a collection with it.
	stopped context.Context
	stop    context.CancelFunc

	mu      sync.Mutex
	running bool
	// started is when StartGC began, zero when nothing collects by itself.
	started time.Time
	record  gcRecord
}

type gcRecord struct {
	LastRunAt       *time.Time          `json:"lastRunAt,omitempty"`
	Errors          []string            `json:"errors,omitempty"`
	LastFreed       *protocol.GCSummary `json:"lastFreed,omitempty"`
	TotalFreedBytes int64               `json:"totalFreedBytes"`
	// Merged are the worktrees of merged pull requests that are still there, by workspace.
	Merged map[string]mergedKept `json:"merged,omitempty"`
}

func newCollector(home string) *collector {
	g := &collector{path: filepath.Join(home, "gc.json")}
	g.stopped, g.stop = context.WithCancel(context.Background())
	// Without a readable record the counts start again.
	if data, err := os.ReadFile(g.path); err == nil && json.Unmarshal(data, &g.record) != nil {
		g.record = gcRecord{}
	}
	return g
}

// lastFreed is the last collection that freed space, nil when there was none or the daemon has no collector.
func (g *collector) lastFreed() *protocol.GCSummary {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.record.LastFreed
}

func (d *Daemon) gcStatus() protocol.GCStatus {
	g := d.gc
	cfg := d.cfgMgr.Config().GC
	g.mu.Lock()
	defer g.mu.Unlock()
	st := protocol.GCStatus{Auto: cfg.Auto, Running: g.running, LastRunAt: g.record.LastRunAt, Errors: g.record.Errors, LastFreed: g.record.LastFreed, TotalFreedBytes: g.record.TotalFreedBytes}
	if cfg.Auto && !g.started.IsZero() {
		next := g.dueLocked(cfg).UTC()
		st.NextRunAt = &next
	}
	for _, k := range g.record.Merged {
		st.MergedKept = append(st.MergedKept, k.GCKept)
	}
	slices.SortFunc(st.MergedKept, func(a, b protocol.GCKept) int { return cmp.Compare(a.Path, b.Path) })
	return st
}

// StartGC collects by itself until ctx or the daemon ends: every gc.interval_hours, and at once when a disk has less than gc.low_disk_gb left. The process that serves a home calls it; a daemon that is only started, as in tests, leaves the caches of the computer alone.
func (d *Daemon) StartGC(ctx context.Context) {
	started := time.Now()
	d.gc.mu.Lock()
	d.gc.started = started
	d.gc.mu.Unlock()
	go func() {
		var lastLow, lastMerged time.Time
		tick := time.NewTicker(gcTick)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-d.gc.stopped.Done():
				return
			case <-tick.C:
			}
			now, cfg := time.Now(), d.cfgMgr.Config().GC
			if now.Sub(started) < gcStartupDelay {
				continue
			}
			if now.Sub(lastMerged) >= mergedRetry {
				lastMerged = now
				d.retryMergedWorktrees(ctx)
			}
			if !cfg.Auto {
				continue
			}
			trigger := ""
			switch {
			case now.Sub(lastLow) >= gcLowDiskRetry && d.gcDiskLow(cfg):
				trigger, lastLow = protocol.GCTriggerLowDisk, now
			case !now.Before(d.gc.due(cfg)):
				trigger = protocol.GCTriggerScheduled
			default:
				continue
			}
			if _, err := d.collectGarbage(ctx, trigger, false); err != nil && ctx.Err() == nil && !errors.Is(err, errGCRunning) {
				d.logger().Warn("garbage collection", "trigger", trigger, "err", err)
			}
		}
	}()
}

// due is when the next scheduled collection is: an interval after the last one, also when the daemon restarted since.
func (g *collector) due(cfg protocol.GCConfig) time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.dueLocked(cfg)
}

func (g *collector) dueLocked(cfg protocol.GCConfig) time.Time {
	next, interval := g.started.Add(gcStartupDelay), time.Duration(cfg.IntervalHours)*time.Hour
	if last := g.record.LastRunAt; last != nil && last.Add(interval).After(next) && !last.After(time.Now()) {
		next = last.Add(interval)
	}
	return next
}

func (d *Daemon) gcDiskFree(dir string) (uint64, bool) {
	if d.opts.GCDiskFree != nil {
		return d.opts.GCDiskFree(dir), true
	}
	free, _, err := resources.DiskUsage(dir)
	return free, err == nil
}

func (d *Daemon) gcBuildCaches(ctx context.Context) []string {
	if d.opts.GCBuildCaches != nil {
		return d.opts.GCBuildCaches
	}
	return buildCaches(ctx)
}

// gcDiskLow reports whether a disk with the home, the workspaces or the caches of this user is short of space. It is asked every minute, so it does not start Go to find a cache elsewhere.
func (d *Daemon) gcDiskLow(cfg protocol.GCConfig) bool {
	if cfg.LowDiskGB == 0 {
		return false
	}
	dirs := append([]string{d.cfgMgr.HomeDir()}, d.resourceWorkspaceDirs()...)
	if cache, err := os.UserCacheDir(); err == nil {
		dirs = append(dirs, cache)
	}
	for _, dir := range dirs {
		if free, ok := d.gcDiskFree(dir); ok && free < uint64(cfg.LowDiskGB)<<30 {
			return true
		}
	}
	return false
}

// collectGarbage removes what nothing needs any more, or with dryRun only finds it. Each kind is collected on its own, so what fails for one is reported and the others go on.
func (d *Daemon) collectGarbage(ctx context.Context, trigger string, dryRun bool) (protocol.GCReport, error) {
	g := d.gc
	g.mu.Lock()
	if g.running {
		g.mu.Unlock()
		return protocol.GCReport{}, errGCRunning
	}
	g.running = true
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.running = false
		g.mu.Unlock()
	}()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(g.stopped, cancel)()

	cfg, home := d.cfgMgr.Config().GC, d.cfgMgr.HomeDir()
	rep := protocol.GCReport{Trigger: trigger, DryRun: dryRun, StartedAt: time.Now().UTC(), Items: []protocol.GCItem{}}
	rep.DiskFreeBefore, _ = d.gcDiskFree(home)
	add := func(items []protocol.GCItem, err error) {
		rep.Items = append(rep.Items, items...)
		for _, it := range items {
			rep.FreedBytes += it.Bytes
		}
		if err != nil {
			rep.Errors = append(rep.Errors, err.Error())
		}
	}
	add(collectFiles(ctx, home, cfg, dryRun))
	if ctx.Err() == nil {
		items, kept, err := d.collectWorktrees(ctx, cfg.ArchivedWorktreeDays, dryRun)
		rep.Kept = kept
		add(items, err)
	}
	// The caches come last: on a low disk they only give what the rest did not.
	if cfg.BuildCacheMaxGB > 0 {
		for _, dir := range d.gcBuildCaches(ctx) {
			if ctx.Err() != nil {
				break
			}
			var short int64
			if free, ok := d.gcDiskFree(dir); ok && cfg.LowDiskGB > 0 && free < uint64(cfg.LowDiskGB)<<30 {
				// Half as much again, so that the disk is not low again at once.
				short = int64(cfg.LowDiskGB)<<30*3/2 - int64(free)
				if dryRun {
					short -= rep.FreedBytes
				}
			}
			add(collectCache(ctx, dir, int64(cfg.BuildCacheMaxGB*(1<<30)), short, dryRun))
		}
	}
	rep.DiskFree, _ = d.gcDiskFree(home)
	rep.FinishedAt = time.Now().UTC()
	if err := ctx.Err(); err != nil {
		rep.Errors = append(rep.Errors, "stopped before it was done")
	}
	if !dryRun {
		d.gcDone(rep)
	}
	return rep, nil
}

func (g *collector) saveLocked() error {
	data, err := json.Marshal(g.record)
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(g.path, data, 0o600)
}

// gcDone records a collection, logs it and reports freed space as an event.
func (d *Daemon) gcDone(rep protocol.GCReport) {
	g := d.gc
	g.mu.Lock()
	g.record.LastRunAt, g.record.Errors = &rep.FinishedAt, rep.Errors
	var freed *protocol.GCSummary
	if rep.FreedBytes > 0 {
		sum := rep.Summary()
		freed = &sum
		g.record.LastFreed = freed
		g.record.TotalFreedBytes += rep.FreedBytes
	}
	err := g.saveLocked()
	g.mu.Unlock()
	if err != nil {
		d.logger().Warn("remember the garbage collection", "err", err)
	}
	for _, it := range rep.Items {
		d.logger().Info("garbage collected", "kind", it.Kind, "path", it.Path, "bytes", it.Bytes)
	}
	d.logger().Info("garbage collection done", "trigger", rep.Trigger, "items", len(rep.Items), "freed", rep.FreedBytes, "diskFree", rep.DiskFree, "errors", rep.Errors)
	if freed != nil {
		d.eventHooks.publish(protocol.HookEvent{Type: protocol.HookHostGC, GC: freed})
	}
}

// collectWorktrees removes the worktrees of merged pull requests and of workspaces that were archived days ago, 0 for none, by the rules of workspace cleanup: uncommitted and unpushed work, local files, running sessions and pinned workspaces keep theirs, and so do projects with cleanup switched off.
func (d *Daemon) collectWorktrees(ctx context.Context, days int, dryRun bool) (items []protocol.GCItem, kept []protocol.GCKept, err error) {
	mode := cleanupMode{gc: true, archivedDays: days}
	if !dryRun {
		run, err := d.cleanUpWorkspaces(ctx, protocol.CleanupTriggerGC, nil, mode)
		var errs []error
		if err != nil {
			errs = append(errs, err)
		}
		for _, row := range run.Rows {
			switch row.Outcome {
			case protocol.CleanupRemoved:
				items = append(items, protocol.GCItem{Kind: protocol.GCWorktree, Path: row.Path, Bytes: row.SizeBytes, WorkspaceID: row.WorkspaceID, Title: row.Title})
			case protocol.CleanupKept:
				kept = append(kept, protocol.GCKept{Path: row.Path, WorkspaceID: row.WorkspaceID, Title: row.Title, Keep: row.Keep, DaysLeft: row.DaysLeft, PullRequest: row.PullRequest})
			case protocol.CleanupFailed:
				errs = append(errs, errors.New(row.Title+": "+row.Error))
			}
		}
		return items, kept, errors.Join(errs...)
	}
	cc, err := d.loadCleanupContext()
	if err != nil {
		return nil, nil, err
	}
	targets, err := d.gcTargets()
	merged := d.newMergedReader()
	if err != nil {
		return nil, nil, err
	}
	for _, ws := range targets {
		if ctx.Err() != nil {
			break
		}
		ws = merged.read(ctx, ws, false)
		_, v, _ := d.evaluateWorkspace(ctx, cc, ws, mode, time.Now().UTC())
		if v.action != protocol.CleanupDelete {
			if !cleanupUnwatched(v.keep) {
				k := protocol.GCKept{Path: ws.Cwd, WorkspaceID: ws.ID, Title: ws.Title, Keep: v.keep, DaysLeft: v.daysLeft}
				if v.reason == protocol.CleanupReasonMerged {
					k.PullRequest = cleanupStoredPR(ws).URL
				}
				kept = append(kept, k)
			}
			continue
		}
		size := worktree.MeasureSpace(ctx, ws.Cwd, cleanupSizeBudget).TotalBytes
		items = append(items, protocol.GCItem{Kind: protocol.GCWorktree, Path: ws.Cwd, Bytes: size, WorkspaceID: ws.ID, Title: ws.Title})
	}
	return items, kept, nil
}

// gcTargets lists the workspaces with a worktree on the disk that are archived or under the merged rule.
func (d *Daemon) gcTargets() ([]protocol.Workspace, error) {
	targets, err := d.cleanupTargets("")
	return slices.DeleteFunc(targets, func(ws protocol.Workspace) bool { return !ws.Archived && !d.workspaceMergedRuleOn(ws) }), err
}

// handleGCRPC serves gc.run.
func (d *Daemon) handleGCRPC(client *wsClient, sm protocol.SessionMessage) bool {
	if sm.Type != protocol.MsgGCRunReq {
		return false
	}
	var req protocol.GCRunRequest
	var rep protocol.GCReport
	// A request that cannot be read must not become one that deletes.
	err := json.Unmarshal(sm.Data, &req)
	if err == nil {
		// Not the client's context: a collection that began goes on when the client leaves.
		rep, err = d.collectGarbage(context.Background(), protocol.GCTriggerManual, req.DryRun)
	}
	d.sendSessionReply(client, protocol.MsgGCRunResp, sm.RequestID, rep, err)
	return true
}
