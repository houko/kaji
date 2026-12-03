package state

import (
	"context"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// Sidebar grouping modes (Paseo sidebar-workspace-list / sidebar-status-list).
const (
	SidebarGroupNone    = ""
	SidebarGroupProject = "project"
	SidebarGroupStatus  = "status"
)

// Add-project dialog tabs (Paseo add-project-flow).
const (
	AddProjectFolder    = "folder"
	AddProjectClone     = "clone"
	AddProjectNewFolder = "new-folder"
)

// Onboarding steps (Paseo onboarding/internal/model.ts), in order.
const (
	OnboardingAppearance = iota
	OnboardingProviders
	OnboardingProjects
	OnboardingPhone
	OnboardingStepCount
)

// WindowState is the main window's last regular frame, restored on the next launch (Paseo desktop settings/window-state.ts).
type WindowState struct {
	X, Y, Width, Height float64
	Maximized           bool
	Saved               bool
}

// ArchiveRisk says why archiving a workspace may lose work (Paseo git/worktree-archive-warning.ts).
type ArchiveRisk struct {
	Workspace   protocol.Workspace
	Uncommitted bool
	Additions   int
	Deletions   int
	Unpushed    int
	// LocalFiles are the gitignored files removing the worktree would lose, as the daemon reported them (Orca at-risk local files).
	LocalFiles protocol.AtRiskLocalFiles
}

// Risky reports whether the archive needs a confirmation.
func (r ArchiveRisk) Risky() bool { return r.Uncommitted || r.Unpushed > 0 || r.LocalFiles.Risky() }

// WorkspaceArchiveRisk reads the risk of archiving w from its last checkout status. Only worktree workspaces are removed from disk, so only they can lose work.
func WorkspaceArchiveRisk(w protocol.Workspace) ArchiveRisk {
	r := ArchiveRisk{Workspace: w}
	st := w.CheckoutStatus
	if st == nil || w.Kind != protocol.WorkspaceKindWorktree {
		return r
	}
	r.Uncommitted = st.Dirty || (st.Additions > 0 || st.Deletions > 0)
	r.Additions, r.Deletions = st.Additions, st.Deletions
	r.Unpushed = st.Ahead
	return r
}

// ShellUIState holds the workspace shell's UI state ported from Paseo: sidebar grouping and multi-select, per-workspace tab layouts, shortcut overrides, theme variants, onboarding, the changelog and window bounds.
type ShellUIState struct {
	app *AppState

	SidebarGroupMode    *core.Persisted[string]
	SidebarMode         *core.Persisted[string]
	CollapsedSections   *core.Persisted[[]string]
	ThemeVariant        *core.Persisted[string]
	ShortcutOverrides   *core.Persisted[map[string]string]
	OnboardingCompleted *core.Persisted[bool]
	LastSeenRelease     *core.Persisted[string]
	WorkspaceLayouts    *core.Persisted[map[string]WorkspaceLayout]
	WindowState         *core.Persisted[WindowState]
	// HiddenProvenance lists the sidebar provenance filters that are on (SidebarHide*).
	HiddenProvenance *core.Persisted[[]string]
	// QuickFilters lists the sidebar quick filters on for the whole list, ProjectQuickFilters those on for one project's section by project ID (SidebarFilter*).
	QuickFilters        *core.Persisted[[]string]
	ProjectQuickFilters *core.Persisted[map[string][]string]
	// SidebarProjectRecent is how many top-level workspaces a project section shows before "Show all"; 0 shows them all.
	SidebarProjectRecent *core.Persisted[int]
	// sidebarToday is the local midnight that starts today, which the sidebar's time buckets count from; it moves on at each midnight.
	sidebarToday *core.Signal[time.Time]

	// Sidebar multi-select (Paseo sidebar-selection): Shift-click enters select mode, Cmd/Ctrl-click toggles, Shift-click selects a range from the anchor.
	SelectedWorkspaceIDs *core.Signal[[]string]
	selectionAnchor      string
	BulkArchiveRisks     *core.Signal[[]ArchiveRisk]
	// bulkArchiveAction carries out what the bulk archive confirmation approves: archiving, or a workspace cleanup that deletes the worktrees.
	bulkArchiveAction func(targets []protocol.Workspace, force bool)
	// ArchiveConfirmRisk is the inspected risk behind the single-workspace archive confirmation (AppState.ArchiveConfirmWS).
	ArchiveConfirmRisk *core.Signal[ArchiveRisk]

	// Inbox (Cindy task inbox): the PR watches that keep workspaces Working, the layout held while the pointer rests on a Done button, and the workspace whose custom snooze dialog is open.
	ChangeRequestWatches *core.Signal[[]protocol.ChangeRequestWatch]
	InboxFrozen          *core.Signal[[]SidebarSection]
	SnoozeCustomWS       *core.Signal[string]

	OnboardingOpen *core.Signal[bool]
	OnboardingStep *core.Signal[int]
	ChangelogOpen  *core.Signal[bool]

	AddProjectOpen            *core.Signal[bool]
	AddProjectTab             *core.Signal[string]
	ProjectSuggestions        *core.Signal[[]protocol.ProjectSuggestion]
	ProjectSuggestionsLoading *core.Signal[bool]
	ProjectSuggestionsLoaded  *core.Signal[bool]
	// AddProjectRepo prefills the clone tab's repository, as a prompt link for a repository not added yet does.
	AddProjectRepo *core.Signal[string]

	// CommandFilesOnly opens the command center on workspace file search alone (Paseo command-center.files).
	CommandFilesOnly *core.Signal[bool]
	FocusMode        *core.Signal[bool]
	focusRestore     [2]bool

	DirtyClose       *core.Signal[*DirtyCloseRequest]
	ShortcutCapture  *core.Signal[string]
	OpenWindowWithWS func(workspaceID string)

	sessions       map[string]*workspaceSession
	pendingRestore map[string]bool
	switching      bool
	preferAgent    map[string]string
	lastArchived   []string
	archiveBatch   int
	// pendingWorktreeRemoval holds archived worktree workspaces whose directories are removed once their undo window passes.
	pendingWorktreeRemoval map[string]bool
}

func newShellUIState(cx *core.Scope, app *AppState) *ShellUIState {
	sh := &ShellUIState{
		app:                       app,
		SidebarGroupMode:          core.NewPersisted(cx, "kaji.sidebarGroupMode", SidebarGroupNone, core.PersistOptions{}),
		SidebarMode:               core.NewPersisted(cx, "kaji.sidebarMode", SidebarModeList, core.PersistOptions{}),
		CollapsedSections:         core.NewPersisted(cx, "kaji.sidebarCollapsed", []string(nil), core.PersistOptions{}),
		HiddenProvenance:          core.NewPersisted(cx, "kaji.sidebarHiddenProvenance", []string(nil), core.PersistOptions{}),
		QuickFilters:              core.NewPersisted(cx, "kaji.sidebarQuickFilters", []string(nil), core.PersistOptions{}),
		ProjectQuickFilters:       core.NewPersisted(cx, "kaji.sidebarProjectQuickFilters", map[string][]string(nil), core.PersistOptions{}),
		SidebarProjectRecent:      core.NewPersisted(cx, "kaji.sidebarProjectRecent", SidebarProjectRecentDefault, core.PersistOptions{}),
		sidebarToday:              core.NewSignal(cx, startOfDay(time.Now())),
		ThemeVariant:              core.NewPersisted(cx, "kaji.themeVariant", "", core.PersistOptions{}),
		ShortcutOverrides:         core.NewPersisted(cx, "kaji.shortcutOverrides", map[string]string(nil), core.PersistOptions{}),
		OnboardingCompleted:       core.NewPersisted(cx, "kaji.onboardingCompleted", false, core.PersistOptions{}),
		LastSeenRelease:           core.NewPersisted(cx, "kaji.lastSeenRelease", "", core.PersistOptions{}),
		WorkspaceLayouts:          core.NewPersisted(cx, "kaji.workspaceLayouts", map[string]WorkspaceLayout(nil), core.PersistOptions{}),
		WindowState:               core.NewPersisted(cx, "kaji.windowState", WindowState{}, core.PersistOptions{}),
		SelectedWorkspaceIDs:      core.NewSignalFunc(cx, []string(nil), nil),
		BulkArchiveRisks:          core.NewSignalFunc(cx, []ArchiveRisk(nil), nil),
		ArchiveConfirmRisk:        core.NewSignalFunc(cx, ArchiveRisk{}, nil),
		ChangeRequestWatches:      core.NewSignalFunc(cx, []protocol.ChangeRequestWatch(nil), nil),
		InboxFrozen:               core.NewSignalFunc(cx, []SidebarSection(nil), nil),
		SnoozeCustomWS:            core.NewSignal(cx, ""),
		OnboardingOpen:            core.NewSignal(cx, false),
		OnboardingStep:            core.NewSignal(cx, OnboardingAppearance),
		ChangelogOpen:             core.NewSignal(cx, false),
		AddProjectOpen:            core.NewSignal(cx, false),
		AddProjectTab:             core.NewSignal(cx, AddProjectFolder),
		AddProjectRepo:            core.NewSignal(cx, ""),
		ProjectSuggestions:        core.NewSignalFunc(cx, []protocol.ProjectSuggestion(nil), nil),
		ProjectSuggestionsLoading: core.NewSignal(cx, false),
		ProjectSuggestionsLoaded:  core.NewSignal(cx, false),
		CommandFilesOnly:          core.NewSignal(cx, false),
		FocusMode:                 core.NewSignal(cx, false),
		DirtyClose:                core.NewSignal[*DirtyCloseRequest](cx, nil),
		ShortcutCapture:           core.NewSignal(cx, ""),
		sessions:                  map[string]*workspaceSession{},
		pendingRestore:            map[string]bool{},
		preferAgent:               map[string]string{},
		pendingWorktreeRemoval:    map[string]bool{},
	}
	sh.watchLayout(cx)
	sh.followMidnight(cx)
	return sh
}

// startOfDay is the local midnight that starts t's day.
func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// followMidnight moves sidebarToday on at each local midnight, so rows slide from Today to Yesterday while the app stays open.
func (sh *ShellUIState) followMidnight(cx *core.Scope) {
	now := time.Now()
	next := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
	// A second past midnight, so the timer never fires a hair early and lands on the old day.
	cx.AfterFunc(next.Sub(now)+time.Second, func() {
		sh.sidebarToday.Set(startOfDay(time.Now()))
		sh.followMidnight(cx)
	})
}

// --- Sidebar sections ---

// SectionCollapsed reports whether the sidebar section key is collapsed (tracked). The inbox's Working and Done sections, the empty projects row and the rows past a project's cap start collapsed, so for them a remembered key means expanded.
func (sh *ShellUIState) SectionCollapsed(key string) bool {
	listed := false
	for _, k := range sh.CollapsedSections.Get() {
		if k == key {
			listed = true
			break
		}
	}
	return listed != sidebarCollapsedByDefault(key)
}

// ToggleSection collapses or expands the sidebar section key and remembers it across launches, by flipping whether the key is listed.
func (sh *ShellUIState) ToggleSection(key string) {
	_ = sh.CollapsedSections.Update(func(list []string) []string {
		next := make([]string, 0, len(list)+1)
		found := false
		for _, k := range list {
			if k == key {
				found = true
				continue
			}
			next = append(next, k)
		}
		if !found {
			next = append(next, key)
		}
		return next
	})
}

// WorkspaceStatusBucket names the status group of a workspace (Paseo sidebar-status-list): "attention", "running", "idle" or "inactive".
func (sh *ShellUIState) WorkspaceStatusBucket(wsID string, agents []protocol.AgentSnapshot) string {
	bucket := "inactive"
	for _, a := range agents {
		if a.WorkspaceID != wsID || a.Archived {
			continue
		}
		if protocol.AgentNeedsInput(a) {
			return "attention"
		}
		// A side chat's question or approval still calls for the user, but its runs are not the workspace's work.
		if a.SideChatOf != "" {
			continue
		}
		switch a.Status {
		case protocol.AgentStatusRunning, protocol.AgentStatusInitializing:
			bucket = "running"
		case protocol.AgentStatusIdle, protocol.AgentStatusError:
			if bucket == "inactive" {
				bucket = "idle"
			}
		}
	}
	return bucket
}

// --- Sidebar multi-select ---

// IsWorkspaceSelected reports whether wsID is in the sidebar selection (tracked).
func (sh *ShellUIState) IsWorkspaceSelected(wsID string) bool {
	for _, id := range sh.SelectedWorkspaceIDs.Get() {
		if id == wsID {
			return true
		}
	}
	return false
}

// SelectionActive reports whether the sidebar is in select mode (tracked).
func (sh *ShellUIState) SelectionActive() bool { return len(sh.SelectedWorkspaceIDs.Get()) > 0 }

// PressWorkspaceRow routes a sidebar row press between navigation and select mode the way Paseo's useWorkspaceSelectionPress does. ordered is the rows as shown, for Shift ranges. It returns true when the press was a selection, not a navigation.
func (sh *ShellUIState) PressWorkspaceRow(wsID string, mods core.Modifiers, apple bool, ordered []string) bool {
	mod := mods.Control
	if apple {
		mod = mods.Platform
	}
	active := len(sh.SelectedWorkspaceIDs.GetUntracked()) > 0
	if !active && (!mods.Shift || mod) {
		return false
	}
	if !active {
		sh.selectionAnchor = wsID
		sh.SelectedWorkspaceIDs.Set([]string{wsID})
		return true
	}
	if mods.Shift && sh.selectionAnchor != "" {
		from, to := -1, -1
		for i, id := range ordered {
			if id == sh.selectionAnchor {
				from = i
			}
			if id == wsID {
				to = i
			}
		}
		if from >= 0 && to >= 0 {
			if from > to {
				from, to = to, from
			}
			sh.SelectedWorkspaceIDs.Set(append([]string(nil), ordered[from:to+1]...))
			return true
		}
	}
	cur := sh.SelectedWorkspaceIDs.GetUntracked()
	next := make([]string, 0, len(cur)+1)
	removed := false
	for _, id := range cur {
		if id == wsID {
			removed = true
			continue
		}
		next = append(next, id)
	}
	if !removed {
		next = append(next, wsID)
	}
	sh.selectionAnchor = wsID
	sh.SelectedWorkspaceIDs.Set(next)
	return true
}

// ClearSelection leaves select mode.
func (sh *ShellUIState) ClearSelection() {
	sh.selectionAnchor = ""
	sh.SelectedWorkspaceIDs.Set(nil)
}

// SelectAllWorkspaces selects every row in ordered.
func (sh *ShellUIState) SelectAllWorkspaces(ordered []string) {
	if len(ordered) == 0 {
		return
	}
	sh.selectionAnchor = ordered[0]
	sh.SelectedWorkspaceIDs.Set(append([]string(nil), ordered...))
}

// RequestArchiveWorkspaces archives ids, asking first when any of them could lose uncommitted or unpushed work or local files only its worktree holds (Paseo sidebar-selection/archive-selected.ts).
func (sh *ShellUIState) RequestArchiveWorkspaces(ids []string) {
	byID := map[string]protocol.Workspace{}
	for _, w := range sh.app.Workspaces.GetUntracked() {
		byID[w.ID] = w
	}
	var targets []protocol.Workspace
	for _, id := range ids {
		if w, ok := byID[id]; ok && !w.Archived {
			targets = append(targets, w)
		}
	}
	if len(targets) == 0 {
		return
	}
	sh.confirmRiskyThen(targets, sh.ArchiveWorkspacesNow)
}

// confirmRiskyThen runs act on targets right away, or through the bulk archive confirmation when any of them could lose work, which then passes force.
func (sh *ShellUIState) confirmRiskyThen(targets []protocol.Workspace, act func(targets []protocol.Workspace, force bool)) {
	sh.inspectArchiveRisks(targets, func(all []ArchiveRisk) {
		if slices.ContainsFunc(all, ArchiveRisk.Risky) {
			sh.bulkArchiveAction = act
			sh.BulkArchiveRisks.Set(all)
			return
		}
		act(targets, false)
	})
}

// ConfirmBulkArchive carries out the bulk archive the user confirmed, deleting the local work the confirmation named.
func (sh *ShellUIState) ConfirmBulkArchive() {
	risks := sh.BulkArchiveRisks.GetUntracked()
	sh.BulkArchiveRisks.Set(nil)
	act := sh.bulkArchiveAction
	sh.bulkArchiveAction = nil
	if act == nil {
		act = sh.ArchiveWorkspacesNow
	}
	targets := make([]protocol.Workspace, 0, len(risks))
	for _, r := range risks {
		targets = append(targets, r.Workspace)
	}
	act(targets, true)
}

// ConfirmArchiveWorkspace archives one workspace, asking first when it has uncommitted changes or could lose work; with always set it asks in any case.
func (sh *ShellUIState) ConfirmArchiveWorkspace(w protocol.Workspace, always bool) {
	sh.inspectArchiveRisks([]protocol.Workspace{w}, func(risks []ArchiveRisk) {
		if always || (w.CheckoutStatus != nil && w.CheckoutStatus.Dirty) || risks[0].Risky() {
			sh.ArchiveConfirmRisk.Set(risks[0])
			cp := w
			sh.app.ArchiveConfirmWS.Set(&cp)
			return
		}
		sh.ArchiveWorkspacesNow([]protocol.Workspace{w}, false)
	})
}

// archiveInspectConcurrency bounds the daemon's parallel at-risk scans when many worktrees are archived at once.
const archiveInspectConcurrency = 4

// inspectArchiveRisks reads each target's risk from its checkout status, asks the daemon which gitignored files removing a worktree would lose, and hands the risks to done on the UI thread. A daemon that cannot inspect still refuses the removal itself.
func (sh *ShellUIState) inspectArchiveRisks(targets []protocol.Workspace, done func([]ArchiveRisk)) {
	app := sh.app
	cl := app.Client()
	risks := make([]ArchiveRisk, len(targets))
	for i, w := range targets {
		risks[i] = WorkspaceArchiveRisk(w)
	}
	go func() {
		var wg sync.WaitGroup
		sem := make(chan struct{}, archiveInspectConcurrency)
		for i, w := range targets {
			if cl == nil || w.Kind != protocol.WorkspaceKindWorktree {
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				if insp, err := cl.InspectWorkspaceArchive(ctx, w.ID); err == nil {
					risks[i].LocalFiles = insp.LocalFiles
				}
			}()
		}
		wg.Wait()
		app.Scope.Post(func() { done(risks) })
	}()
}

// archiveUndoWindow is how long an archive can be undone; worktrees stay on disk until it passes (Paseo WORKSPACE_ARCHIVE_UNDO_WINDOW_MS).
var archiveUndoWindow = 6 * time.Second

// ArchiveWorkspacesNow archives the workspaces and offers an undo toast. Worktree directories are removed from disk only once the undo window passes without an undo, so Undo never brings back a workspace whose checkout is already gone.
func (sh *ShellUIState) ArchiveWorkspacesNow(targets []protocol.Workspace, force bool) {
	app := sh.app
	cl := app.Client()
	if cl == nil || len(targets) == 0 {
		return
	}
	sh.ClearSelection()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var archived []protocol.Workspace
		var failures []string
		for _, w := range targets {
			ws, err := cl.ArchiveWorkspace(ctx, w.ID, false, force)
			if err != nil {
				failures = append(failures, w.Title+": "+err.Error())
				continue
			}
			archived = append(archived, ws)
		}
		app.Scope.Post(func() {
			ids := make([]string, 0, len(archived))
			var worktrees []string
			for _, ws := range archived {
				app.upsertWorkspace(ws)
				sh.PurgeWorkspaceLayout(ws.ID)
				ids = append(ids, ws.ID)
				if ws.Kind == protocol.WorkspaceKindWorktree {
					worktrees = append(worktrees, ws.ID)
				}
			}
			if len(failures) > 0 {
				app.NotifyError(strings.Join(failures, "\n"))
			}
			if len(ids) == 0 {
				return
			}
			sh.archiveBatch++
			batch := sh.archiveBatch
			sh.lastArchived = ids
			for _, id := range worktrees {
				sh.pendingWorktreeRemoval[id] = true
			}
			if cur := app.SelectedWorkspaceID.GetUntracked(); containsID(ids, cur) {
				app.CloseWorkspaceTab(cur)
			}
			title := locales.ShellArchivedCount(app.Scope, len(ids))
			if len(archived) == 1 {
				title = locales.ShellArchivedOne(app.Scope, archived[0].Title)
			}
			app.Toasts.Show(ui.ToastContent{Title: title, Action: locales.ShellUndo(app.Scope), OnAction: sh.UndoLastArchive, Duration: archiveUndoWindow})
			time.AfterFunc(archiveUndoWindow, func() {
				app.Scope.Post(func() { sh.finishArchive(batch, worktrees, force) })
			})
		})
	}()
}

// finishArchive closes the undo window of archive batch and removes the worktrees of it that are still archived.
func (sh *ShellUIState) finishArchive(batch int, worktrees []string, force bool) {
	app := sh.app
	if sh.archiveBatch == batch {
		sh.lastArchived = nil
	}
	archived := map[string]bool{}
	for _, w := range app.Workspaces.GetUntracked() {
		archived[w.ID] = w.Archived
	}
	var remove []string
	for _, id := range worktrees {
		if sh.pendingWorktreeRemoval[id] && archived[id] {
			remove = append(remove, id)
		}
		delete(sh.pendingWorktreeRemoval, id)
	}
	cl := app.Client()
	if cl == nil || len(remove) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, id := range remove {
			if _, err := cl.ArchiveWorkspace(ctx, id, true, force); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
			}
		}
	}()
}

// UndoLastArchive restores the workspaces the last archive took away while its undo window is open (Paseo workspace.archive.undo).
func (sh *ShellUIState) UndoLastArchive() {
	ids := sh.lastArchived
	sh.lastArchived = nil
	for _, id := range ids {
		delete(sh.pendingWorktreeRemoval, id)
		sh.app.UnarchiveWorkspace(id)
	}
}

// ArchiveProjectWorkspaces archives every active workspace of a project (Paseo workspace/project-workspace-archive.ts).
func (sh *ShellUIState) ArchiveProjectWorkspaces(projectID string) {
	var ids []string
	for _, w := range sh.app.Workspaces.GetUntracked() {
		if w.ProjectID == projectID && !w.Archived {
			ids = append(ids, w.ID)
		}
	}
	sh.RequestArchiveWorkspaces(ids)
}

// --- Focus mode & theme cycle ---

// ToggleFocusMode hides both sidebars, and brings back what was open on the second press (Paseo view.toggle.focus).
func (sh *ShellUIState) ToggleFocusMode() {
	app := sh.app
	if sh.FocusMode.GetUntracked() {
		app.SidebarOpen.Set(sh.focusRestore[0])
		app.ExplorerOpen.Set(sh.focusRestore[1])
		sh.FocusMode.Set(false)
		return
	}
	sh.focusRestore = [2]bool{app.SidebarOpen.GetUntracked(), app.ExplorerOpen.GetUntracked()}
	app.SidebarOpen.Set(false)
	app.ExplorerOpen.Set(false)
	sh.FocusMode.Set(true)
}

// ThemeChoices are the appearance and dark variant combinations theme.cycle steps through, as Paseo's THEME_OPTIONS order them.
var ThemeChoices = []struct{ Appearance, Variant string }{
	{"light", ""}, {"dark", ""}, {"system", ""},
	{"dark", "zinc"}, {"dark", "midnight"}, {"dark", "claude"}, {"dark", "ghostty"}, {"dark", "pureBlack"},
}

// CycleTheme moves to the next theme choice (Paseo theme.cycle).
func (sh *ShellUIState) CycleTheme() {
	cur := sh.app.AppearancePref.Get()
	variant := core.Untracked(sh.app.Scope, sh.ThemeVariant.Get)
	idx := -1
	for i, c := range ThemeChoices {
		if c.Appearance == cur && c.Variant == variant {
			idx = i
			break
		}
	}
	next := ThemeChoices[(idx+1)%len(ThemeChoices)]
	_ = sh.app.AppearancePref.Set(next.Appearance)
	_ = sh.ThemeVariant.Set(next.Variant)
}

// --- Project suggestions & add-project actions ---

// RefreshProjectSuggestions asks the host for folders the user already ran agents in.
func (sh *ShellUIState) RefreshProjectSuggestions() {
	app := sh.app
	cl := app.Client()
	if cl == nil || sh.ProjectSuggestionsLoading.GetUntracked() {
		return
	}
	sh.ProjectSuggestionsLoading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		resp, err := cl.ListProjectSuggestions(ctx, protocol.ProjectSuggestionsRequest{})
		app.Scope.Post(func() {
			sh.ProjectSuggestionsLoading.Set(false)
			sh.ProjectSuggestionsLoaded.Set(true)
			if err != nil {
				app.NotifyError(err.Error())
				return
			}
			sh.ProjectSuggestions.Set(resp.Suggestions)
		})
	}()
}

// IsSuggestionPreselected reports whether a suggestion starts checked: 3 or more sessions in the last 30 days (Paseo project-suggestions/internal/suggestions.ts).
func IsSuggestionPreselected(s protocol.ProjectSuggestion, now time.Time) bool {
	if s.SessionCount < 3 {
		return false
	}
	t, err := time.Parse(time.RFC3339, s.LastActivityAt)
	return err == nil && now.Sub(t) <= 30*24*time.Hour
}

// AddProjects registers each folder in turn as a project and reports the ones that failed.
func (sh *ShellUIState) AddProjects(paths []string, done func(failed map[string]string)) {
	app := sh.app
	cl := app.Client()
	if cl == nil || len(paths) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		failed := map[string]string{}
		var added []protocol.Project
		for _, p := range paths {
			proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: p})
			if err != nil {
				failed[p] = err.Error()
				continue
			}
			added = append(added, proj)
		}
		app.Scope.Post(func() {
			for _, p := range added {
				app.upsertProject(p)
			}
			sh.dropSuggestions(paths, failed)
			if len(added) > 0 {
				app.NotifyInfo(locales.ShellProjectsAdded(app.Scope, len(added)))
			}
			if done != nil {
				done(failed)
			}
		})
	}()
}

func (sh *ShellUIState) dropSuggestions(paths []string, failed map[string]string) {
	gone := map[string]bool{}
	for _, p := range paths {
		if _, bad := failed[p]; !bad {
			gone[p] = true
		}
	}
	cur := sh.ProjectSuggestions.GetUntracked()
	next := make([]protocol.ProjectSuggestion, 0, len(cur))
	for _, s := range cur {
		if !gone[s.RootPath] {
			next = append(next, s)
		}
	}
	sh.ProjectSuggestions.Set(next)
}

// CreateProjectFolder creates name inside parent on the host and adds it as a project (Paseo add-project-flow new-folder-tab).
func (sh *ShellUIState) CreateProjectFolder(parent, name string, done func(err error)) {
	app := sh.app
	cl := app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := cl.CreateProjectDirectory(ctx, parent, name)
		app.Scope.Post(func() {
			if err == nil && resp.Project != nil {
				app.upsertProject(*resp.Project)
				app.SelectedProjID.Set(resp.Project.ID)
				app.NotifyInfo(locales.ShellFolderCreated(app.Scope, resp.DirectoryPath))
			}
			if done != nil {
				done(err)
			}
		})
	}()
}

// CloneProject clones a GitHub repository on the host into a folder named after it inside parentDir (the host's default location when empty) and adds it as a project (Paseo add-project-flow clone-tab).
func (sh *ShellUIState) CloneProject(repo, parentDir string, done func(err error)) {
	app := sh.app
	cl := app.Client()
	if cl == nil {
		return
	}
	targetDir := ""
	if parentDir != "" {
		targetDir = JoinHostPath(parentDir, RepoFolderName(repo))
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		path, proj, err := cl.CloneRepo(ctx, repo, targetDir, "https")
		app.Scope.Post(func() {
			if err == nil {
				if proj != nil {
					app.upsertProject(*proj)
					app.SelectedProjID.Set(proj.ID)
				}
				app.NotifyInfo(locales.ShellClonedInto(app.Scope, path))
			}
			if done != nil {
				done(err)
			}
		})
	}()
}

// --- Onboarding & changelog ---

// CompleteOnboarding closes the wizard and remembers it on this client (Paseo onboarding completion is stored per client).
func (sh *ShellUIState) CompleteOnboarding(latestRelease string) {
	_ = sh.OnboardingCompleted.Set(true)
	if latestRelease != "" {
		_ = sh.LastSeenRelease.Set(latestRelease)
	}
	sh.OnboardingOpen.Set(false)
	sh.OnboardingStep.Set(OnboardingAppearance)
}

// CloseChangelog closes the what's-new sheet and marks latestRelease as seen.
func (sh *ShellUIState) CloseChangelog(latestRelease string) {
	if latestRelease != "" {
		_ = sh.LastSeenRelease.Set(latestRelease)
	}
	sh.ChangelogOpen.Set(false)
}

// --- Command center helpers ---

// SearchWorkspaceFiles fuzzy-searches the selected workspace's files on the host (Paseo command-center/workspace-file-search.ts).
func (sh *ShellUIState) SearchWorkspaceFiles(query string, done func([]protocol.DirectorySuggestion)) {
	app := sh.app
	cl := app.Client()
	ws := app.SelectedWorkspace()
	q := strings.TrimSpace(query)
	if cl == nil || ws == nil || q == "" {
		done(nil)
		return
	}
	cwd := ws.Cwd
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		list, err := cl.SuggestDirectories(ctx, cwd, q, 50)
		if err != nil {
			list = nil
		}
		files := make([]protocol.DirectorySuggestion, 0, len(list))
		for _, e := range list {
			if !e.IsDir {
				files = append(files, e)
			}
		}
		sort.SliceStable(files, func(i, j int) bool {
			return fileMatchRank(files[i].Path, q) < fileMatchRank(files[j].Path, q)
		})
		if len(files) > 20 {
			files = files[:20]
		}
		app.Scope.Post(func() { done(files) })
	}()
}

// fileMatchRank orders file hits: a base name starting with the query first, then a base name containing it, then the rest.
func fileMatchRank(path, query string) int {
	q := strings.ToLower(query)
	base := strings.ToLower(path)
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	switch {
	case strings.HasPrefix(base, q):
		return 0
	case strings.Contains(base, q):
		return 1
	}
	return 2
}

// ResumeCommand returns the CLI command that resumes the agent's provider session, or "" when it has none (Paseo utils/provider-command-templates.ts).
func ResumeCommand(a protocol.AgentSnapshot) string {
	if a.Persistence == nil || a.Persistence.SessionID == "" {
		return ""
	}
	sid := a.Persistence.SessionID
	switch a.Provider {
	case "codex":
		return "codex resume " + sid
	case "claude":
		return "claude --resume " + sid
	case "hermes":
		return "hermes --resume " + sid
	case "pi":
		return "pi --session " + sid
	case "omp":
		return "omp --session " + sid
	case "opencode":
		return "opencode --session " + sid
	}
	return ""
}

func containsID(list []string, id string) bool {
	for _, v := range list {
		if v == id {
			return true
		}
	}
	return false
}

// SkipFirstRun reports whether this app state never opens onboarding or the what's-new sheet.
func (s *AppState) SkipFirstRun() bool { return s.opts.SkipFirstRun }

// RepoFolderName is the folder a clone of repo lands in: its last path segment without ".git".
func RepoFolderName(repo string) string {
	name := strings.TrimSuffix(baseName(strings.TrimSpace(repo)), ".git")
	if i := strings.LastIndex(name, ":"); i >= 0 {
		name = name[i+1:]
	}
	if name == "" || name == "." {
		return "repo"
	}
	return name
}

// JoinHostPath joins a folder name onto a path on the host, keeping the host's separator.
func JoinHostPath(dir, name string) string {
	sep := "/"
	if strings.Contains(dir, `\`) && !strings.Contains(dir, "/") {
		sep = `\`
	}
	return strings.TrimRight(dir, `/\`) + sep + name
}
