package state

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Sidebar groupings: the status list (BuildInbox), or the workspaces by project (Paseo sidebar-workspace-list).
const (
	SidebarGroupStatus   = "status"
	SidebarGroupProject  = "project"
	SidebarGroupTimeline = "timeline"
)

// Add-project dialog tabs (Paseo add-project-flow).
const (
	AddProjectFolder    = "folder"
	AddProjectGitHub    = "github"
	AddProjectClone     = "clone"
	AddProjectNewFolder = "new-folder"
)

// Onboarding steps (Paseo onboarding/internal/model.ts), in order. Language and Company come first on a fresh client.
const (
	OnboardingLanguage = iota
	OnboardingCompany
	OnboardingAppearance
	OnboardingProviders
	OnboardingProjects
	OnboardingPhone
	OnboardingStepCount
)

// onboardingReplay is the tour a user opens again from Settings or the command center: the client's look and tools, without the language and company it set up on the first run.
var onboardingReplay = []int{OnboardingAppearance, OnboardingProviders, OnboardingProjects, OnboardingPhone}

// OnboardingFirstRunSteps lists a fresh client's wizard. company adds the Company step when the host has no company yet and this client may set it up (StudioCompanyState.SetupDue).
func OnboardingFirstRunSteps(company bool) []int {
	steps := []int{OnboardingLanguage}
	if company {
		steps = append(steps, OnboardingCompany)
	}
	return append(steps, onboardingReplay...)
}

// WindowState is the main window's last regular frame, restored on the next launch (Paseo desktop settings/window-state.ts).
type WindowState struct {
	X, Y, Width, Height float64
	Maximized           bool
	Saved               bool
}

const windowStateKey = "kaji.windowState"

// Older versions also saved the zoomed desktop bounds. Use the default restore size for those records.
func SavedWindowFrame(cx *core.Scope) core.WindowFrame {
	s := core.NewPersisted(cx, windowStateKey, WindowState{}, core.PersistOptions{}).GetUntracked()
	if !s.Saved || s.Maximized || s.Width <= 0 || s.Height <= 0 {
		return core.WindowFrame{}
	}
	return core.WindowFrame{X: core.Points(s.X), Y: core.Points(s.Y), Move: true, Width: core.Points(s.Width), Height: core.Points(s.Height)}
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
	TaskFamily      *core.Memo[TaskFamily]
	completedSet    *core.Memo[map[string]bool]
	projectSections *core.Memo[[]SidebarSection]
	inboxSections   *core.Memo[cachedInboxSections]
	app             *AppState

	// SidebarGrouping is how the user has the sidebar group its one list (SidebarGroupStatus or SidebarGroupProject), "" until they choose; GroupingNow is what applies.
	SidebarGrouping *core.Persisted[string]
	// SidebarNested nests a project's workspaces under their parents while the sidebar groups by project.
	SidebarNested *core.Persisted[bool]
	// SidebarShowBranch and SidebarShowSource add a row's branch and where it came from under its title.
	SidebarShowBranch *core.Persisted[bool]
	SidebarShowSource *core.Persisted[bool]
	// SidebarMigrated records that the list and inbox modes were folded into SidebarGrouping (migrateSidebarModes); SidebarProjectHint offers a list-mode user grouping by project until the user answers it.
	SidebarMigrated    *core.Persisted[bool]
	SidebarProjectHint *core.Persisted[bool]
	CollapsedSections  *core.Persisted[[]string]
	ThemeVariant       *core.Persisted[string]
	// ShortcutsRebind counts the requests to bind the app's shortcuts again, ahead of the keys a view that was just shown bound for itself.
	ShortcutsRebind *core.Signal[int]
	// QuickTask shows or hides the quick task panel, nil where the app opens none. SystemKeys are the registrations of the ScopeSystem actions that have a key, by action ID.
	QuickTask *core.Signal[func()]
	// WindowPicture takes a picture of the window in front into the message being written, nil where the app cannot.
	WindowPicture       *core.Signal[func()]
	SystemKeys          *core.Signal[map[string]*core.HotKey]
	ShortcutOverrides   *core.Persisted[map[string]string]
	OnboardingCompleted *core.Persisted[bool]
	LastSeenRelease     *core.Persisted[string]
	WorkspaceLayouts    *core.Persisted[map[string]WorkspaceLayout]
	WindowState         *core.Persisted[WindowState]
	// KeymapNoticeSeen records that the What's New sheet compared the keys the redesign changed with the old ones (KeymapNoticeDue), or that the user started on the new keys.
	KeymapNoticeSeen *core.Persisted[bool]
	// HiddenProvenance lists the sidebar provenance filters that are on (SidebarHide*).
	HiddenProvenance *core.Persisted[[]string]
	completions      *core.Persisted[map[string]string]
	// removalsTold is when each worktree the user was told about failed to be deleted, by host and workspace (noteWorktreeRemoval).
	removalsTold *core.Persisted[map[string]string]

	// Sidebar multi-select (Paseo sidebar-selection): Shift-click enters select mode, Cmd/Ctrl-click toggles, Shift-click selects a range from the anchor.
	SelectedWorkspaceIDs *core.Signal[[]string]
	selectionAnchor      string
	BulkArchiveRisks     *core.Signal[[]ArchiveRisk]
	// bulkArchiveAction carries out what the bulk archive confirmation approves: archiving, or a workspace cleanup that deletes the worktrees.
	bulkArchiveAction func(targets []protocol.Workspace, force bool)
	// ArchiveConfirmRisk is the inspected risk behind the single-workspace archive confirmation (AppState.ArchiveConfirmWS).
	ArchiveConfirmRisk *core.Signal[ArchiveRisk]

	// SidebarCursor is the row the sidebar's keys act on (SidebarCursorRow), cursorIndex where it was, so a row that leaves passes the cursor to the one after it; SidebarSnoozeMenu is the workspace whose row's Snooze menu s opened, "" for none.
	SidebarCursor     *core.Signal[string]
	cursorIndex       int
	SidebarSnoozeMenu *core.Signal[string]

	// Inbox (Cindy task inbox): the PR watches that keep workspaces Working and the workspace whose custom snooze dialog is open.
	ChangeRequestWatches *core.Signal[[]protocol.ChangeRequestWatch]
	SnoozeCustomWS       *core.Signal[string]
	// SendLaterSession is the session whose composer's message gets a custom time in the open dialog, "" while it is closed.
	SendLaterSession *core.Signal[string]
	// LoopDraft is the loop the open dialog sets up, its SessionID "" while the dialog is closed.
	LoopDraft *core.Signal[LoopDraft]
	// SidebarFrozen is the sidebar layout held while a FreezeReason is on (FreezeSidebar), nil otherwise; freezeHeld is the reasons on, and frozenView what the sidebar showed when the layout was taken (sidebarView).
	SidebarFrozen *core.Signal[[]SidebarSection]
	freezeHeld    FreezeReason
	frozenView    string
	// FocusAttentionSlot is raised when AppState.OpenAttention lands on a session that waits on the user; the attention slot takes focus and lowers it.
	FocusAttentionSlot *core.Signal[bool]
	// FocusComposer is raised when the attention slot hands the keyboard back to the composer (attention.composer); the composer takes focus and lowers it.
	FocusComposer *core.Signal[bool]
	// StepPrompt is raised to go to another prompt of a conversation (chat.prompt.previous and .next); the conversation goes there and clears it.
	StepPrompt *core.Signal[PromptStep]

	// MoreOpen shows the compact layout's settings list (OpenSettings).
	MoreOpen *core.Signal[bool]
	// MoreDetailOpen shows a detail in the compact layout: a Settings section's page, a project's details in the list's place, or under NavStudio the company's orders.
	MoreDetailOpen *core.Signal[bool]
	// StudioOrder is the mission whose page shows while the orders do, or "" for their list.
	StudioOrder *core.Signal[string]
	// HostsOpen shows the compact layout's list of paired computers, and ComposeOpen the page of the tab bar's compose key, which starts with what ComposeTo names.
	HostsOpen   *core.Signal[bool]
	ComposeOpen *core.Signal[bool]
	ComposeTo   *core.Signal[ComposeTarget]
	// StaffID is the contact whose page shows under NavStudio in the compact layout (OpenContact), "" for none.
	StaffID *core.Signal[string]
	// Studio is the company state the compact layout's pages share (StudioFor), nil on a wide window.
	Studio *core.Signal[*StudioState]
	// PhoneColumns is set while the compact layout is wide enough to keep the tabs beside the pages they push.
	PhoneColumns *core.Signal[bool]
	// phoneTab, phoneRoutes and phoneDetail are the compact layout's root tab, the pages over it and the detail page on top (watchPhone). phoneTab tells of the tab chosen again too, which scrolls its page to the top.
	phoneTab    *core.Signal[MobileTab]
	phoneRoutes *core.Signal[[]PhoneRoute]
	phoneDetail *core.Signal[PhoneRoute]
	// FindInThread asks the compact layout's conversation to open its search, once it is the page on top.
	FindInThread *core.Signal[bool]

	OnboardingOpen *core.Signal[bool]
	OnboardingStep *core.Signal[int]
	ChangelogOpen  *core.Signal[bool]
	// KeymapNotice shows the old and new keys at the top of the What's New sheet while it is open after the update that changed them.
	KeymapNotice *core.Signal[bool]
	// OnboardingSteps lists the steps of the open wizard in order. It is the replay tour unless StartOnboarding chose others.
	OnboardingSteps *core.Signal[[]int]

	AddProjectOpen            *core.Signal[bool]
	AddProjectTab             *core.Signal[string]
	ProjectSuggestions        *core.Signal[[]protocol.ProjectSuggestion]
	ProjectSuggestionsLoading *core.Signal[bool]
	ProjectSuggestionsLoaded  *core.Signal[bool]
	// AddProjectRepo prefills the clone tab's repository, as a prompt link for a repository not added yet does.
	AddProjectRepo *core.Signal[string]
	// cloneParents is the folder the last clone on each host went into, by host.
	cloneParents *core.Persisted[map[string]string]

	// CommandFilesOnly opens the command center on workspace file search alone (Paseo command-center.files).
	CommandFilesOnly *core.Signal[bool]
	// CommandComposerOnly opens the command center on the composer's commands and the saved prompts alone, as Send's More… does.
	CommandComposerOnly *core.Signal[bool]
	// CommandWorkspacesOnly opens the command center on the workspaces alone, as the sidebar's search does.
	CommandWorkspacesOnly   *core.Signal[bool]
	history                 desktopHistory
	CanGoBack, CanGoForward *core.Signal[bool]
	TerminalDock            *core.Signal[string]
	TerminalHeight          *core.Signal[core.Points]
	PanePicker              *core.Signal[PaneKind]
	NewWorkspaceLaunch      *core.Signal[string]
	FocusMode               *core.Signal[bool]
	focusRestore            [2]bool

	DirtyClose       *core.Signal[*DirtyCloseRequest]
	ShortcutCapture  *core.Signal[string]
	OpenWindowWithWS func(workspaceID string)
	// EditorPlaces are where the files of the source editor were left, while the app runs.
	EditorPlaces map[EditorFile]EditorPlace

	sessions       map[string]*workspaceLayoutState
	pendingRestore map[string]bool
	// unreadFiles are the stored editor tabs whose files a workspace's host was not reached for. The layout keeps them until they are read (resumeRestore).
	unreadFiles map[string][]string
	// paneBefore is the pane TogglePane leaves when it shows another.
	paneBefore    PaneKind
	switching     bool
	preferSession map[string]string
	// undo takes back the last Done, Snooze or Archive while the toast that offers Undo shows (UndoLast); undoSeq numbers the steps, so a toast that closes ends only its own step's window.
	undo    func()
	undoSeq int
	// pendingWorktreeRemoval holds archived worktree workspaces whose directories are removed once their undo window passes.
	pendingWorktreeRemoval map[string]bool
}

func newShellUIState(cx *core.Scope, app *AppState) *ShellUIState {
	sh := &ShellUIState{
		app:                       app,
		SidebarGrouping:           core.NewPersisted(cx, "kaji.sidebarGrouping", "", core.PersistOptions{}),
		SidebarNested:             core.NewPersisted(cx, "kaji.sidebarNested", true, core.PersistOptions{}),
		SidebarShowBranch:         core.NewPersisted(cx, "kaji.sidebarShowBranch", true, core.PersistOptions{}),
		SidebarShowSource:         core.NewPersisted(cx, "kaji.sidebarShowSource", false, core.PersistOptions{}),
		SidebarMigrated:           core.NewPersisted(cx, "kaji.sidebarMigrated", false, core.PersistOptions{}),
		SidebarProjectHint:        core.NewPersisted(cx, "kaji.sidebarProjectHint", false, core.PersistOptions{}),
		CollapsedSections:         core.NewPersisted(cx, "kaji.sidebarCollapsed", []string(nil), core.PersistOptions{}),
		completions:               core.NewPersisted(cx, "kaji.completed", map[string]string{}, core.PersistOptions{}),
		removalsTold:              core.NewPersisted(cx, "kaji.worktreeRemovalsTold", map[string]string{}, core.PersistOptions{}),
		HiddenProvenance:          core.NewPersisted(cx, "kaji.sidebarHiddenProvenance", []string(nil), core.PersistOptions{}),
		ThemeVariant:              core.NewPersisted(cx, "kaji.themeVariant", "", core.PersistOptions{}),
		ShortcutsRebind:           core.NewSignal(cx, 0),
		QuickTask:                 core.NewSignalFunc[func()](cx, nil, nil),
		WindowPicture:             core.NewSignalFunc[func()](cx, nil, nil),
		SystemKeys:                core.NewSignalFunc[map[string]*core.HotKey](cx, nil, nil),
		ShortcutOverrides:         core.NewPersisted(cx, "kaji.shortcutOverrides", map[string]string(nil), core.PersistOptions{}),
		OnboardingCompleted:       core.NewPersisted(cx, "kaji.onboardingCompleted", false, core.PersistOptions{}),
		LastSeenRelease:           core.NewPersisted(cx, "kaji.lastSeenRelease", "", core.PersistOptions{}),
		KeymapNoticeSeen:          core.NewPersisted(cx, "kaji.keymapNoticeSeen", false, core.PersistOptions{}),
		WorkspaceLayouts:          core.NewPersisted(cx, "kaji.workspaceLayouts", map[string]WorkspaceLayout(nil), core.PersistOptions{}),
		WindowState:               core.NewPersisted(cx, windowStateKey, WindowState{}, core.PersistOptions{}),
		SelectedWorkspaceIDs:      core.NewSignalFunc(cx, []string(nil), nil),
		BulkArchiveRisks:          core.NewSignalFunc(cx, []ArchiveRisk(nil), nil),
		ArchiveConfirmRisk:        core.NewSignalFunc(cx, ArchiveRisk{}, nil),
		ChangeRequestWatches:      core.NewSignalFunc(cx, []protocol.ChangeRequestWatch(nil), nil),
		SidebarFrozen:             core.NewSignalFunc(cx, []SidebarSection(nil), nil),
		SidebarCursor:             core.NewSignal(cx, ""),
		SidebarSnoozeMenu:         core.NewSignal(cx, ""),
		SnoozeCustomWS:            core.NewSignal(cx, ""),
		SendLaterSession:          core.NewSignal(cx, ""),
		LoopDraft:                 core.NewSignal(cx, LoopDraft{}),
		FocusAttentionSlot:        core.NewSignal(cx, false),
		FocusComposer:             core.NewSignal(cx, false),
		StepPrompt:                core.NewSignal(cx, PromptStep{}),
		MoreOpen:                  core.NewSignal(cx, false),
		MoreDetailOpen:            core.NewSignal(cx, false),
		StudioOrder:               core.NewSignal(cx, ""),
		HostsOpen:                 core.NewSignal(cx, false),
		ComposeOpen:               core.NewSignal(cx, false),
		StaffID:                   core.NewSignal(cx, ""),
		ComposeTo:                 core.NewSignal(cx, ComposeTarget{}),
		Studio:                    core.NewSignal[*StudioState](cx, nil),
		phoneTab:                  core.NewSignalFunc(cx, MobileTabControl, nil),
		PhoneColumns:              core.NewSignal(cx, false),
		phoneRoutes:               core.NewSignalFunc(cx, []PhoneRoute(nil), slices.Equal[[]PhoneRoute]),
		FindInThread:              core.NewSignal(cx, false),
		phoneDetail:               core.NewSignal(cx, PhoneRoute{}),
		OnboardingOpen:            core.NewSignal(cx, false),
		OnboardingStep:            core.NewSignal(cx, OnboardingAppearance),
		OnboardingSteps:           core.NewSignalFunc(cx, onboardingReplay, slices.Equal[[]int]),
		ChangelogOpen:             core.NewSignal(cx, false),
		KeymapNotice:              core.NewSignal(cx, false),
		AddProjectOpen:            core.NewSignal(cx, false),
		AddProjectTab:             core.NewSignal(cx, AddProjectFolder),
		AddProjectRepo:            core.NewSignal(cx, ""),
		cloneParents:              core.NewPersisted(cx, "kaji.cloneParents", map[string]string{}, core.PersistOptions{}),
		ProjectSuggestions:        core.NewSignalFunc(cx, []protocol.ProjectSuggestion(nil), nil),
		ProjectSuggestionsLoading: core.NewSignal(cx, false),
		ProjectSuggestionsLoaded:  core.NewSignal(cx, false),
		CommandFilesOnly:          core.NewSignal(cx, false),
		CommandComposerOnly:       core.NewSignal(cx, false),
		CommandWorkspacesOnly:     core.NewSignal(cx, false),
		CanGoBack:                 core.NewSignal(cx, false),
		CanGoForward:              core.NewSignal(cx, false),
		TerminalDock:              core.NewSignal(cx, ""),
		TerminalHeight:            core.NewSignal(cx, core.Points(238)),
		PanePicker:                core.NewSignal(cx, PaneKind("")),
		NewWorkspaceLaunch:        core.NewSignal(cx, string(PaneChat)),
		FocusMode:                 core.NewSignal(cx, false),
		DirtyClose:                core.NewSignal[*DirtyCloseRequest](cx, nil),
		ShortcutCapture:           core.NewSignal(cx, ""),
		EditorPlaces:              map[EditorFile]EditorPlace{},
		sessions:                  map[string]*workspaceLayoutState{},
		pendingRestore:            map[string]bool{},
		unreadFiles:               map[string][]string{},
		preferSession:             map[string]string{},
		pendingWorktreeRemoval:    map[string]bool{},
	}
	if next, ok := migrateShortcutOverrides(sh.ShortcutOverrides.GetUntracked()); ok {
		_ = sh.ShortcutOverrides.Set(next)
	}
	sh.TaskFamily = core.NewMemoFunc(cx, func() TaskFamily {
		if app.ActiveNav.Get() != NavWorkspace || app.CompactLayout.Get() || !app.SidebarOpen.Get() || sh.SelectionActive() {
			return TaskFamily{}
		}
		return BuildTaskFamily(app.Sessions.Get(), app.SelectedSessionID.Get())
	}, nil)
	sh.completedSet = core.NewMemoFunc(cx, sh.computeCompletedSet, nil)
	sh.projectSections = core.NewMemoFunc(cx, sh.sidebarSectionsProject, nil)
	sh.inboxSections = core.NewMemoFunc(cx, sh.computeInboxSections, nil)
	sh.migrateSidebarModes(cx)
	sh.watchLayout(cx)
	sh.watchToolPanes(cx)
	sh.watchSidebarFreeze(cx)
	sh.watchPhone(cx)
	sh.watchDesktopNavigation(cx)
	return sh
}

// OpenComposerCommands opens the command center on the composer's commands and the saved prompts.
func (sh *ShellUIState) OpenComposerCommands() {
	sh.CommandFilesOnly.Set(false)
	sh.CommandWorkspacesOnly.Set(false)
	sh.CommandComposerOnly.Set(true)
	sh.app.CommandOpen.Set(true)
}

// OpenWorkspaceSearch opens the command center on the workspaces alone, archived ones included.
func (sh *ShellUIState) OpenWorkspaceSearch() {
	sh.CommandFilesOnly.Set(false)
	sh.CommandComposerOnly.Set(false)
	sh.CommandWorkspacesOnly.Set(true)
	sh.app.CommandOpen.Set(true)
}

// --- Sidebar sections ---

// GroupingNow is how the workspace list is grouped (tracked): as the user chose, else by status, or by project in the compact layout, whose Home already lists the same workspaces by status.
func (sh *ShellUIState) GroupingNow() string {
	if mode := sh.SidebarGrouping.Get(); mode != "" {
		return mode
	}
	if sh.app.CompactLayout.Get() {
		return SidebarGroupProject
	}
	return SidebarGroupStatus
}

// SectionCollapsed reports whether the sidebar section key is collapsed (tracked). The status list's Working, Snoozed and Done sections start collapsed, so for them a remembered key means expanded.
func (sh *ShellUIState) SectionCollapsed(key string) bool {
	listed := false
	for _, k := range sh.CollapsedSections.Get() {
		if k == key {
			listed = true
			break
		}
	}
	return listed != inboxCollapsedByDefault[key]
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
func (sh *ShellUIState) WorkspaceStatusBucket(wsID string, sessions []protocol.SessionSnapshot) string {
	bucket := "inactive"
	for _, a := range sessions {
		if a.WorkspaceID != wsID || a.Archived {
			continue
		}
		if protocol.SessionNeedsInput(a) {
			return "attention"
		}
		// A side chat's question or approval still calls for the user, but its runs are not the workspace's work.
		if a.SideChatOf != "" {
			continue
		}
		switch a.Status {
		case protocol.SessionStatusRunning, protocol.SessionStatusInitializing:
			bucket = "running"
		case protocol.SessionStatusIdle, protocol.SessionStatusError:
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
	sh.confirmRiskyThen(targets, sh.archiveRemovingWorktrees)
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
		act = sh.archiveRemovingWorktrees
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
		sh.ArchiveWorkspacesNow([]protocol.Workspace{w}, true, false)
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
			if cl == nil || !w.OwnsWorktree() {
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
					risks[i].Uncommitted = risks[i].Uncommitted || insp.UncommittedChanges
				}
			}()
		}
		wg.Wait()
		app.Scope.Post(func() { done(risks) })
	}()
}

// undoWindow is how long the toast of a Done, Snooze or Archive offers Undo; archived worktrees stay on disk until that toast closes (Paseo WORKSPACE_ARCHIVE_UNDO_WINDOW_MS).
var undoWindow = 5 * time.Second

// archiveTimeout is how long one workspace has to be archived.
const archiveTimeout = 30 * time.Second

// archiveRemovingWorktrees is ArchiveWorkspacesNow for the archives that offer no choice about the worktrees.
func (sh *ShellUIState) archiveRemovingWorktrees(targets []protocol.Workspace, force bool) {
	sh.ArchiveWorkspacesNow(targets, true, force)
}

// ArchiveWorkspacesNow archives the workspaces and offers an undo toast. With removeWorktrees the worktree directories are removed from disk, only once that toast closes without an undo, so Undo never brings back a workspace whose checkout is already gone.
func (sh *ShellUIState) ArchiveWorkspacesNow(targets []protocol.Workspace, removeWorktrees, force bool) {
	app := sh.app
	if len(targets) == 0 {
		return
	}
	cl := app.Client()
	if cl == nil {
		app.NotifyError(locales.DaemonNotConnected(app.Scope))
		return
	}
	host := app.ActiveHostID.GetUntracked()
	sh.ClearSelection()
	// The archived workspaces leave this list, and with them what comes after the open one.
	needs := slices.Clone(sh.untrackedNeedsOrder())
	go func() {
		var archived []protocol.Workspace
		var failures []string
		for _, w := range targets {
			ctx, cancel := context.WithTimeout(context.Background(), archiveTimeout)
			ws, err := cl.ArchiveWorkspace(ctx, w.ID, false, force)
			cancel()
			if err != nil {
				failures = append(failures, w.Title+": "+err.Error())
				continue
			}
			archived = append(archived, ws)
		}
		app.Scope.Post(func() {
			if len(failures) > 0 {
				app.NotifyError(strings.Join(failures, "\n"))
			}
			if len(archived) == 0 {
				return
			}
			var worktrees []protocol.Workspace
			for _, ws := range archived {
				if removeWorktrees && ws.OwnsWorktree() {
					worktrees = append(worktrees, ws)
					sh.pendingWorktreeRemoval[ws.ID] = true
				}
			}
			if app.ActiveHostID.GetUntracked() != host {
				// The workspaces of another computer have no place in the list of the one the app moved to meanwhile.
				sh.finishArchive(host, worktrees, force)
				return
			}
			ids := make([]string, 0, len(archived))
			for _, ws := range archived {
				app.upsertWorkspace(ws)
				sh.PurgeWorkspaceLayout(ws.ID)
				ids = append(ids, ws.ID)
			}
			sh.leaveArchived(ids, needs)
			title := locales.ShellArchivedCount(app.Scope, len(ids))
			if len(archived) == 1 {
				title = locales.ShellArchivedOne(app.Scope, archived[0].Title)
			}
			// The undo window closes with the toast that offers Undo, not on a separate timer: the toast's timeout pauses while the pointer is over it or the app is in the background, and a fixed timer would remove the worktree while Undo is still on screen.
			undone := false
			undo := func() {
				if !undone {
					undone = true
					sh.undoArchive(host, ids)
				}
			}
			seq := sh.offerUndo(undo)
			// The button takes back its own archive even when it is no longer the last step: closing the toast without that would delete the worktrees the user just asked to keep.
			app.Toasts.Show(ui.ToastContent{Title: title, Action: locales.ShellUndo(app.Scope), OnAction: func() {
				sh.closeUndo(seq)
				undo()
			}, Duration: undoWindow, OnClose: func() {
				sh.closeUndo(seq)
				if !undone {
					sh.finishArchive(host, worktrees, force)
				}
			}})
		})
	}()
}

// leaveArchived closes the tabs of the workspaces ids and, when one of them shows, opens the last tab left, else the workspace of needs, the ones that needed the user before the archive, that Done would go on to, else Home.
func (sh *ShellUIState) leaveArchived(ids, needs []string) {
	app := sh.app
	gone := func(id string) bool { return slices.Contains(ids, id) }
	tabs := slices.DeleteFunc(slices.Clone(app.OpenWorkspaceTabs.GetUntracked()), gone)
	app.OpenWorkspaceTabs.Set(tabs)
	cur := app.SelectedWorkspaceID.GetUntracked()
	if app.ActiveNav.GetUntracked() != NavWorkspace || !gone(cur) {
		return
	}
	next := ""
	if len(tabs) > 0 {
		next = tabs[len(tabs)-1]
	} else {
		next = nextNeeding(slices.DeleteFunc(needs, func(id string) bool { return id != cur && gone(id) }), cur)
	}
	if next == "" {
		app.ActiveNav.Set(NavHome)
		return
	}
	app.SelectWorkspace(next)
}

// finishArchive removes the worktrees of an archive on host whose undo window closed that are still archived, and says which it could not.
func (sh *ShellUIState) finishArchive(host string, worktrees []protocol.Workspace, force bool) {
	app := sh.app
	away := app.ActiveHostID.GetUntracked() != host
	archived := map[string]bool{}
	for _, w := range app.Workspaces.GetUntracked() {
		archived[w.ID] = w.Archived
	}
	var remove []protocol.Workspace
	for _, w := range worktrees {
		if sh.pendingWorktreeRemoval[w.ID] && (away || archived[w.ID]) {
			remove = append(remove, w)
		}
		delete(sh.pendingWorktreeRemoval, w.ID)
	}
	kept := func(w protocol.Workspace, message string) {
		app.showWorktreeRemovalFailure(host, w, protocol.WorktreeRemovalError{Message: message, Force: force})
	}
	cl := app.Client()
	if cl == nil || away {
		for _, w := range remove {
			kept(w, locales.DaemonNotConnected(app.Scope))
		}
		return
	}
	go func() {
		for _, w := range remove {
			ctx, cancel := context.WithTimeout(context.Background(), archiveTimeout)
			_, err := cl.ArchiveWorkspace(ctx, w.ID, true, force)
			cancel()
			if err != nil {
				app.Scope.Post(func() { kept(w, err.Error()) })
			}
		}
	}()
}

// undoArchive restores the workspaces ids an archive on host took away while its undo window is open (Paseo workspace.archive.undo).
func (sh *ShellUIState) undoArchive(host string, ids []string) {
	for _, id := range ids {
		delete(sh.pendingWorktreeRemoval, id)
	}
	if sh.app.ActiveHostID.GetUntracked() != host {
		sh.app.NotifyError(locales.DaemonNotConnected(sh.app.Scope))
		return
	}
	for _, id := range ids {
		sh.app.UnarchiveWorkspace(id)
	}
}

// offerUndo makes undo the step UndoLast takes back and returns the step's number for its toast.
func (sh *ShellUIState) offerUndo(undo func()) int {
	sh.undoSeq++
	sh.undo = undo
	return sh.undoSeq
}

// runUndo takes step seq back while it is still the last one.
func (sh *ShellUIState) runUndo(seq int) {
	if sh.undoSeq == seq {
		sh.UndoLast()
	}
}

// closeUndo ends step seq's undo window once its toast closes.
func (sh *ShellUIState) closeUndo(seq int) {
	if sh.undoSeq == seq {
		sh.undo = nil
	}
}

// UndoLast takes back the last Done, Snooze or Archive while its toast still offers Undo (workspace.archive.undo), and reports whether there was one.
func (sh *ShellUIState) UndoLast() bool {
	undo := sh.undo
	if undo == nil {
		return false
	}
	sh.undo = nil
	undo()
	return true
}

// SnoozeWorkspaces snoozes the workspaces until until, or until woken when indefinite, and offers to undo it: Undo, or mod+z while the toast shows, gives each back the snooze it had.
func (sh *ShellUIState) SnoozeWorkspaces(ids []string, until time.Time, indefinite bool) {
	app := sh.app
	prev := map[string]*time.Time{}
	title := ""
	for _, w := range app.Workspaces.GetUntracked() {
		if slices.Contains(ids, w.ID) {
			prev[w.ID] = w.SnoozedUntil
			title = w.Title
		}
	}
	if len(prev) == 0 {
		return
	}
	for id := range prev {
		app.SnoozeWorkspace(id, until, indefinite)
	}
	if len(prev) > 1 {
		title = locales.InboxSnoozedCount(app.Scope, len(prev))
	} else {
		title = locales.InboxSnoozedOne(app.Scope, title)
	}
	seq := sh.offerUndo(func() {
		for id, was := range prev {
			switch {
			case was == nil || !protocol.IsSnoozeIndefinite(was) && !was.After(time.Now()):
				app.WakeWorkspace(id)
			case protocol.IsSnoozeIndefinite(was):
				app.SnoozeWorkspace(id, time.Time{}, true)
			default:
				app.SnoozeWorkspace(id, *was, false)
			}
		}
	})
	app.Toasts.Show(ui.ToastContent{Title: title, Action: locales.ShellUndo(app.Scope), OnAction: func() { sh.runUndo(seq) }, Duration: undoWindow, OnClose: func() { sh.closeUndo(seq) }})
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

// RefreshProjectSuggestions asks the host for folders the user already ran sessions in.
func (sh *ShellUIState) RefreshProjectSuggestions() {
	app := sh.app
	cl := app.Client()
	if cl == nil || sh.ProjectSuggestionsLoading.GetUntracked() {
		return
	}
	sh.ProjectSuggestionsLoading.Set(true)
	host := app.ActiveHostID.GetUntracked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		resp, err := cl.ListProjectSuggestions(ctx, protocol.ProjectSuggestionsRequest{})
		app.Scope.Post(func() {
			if app.ActiveHostID.GetUntracked() != host {
				return
			}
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
	disconnected := func() {
		if done != nil {
			failed := make(map[string]string, len(paths))
			for _, path := range paths {
				failed[path] = locales.DaemonNotConnected(app.Scope)
			}
			done(failed)
		}
	}
	if cl == nil || len(paths) == 0 {
		disconnected()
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
			if app.Client() != cl {
				disconnected()
				return
			}
			for _, p := range added {
				app.upsertProject(p)
			}
			sh.dropSuggestions(paths, failed)
			if len(added) > 0 {
				if sh.OnboardingOpen.GetUntracked() {
					app.Home.SetProject(added[0].ID)
				}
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

// selectCreatedProject picks the project that the add project dialog made. A clone may take until long after the user stopped waiting for it, and then leaves the task they are writing by now in its project.
func (sh *ShellUIState) selectCreatedProject(p protocol.Project, waiting bool) {
	sh.app.upsertProject(p)
	onboarding := sh.OnboardingOpen.GetUntracked()
	if onboarding || waiting {
		sh.app.Home.SetProject(p.ID)
	}
	if !onboarding {
		sh.app.SelectedProjID.Set(p.ID)
	}
}

// CloneParent is the folder the last clone on the active host went into, "" for the host's default.
func (sh *ShellUIState) CloneParent() string {
	return sh.cloneParents.GetUntracked()[sh.app.ActiveHostID.GetUntracked()]
}

func (sh *ShellUIState) rememberCloneParent(host, dir string) {
	book := maps.Clone(sh.cloneParents.GetUntracked())
	if book == nil {
		book = map[string]string{}
	}
	book[host] = dir
	if err := sh.cloneParents.Set(book); err != nil {
		sh.app.NotifyError(err.Error())
	}
}

// CreateProjectFolder creates name inside parent on the host and adds it as a project (Paseo add-project-flow new-folder-tab). waiting reports whether the user still waits for it.
func (sh *ShellUIState) CreateProjectFolder(parent, name string, waiting func() bool, done func(err error)) {
	app := sh.app
	cl := app.Client()
	if cl == nil {
		if done != nil {
			done(errors.New(locales.DaemonNotConnected(app.Scope)))
		}
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := cl.CreateProjectDirectory(ctx, parent, name)
		app.Scope.Post(func() {
			if app.Client() != cl {
				err = errors.New(locales.DaemonNotConnected(app.Scope))
			}
			if err == nil && resp.Project != nil {
				sh.selectCreatedProject(*resp.Project, waiting())
				app.NotifyInfo(locales.ShellFolderCreated(app.Scope, resp.DirectoryPath))
			}
			if done != nil {
				done(err)
			}
		})
	}()
}

// CloneProject clones a GitHub repository on the host into a folder named after it inside parentDir (the home folder on the host when empty) and adds it as a project (Paseo add-project-flow clone-tab). waiting reports whether the user still waits for it.
func (sh *ShellUIState) CloneProject(repo, parentDir string, waiting func() bool, done func(err error)) {
	app := sh.app
	cl := app.Client()
	if cl == nil {
		if done != nil {
			done(errors.New(locales.DaemonNotConnected(app.Scope)))
		}
		return
	}
	targetDir := ""
	if parentDir != "" {
		targetDir = JoinHostPath(parentDir, RepoFolderName(repo))
	}
	host := app.ActiveHostID.GetUntracked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), protocol.GitCloneTimeout+time.Minute)
		defer cancel()
		path, proj, err := cl.CloneRepo(ctx, repo, targetDir, "https")
		app.Scope.Post(func() {
			if app.Client() != cl {
				err = errors.New(locales.DaemonNotConnected(app.Scope))
			}
			if err == nil {
				sh.rememberCloneParent(host, parentDir)
				if proj != nil {
					sh.selectCreatedProject(*proj, waiting())
				}
				app.NotifyInfo(locales.ShellClonedInto(app.Scope, path))
			}
			if done != nil {
				done(err)
			}
		})
	}()
}

// ImportProject makes a repository a project in a folder that the host chooses. waiting reports whether the user still waits for it.
func (sh *ShellUIState) ImportProject(repo string, waiting func() bool, done func(err error)) {
	app := sh.app
	cl := app.Client()
	if cl == nil {
		done(errors.New(locales.DaemonNotConnected(app.Scope)))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), protocol.GitCloneTimeout+time.Minute)
		defer cancel()
		resp, err := cl.ImportProject(ctx, protocol.ProjectImportRequest{Repo: repo})
		app.Scope.Post(func() {
			if app.Client() != cl {
				err = errors.New(locales.DaemonNotConnected(app.Scope))
			}
			if err == nil {
				sh.selectCreatedProject(resp.Project, waiting())
				if resp.Existing {
					app.NotifyInfo(locales.ShellImportExisting(app.Scope, resp.Project.Path))
				} else {
					app.NotifyInfo(locales.ShellClonedInto(app.Scope, resp.Project.Path))
				}
			}
			done(err)
		})
	}()
}

// --- Onboarding & changelog ---

// StartOnboarding opens the wizard on the first of steps.
func (sh *ShellUIState) StartOnboarding(steps []int) {
	if len(steps) == 0 {
		return
	}
	sh.OnboardingSteps.Set(steps)
	sh.OnboardingStep.Set(steps[0])
	sh.OnboardingOpen.Set(true)
}

// OnboardingCompanyOnly reports that the wizard sets up a new host's company for a client that finished onboarding before.
func (sh *ShellUIState) OnboardingCompanyOnly() bool {
	return slices.Equal(sh.OnboardingSteps.Get(), []int{OnboardingCompany})
}

// OnboardingPosition is the index of the current step in the open wizard, or -1 when the step is not one of its steps.
func (sh *ShellUIState) OnboardingPosition() int {
	return slices.Index(sh.OnboardingSteps.Get(), sh.OnboardingStep.Get())
}

// MoveOnboarding moves the wizard by delta steps and reports whether such a step exists.
func (sh *ShellUIState) MoveOnboarding(delta int) bool {
	steps := sh.OnboardingSteps.GetUntracked()
	i := slices.Index(steps, sh.OnboardingStep.GetUntracked()) + delta
	if i < 0 || i >= len(steps) {
		return false
	}
	sh.OnboardingStep.Set(steps[i])
	return true
}

// FinishOnboarding closes the wizard. The company-only wizard leaves the client's onboarding and release notes as they were; any other wizard completes onboarding (CompleteOnboarding).
func (sh *ShellUIState) FinishOnboarding(latestRelease string) {
	if !sh.OnboardingCompanyOnly() {
		sh.CompleteOnboarding(latestRelease)
		return
	}
	sh.closeOnboarding()
}

// CompleteOnboarding closes the wizard and remembers it on this client (Paseo onboarding completion is stored per client). A user who starts here learns the current keys, so the What's New comparison with older ones never shows.
func (sh *ShellUIState) CompleteOnboarding(latestRelease string) {
	_ = sh.OnboardingCompleted.Set(true)
	_ = sh.KeymapNoticeSeen.Set(true)
	if latestRelease != "" {
		_ = sh.LastSeenRelease.Set(latestRelease)
	}
	sh.closeOnboarding()
}

// closeOnboarding closes the wizard and leaves it ready for the replay tour.
func (sh *ShellUIState) closeOnboarding() {
	sh.OnboardingOpen.Set(false)
	sh.OnboardingSteps.Set(onboardingReplay)
	sh.OnboardingStep.Set(OnboardingAppearance)
}

// OpenWhatsNew opens the what's-new sheet after an update: when newer says a release the user has not seen is out, and with the comparison of the changed keys on top whenever it is due (KeymapNoticeDue) and keyboard says the device has the keyboard shortcuts at hand. Without one the comparison stays unseen, so a desktop on the same storage still shows it.
func (sh *ShellUIState) OpenWhatsNew(newer, keyboard bool) {
	keys := keyboard && sh.KeymapNoticeDue()
	if !keys && !newer {
		return
	}
	sh.KeymapNotice.Set(keys)
	sh.ChangelogOpen.Set(true)
}

// CloseChangelog closes the what's-new sheet and marks latestRelease, and the key comparison it showed, as seen.
func (sh *ShellUIState) CloseChangelog(latestRelease string) {
	if latestRelease != "" {
		_ = sh.LastSeenRelease.Set(latestRelease)
	}
	if sh.KeymapNotice.GetUntracked() {
		_ = sh.KeymapNoticeSeen.Set(true)
		sh.KeymapNotice.Set(false)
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

// ResumeCommand returns the CLI command that resumes the session's provider session, or "" when it has none (Paseo utils/provider-command-templates.ts).
func ResumeCommand(a protocol.SessionSnapshot) string {
	if a.Persistence == nil || a.Persistence.ProviderSessionID == "" {
		return ""
	}
	sid := a.Persistence.ProviderSessionID
	switch a.Provider {
	case "codex":
		return "codex resume " + sid
	case "claude":
		return "claude --resume " + sid
	case protocol.EveryAPIClaudeProviderID:
		return "everyapi use claude -- --resume " + sid
	case protocol.EveryAPICodexProviderID:
		return "everyapi use codex -- resume " + sid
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
