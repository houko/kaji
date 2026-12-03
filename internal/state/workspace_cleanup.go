package state

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// FleetViewCleanup is the Fleet screen's cleanup tab (FleetViewMode).
const FleetViewCleanup = "cleanup"

// Cleanup facet chips (Orca workspace cleanup facets).
const (
	CleanupFacetMerged   = "merged"
	CleanupFacetInactive = "inactive"
	CleanupFacetDirty    = "dirty"
	CleanupFacetLarge    = "large"
)

// Cleanup table sort orders.
const (
	CleanupSortVerdict  = "verdict"
	CleanupSortSize     = "size"
	CleanupSortActivity = "activity"
	CleanupSortName     = "name"
)

const (
	// cleanupLargeBytes is the size the large facet starts at.
	cleanupLargeBytes = 1 << 30
	// cleanupInactiveAge is how long without activity the inactive facet starts at, whether or not an inactivity rule is on.
	cleanupInactiveAge = 7 * 24 * time.Hour
	// cleanupRunTimeout bounds a cleanup run, which tears down and removes worktrees one after another.
	cleanupRunTimeout = 15 * time.Minute
)

// CleanupScan is the progress of a disk usage scan.
type CleanupScan struct {
	Running bool
	Done    int
	Total   int
}

// WorkspaceCleanupState backs the Fleet screen's cleanup tab: the daemon's preview, measured sizes, facet filters, sort, selection, the last run's per-row outcomes and the branches git kept.
type WorkspaceCleanupState struct {
	app *AppState

	Preview  *core.Signal[*protocol.WorkspaceCleanupPreview]
	Loading  *core.Signal[bool]
	Err      *core.Signal[string]
	Report   *core.Signal[*protocol.WorkspaceCleanupReport]
	Space    *core.Signal[map[string]protocol.WorkspaceSpaceUsage]
	Scan     *core.Signal[CleanupScan]
	Facets   *core.Signal[[]string]
	Sort     *core.Signal[string]
	Selected *core.Signal[[]string]
	Running  *core.Signal[bool]
	// Outcomes holds the last run's row per workspace it failed or kept, for the per-row failure and retry.
	Outcomes *core.Signal[map[string]protocol.WorkspaceCleanupRunRow]
	// KeptBranches are branches git refused to delete with `git branch -d`; KeptBranchesOpen shows their review dialog and BranchPicks the ones chosen for force deletion.
	KeptBranches     *core.Signal[[]protocol.WorkspaceCleanupRunRow]
	KeptBranchesOpen *core.Signal[bool]
	BranchPicks      *core.Signal[[]string]
}

func newWorkspaceCleanupState(cx *core.Scope, app *AppState) *WorkspaceCleanupState {
	return &WorkspaceCleanupState{
		app:              app,
		Preview:          core.NewSignal(cx, (*protocol.WorkspaceCleanupPreview)(nil)),
		Loading:          core.NewSignal(cx, false),
		Err:              core.NewSignal(cx, ""),
		Report:           core.NewSignal(cx, (*protocol.WorkspaceCleanupReport)(nil)),
		Space:            core.NewSignalFunc(cx, map[string]protocol.WorkspaceSpaceUsage(nil), nil),
		Scan:             core.NewSignal(cx, CleanupScan{}),
		Facets:           core.NewSignalFunc(cx, []string(nil), nil),
		Sort:             core.NewSignal(cx, CleanupSortVerdict),
		Selected:         core.NewSignalFunc(cx, []string(nil), nil),
		Running:          core.NewSignal(cx, false),
		Outcomes:         core.NewSignalFunc(cx, map[string]protocol.WorkspaceCleanupRunRow(nil), nil),
		KeptBranches:     core.NewSignalFunc(cx, []protocol.WorkspaceCleanupRunRow(nil), nil),
		KeptBranchesOpen: core.NewSignal(cx, false),
		BranchPicks:      core.NewSignalFunc(cx, []string(nil), nil),
	}
}

// CleanupSize returns a candidate's size, preferring a measurement newer than the preview's; ok is false when it was never measured.
func (c *WorkspaceCleanupState) CleanupSize(cand protocol.WorkspaceCleanupCandidate) (total, reclaimable int64, ok bool) {
	if u, found := c.Space.Get()[cand.WorkspaceID]; found && u.Error == "" {
		return u.TotalBytes, u.ReclaimableBytes, true
	}
	return cand.SizeBytes, cand.ReclaimableBytes, cand.SizeKnown
}

// CleanupMatchesFacet reports whether a candidate belongs to a facet chip.
func CleanupMatchesFacet(cand protocol.WorkspaceCleanupCandidate, facet string, size int64, now time.Time) bool {
	switch facet {
	case CleanupFacetMerged:
		return cand.Git.PRState == "merged"
	case CleanupFacetInactive:
		return cand.Reason == protocol.CleanupReasonInactive || now.Sub(cand.LastActivityAt) >= cleanupInactiveAge
	case CleanupFacetDirty:
		return cand.Git.Dirty || cand.Git.Unpushed > 0 || (cand.LocalFiles != nil && cand.LocalFiles.Risky())
	case CleanupFacetLarge:
		return size >= cleanupLargeBytes
	}
	return false
}

// FacetCount counts the candidates in a facet.
func (c *WorkspaceCleanupState) FacetCount(facet string) int {
	p := c.Preview.Get()
	if p == nil {
		return 0
	}
	now := time.Now()
	n := 0
	for _, cand := range p.Candidates {
		size, _, _ := c.CleanupSize(cand)
		if CleanupMatchesFacet(cand, facet, size, now) {
			n++
		}
	}
	return n
}

// Rows returns the candidates in any active facet (all of them with none active), in the chosen order.
func (c *WorkspaceCleanupState) Rows() []protocol.WorkspaceCleanupCandidate {
	p := c.Preview.Get()
	if p == nil {
		return nil
	}
	facets := c.Facets.Get()
	now := time.Now()
	sizeOf := func(cand protocol.WorkspaceCleanupCandidate) int64 {
		size, _, _ := c.CleanupSize(cand)
		return size
	}
	out := make([]protocol.WorkspaceCleanupCandidate, 0, len(p.Candidates))
	for _, cand := range p.Candidates {
		if len(facets) == 0 || slices.ContainsFunc(facets, func(f string) bool { return CleanupMatchesFacet(cand, f, sizeOf(cand), now) }) {
			out = append(out, cand)
		}
	}
	switch c.Sort.Get() {
	case CleanupSortSize:
		slices.SortStableFunc(out, func(a, b protocol.WorkspaceCleanupCandidate) int {
			sa, sb := sizeOf(a), sizeOf(b)
			switch {
			case sa > sb:
				return -1
			case sa < sb:
				return 1
			}
			return 0
		})
	case CleanupSortActivity:
		slices.SortStableFunc(out, func(a, b protocol.WorkspaceCleanupCandidate) int { return a.LastActivityAt.Compare(b.LastActivityAt) })
	case CleanupSortName:
		slices.SortStableFunc(out, func(a, b protocol.WorkspaceCleanupCandidate) int {
			return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
		})
	}
	return out
}

// ToggleFacet turns a facet chip on or off.
func (c *WorkspaceCleanupState) ToggleFacet(facet string) {
	cur := c.Facets.GetUntracked()
	if i := slices.Index(cur, facet); i >= 0 {
		c.Facets.Set(slices.Delete(slices.Clone(cur), i, i+1))
		return
	}
	c.Facets.Set(append(slices.Clone(cur), facet))
}

// ToggleSelected adds a candidate to, or removes it from, the selection.
func (c *WorkspaceCleanupState) ToggleSelected(id string, on bool) {
	cur := slices.Clone(c.Selected.GetUntracked())
	i := slices.Index(cur, id)
	switch {
	case on && i < 0:
		cur = append(cur, id)
	case !on && i >= 0:
		cur = slices.Delete(cur, i, i+1)
	}
	c.Selected.Set(cur)
}

// SelectAllRows selects every visible row, or clears the selection when all of them already are.
func (c *WorkspaceCleanupState) SelectAllRows(on bool) {
	if !on {
		c.Selected.Set(nil)
		return
	}
	var ids []string
	for _, cand := range c.Rows() {
		ids = append(ids, cand.WorkspaceID)
	}
	c.Selected.Set(ids)
}

// Load fetches the preview and the run report, then measures the worktrees so sizes fill in.
func (c *WorkspaceCleanupState) Load() {
	cl := c.app.Client()
	if cl == nil || c.Loading.GetUntracked() {
		return
	}
	c.Loading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		preview, err := cl.PreviewWorkspaceCleanup(ctx, "")
		report, repErr := cl.WorkspaceCleanupReport(ctx)
		c.app.Scope.Post(func() {
			c.Loading.Set(false)
			if err != nil {
				c.Err.Set(err.Error())
				return
			}
			c.Err.Set("")
			c.applyPreview(&preview)
			if repErr == nil {
				c.Report.Set(&report)
				if len(report.Runs) > 0 && c.KeptBranches.GetUntracked() == nil {
					c.KeptBranches.Set(report.Runs[0].KeptBranches())
				}
			}
			c.ScanSpace()
		})
	}()
}

// applyPreview stores a preview and drops selected rows it no longer lists.
func (c *WorkspaceCleanupState) applyPreview(p *protocol.WorkspaceCleanupPreview) {
	c.Preview.Set(p)
	listed := map[string]bool{}
	for _, cand := range p.Candidates {
		listed[cand.WorkspaceID] = true
	}
	c.Selected.Set(slices.DeleteFunc(slices.Clone(c.Selected.GetUntracked()), func(id string) bool { return !listed[id] }))
}

// ScanSpace measures every worktree's disk usage, updating sizes as each one finishes.
func (c *WorkspaceCleanupState) ScanSpace() {
	cl := c.app.Client()
	if cl == nil || c.Scan.GetUntracked().Running {
		return
	}
	c.Scan.Set(CleanupScan{Running: true})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		res, err := cl.ScanWorkspaceSpace(ctx, protocol.WorkspaceSpaceScanRequest{}, func(p protocol.WorkspaceSpaceProgress) {
			c.app.Scope.Post(func() {
				c.Scan.Set(CleanupScan{Running: true, Done: p.Done, Total: p.Total})
				c.setSpace(p.Usage)
			})
		})
		c.app.Scope.Post(func() {
			c.Scan.Set(CleanupScan{})
			if err != nil {
				c.app.NotifyError(err.Error())
				return
			}
			for _, u := range res.Workspaces {
				c.setSpace(u)
			}
		})
	}()
}

func (c *WorkspaceCleanupState) setSpace(u protocol.WorkspaceSpaceUsage) {
	next := make(map[string]protocol.WorkspaceSpaceUsage, len(c.Space.GetUntracked())+1)
	for k, v := range c.Space.GetUntracked() {
		next[k] = v
	}
	next[u.WorkspaceID] = u
	c.Space.Set(next)
}

// RunRules runs the cleanup rules now, as the daily run would.
func (c *WorkspaceCleanupState) RunRules() {
	c.run(protocol.WorkspaceCleanupRunRequest{})
}

// CleanUpSelected deletes the selected worktrees, through the archive risk confirmation when any of them holds work that would be lost.
func (c *WorkspaceCleanupState) CleanUpSelected() {
	c.CleanUp(c.Selected.GetUntracked())
}

// CleanUp deletes the listed candidates' worktrees, confirming first when any holds uncommitted, unpushed or local-only work; Retry on a failed row goes through here too.
func (c *WorkspaceCleanupState) CleanUp(ids []string) {
	p := c.Preview.GetUntracked()
	if p == nil || len(ids) == 0 {
		return
	}
	var targets []protocol.Workspace
	for _, cand := range p.Candidates {
		if slices.Contains(ids, cand.WorkspaceID) {
			targets = append(targets, cleanupRiskWorkspace(cand))
		}
	}
	if len(targets) == 0 {
		return
	}
	c.app.Shell.confirmRiskyThen(targets, func(confirmed []protocol.Workspace, force bool) {
		req := protocol.WorkspaceCleanupRunRequest{Force: force}
		for _, w := range confirmed {
			req.WorkspaceIDs = append(req.WorkspaceIDs, w.ID)
		}
		c.run(req)
	})
}

// cleanupRiskWorkspace describes a candidate to the archive risk check: WorkspaceArchiveRisk reads the git evidence from the checkout status, and the daemon adds the local files at risk.
func cleanupRiskWorkspace(cand protocol.WorkspaceCleanupCandidate) protocol.Workspace {
	return protocol.Workspace{
		ID:        cand.WorkspaceID,
		ProjectID: cand.ProjectID,
		Title:     cand.Title,
		Cwd:       cand.Path,
		Kind:      protocol.WorkspaceKindWorktree,
		Branch:    cand.Branch,
		Archived:  cand.Archived,
		CheckoutStatus: &protocol.CheckoutStatus{
			Cwd:       cand.Path,
			IsGitRepo: cand.Git.Checked,
			Branch:    cand.Branch,
			Dirty:     cand.Git.Dirty,
			Additions: cand.Git.Additions,
			Deletions: cand.Git.Deletions,
			Ahead:     cand.Git.Unpushed,
		},
	}
}

func (c *WorkspaceCleanupState) run(req protocol.WorkspaceCleanupRunRequest) {
	cl := c.app.Client()
	if cl == nil || c.Running.GetUntracked() {
		return
	}
	c.Running.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), cleanupRunTimeout)
		defer cancel()
		res, err := cl.RunWorkspaceCleanup(ctx, req)
		c.app.Scope.Post(func() {
			c.Running.Set(false)
			if err != nil {
				c.app.NotifyError(err.Error())
				return
			}
			c.applyRun(res, req.WorkspaceIDs)
			c.Load()
		})
	}()
}

// applyRun records a run's per-row outcomes, clears the selection it handled, and toasts the summary with a link to the branches git kept.
func (c *WorkspaceCleanupState) applyRun(res protocol.WorkspaceCleanupRun, picked []string) {
	outcomes := make(map[string]protocol.WorkspaceCleanupRunRow, len(c.Outcomes.GetUntracked()))
	for k, v := range c.Outcomes.GetUntracked() {
		outcomes[k] = v
	}
	for _, row := range res.Rows {
		if row.Outcome == protocol.CleanupFailed || (row.Outcome == protocol.CleanupKept && slices.Contains(picked, row.WorkspaceID)) {
			outcomes[row.WorkspaceID] = row
		} else {
			delete(outcomes, row.WorkspaceID)
		}
	}
	c.Outcomes.Set(outcomes)
	c.Selected.Set(slices.DeleteFunc(slices.Clone(c.Selected.GetUntracked()), func(id string) bool { return slices.Contains(picked, id) }))
	kept := res.KeptBranches()
	c.KeptBranches.Set(kept)
	c.BranchPicks.Set(nil)
	toast := ui.ToastContent{Title: locales.CleanupRunSummary(c.app.Scope, res.Removed, res.Archived, res.Kept, res.Failed)}
	if res.FreedBytes > 0 {
		toast.Description = locales.CleanupRunFreed(c.app.Scope, FormatBytes(uint64(res.FreedBytes)))
	}
	if len(kept) > 0 {
		toast.Action = locales.CleanupReviewBranches(c.app.Scope, len(kept))
		toast.OnAction = func() { c.KeptBranchesOpen.Set(true) }
	}
	c.app.Toasts.Show(toast)
}

// ToggleBranchPick picks a kept branch for force deletion, or unpicks it.
func (c *WorkspaceCleanupState) ToggleBranchPick(workspaceID string, on bool) {
	cur := slices.Clone(c.BranchPicks.GetUntracked())
	i := slices.Index(cur, workspaceID)
	switch {
	case on && i < 0:
		cur = append(cur, workspaceID)
	case !on && i >= 0:
		cur = slices.Delete(cur, i, i+1)
	}
	c.BranchPicks.Set(cur)
}

// ForceDeletePickedBranches force-deletes the picked kept branches and keeps the rest listed with any error.
func (c *WorkspaceCleanupState) ForceDeletePickedBranches() {
	cl := c.app.Client()
	picks := c.BranchPicks.GetUntracked()
	if cl == nil || len(picks) == 0 {
		return
	}
	var refs []protocol.WorkspaceCleanupBranchRef
	for _, row := range c.KeptBranches.GetUntracked() {
		if slices.Contains(picks, row.WorkspaceID) {
			refs = append(refs, protocol.WorkspaceCleanupBranchRef{WorkspaceID: row.WorkspaceID, Branch: row.BranchKept})
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		resp, err := cl.DeleteKeptBranches(ctx, refs)
		c.app.Scope.Post(func() {
			if err != nil {
				c.app.NotifyError(err.Error())
				return
			}
			deleted := map[string]bool{}
			var failures []string
			for _, r := range resp.Results {
				if r.Deleted {
					deleted[r.WorkspaceID] = true
				} else {
					failures = append(failures, r.Branch+": "+r.Error)
				}
			}
			c.KeptBranches.Set(slices.DeleteFunc(slices.Clone(c.KeptBranches.GetUntracked()), func(row protocol.WorkspaceCleanupRunRow) bool { return deleted[row.WorkspaceID] }))
			c.BranchPicks.Set(nil)
			if len(failures) > 0 {
				c.app.NotifyError(strings.Join(failures, "\n"))
			}
			if len(c.KeptBranches.GetUntracked()) == 0 {
				c.KeptBranchesOpen.Set(false)
			}
		})
	}()
}

// CleanupRulesFor returns a project's custom rules, seeded from the daemon-wide rules when it has none yet.
func (s *AppState) CleanupRulesFor(p protocol.Project) protocol.WorkspaceCleanupRules {
	if p.Cleanup != nil && p.Cleanup.Rules != nil {
		return *p.Cleanup.Rules
	}
	return s.DaemonConfig.GetUntracked().WorkspaceCleanupRules()
}

// SetWorkspaceCleanupRules saves the daemon-wide cleanup rules.
func (s *AppState) SetWorkspaceCleanupRules(r protocol.WorkspaceCleanupRules) {
	cl := s.Client()
	if cl == nil {
		return
	}
	cfg := s.DaemonConfig.GetUntracked()
	cfg.SetWorkspaceCleanupRules(r)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		saved, err := cl.SetDaemonConfig(ctx, cfg)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.DaemonConfig.Set(saved)
		})
	}()
}
