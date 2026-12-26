package state

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// WorkspaceLayout is the part of a workspace's tab layout that survives restarts, stored per host and workspace (Paseo stores-workspace-layout-store under a server:workspace persistence key).
type WorkspaceLayout struct {
	ActivePane PaneKind `json:"activePane,omitempty"`
	SplitPane  PaneKind `json:"splitPane,omitempty"`
	OpenFiles  []string `json:"openFiles,omitempty"`
	ActiveFile string   `json:"activeFile,omitempty"`
	// SideChat is the side chat a PaneSideChat split shows.
	SideChat string `json:"sideChat,omitempty"`
	// SplitSession is the session a PaneSessionChat split shows; SplitRatio is the split pane's share of the pane row, 0 for an even split.
	SplitSession string  `json:"splitSession,omitempty"`
	SplitRatio   float64 `json:"splitRatio,omitempty"`
	// ToolPanes are the tool panes opened in the workspace (AppState.OpenToolPanes).
	ToolPanes []PaneKind `json:"toolPanes,omitempty"`
	// Terminals is the arrangement of the terminal tabs and their splits (AppState.TerminalLayout).
	Terminals *workspace.Layout `json:"terminals,omitempty"`
}

// workspaceSession is everything a workspace shows while the app runs, kept when the user switches away so its unsaved editor tabs, composer draft and panes come back as they were.
type workspaceLayoutState struct {
	layout          WorkspaceLayout
	layoutStored    bool
	layoutHost      string
	layoutKey       string
	openFiles       []OpenFileTab
	openFilePath    string
	openFileLang    string
	openFileContent string
	openFileOrig    string
	selectedDiff    string
	activeTerminal  string
	attachments     []protocol.SessionAttachment
	draft           string
	sessionID       string
}

// DirtyCloseRequest asks to confirm closing editor tabs that have unsaved edits.
type DirtyCloseRequest struct {
	Paths []string
	Dirty []string
}

func (sh *ShellUIState) layoutKey(wsID string) string {
	return sh.app.ActiveHostID.GetUntracked() + ":" + wsID
}

// watchLayout writes the selected workspace's layout whenever its panes or open files change.
func (sh *ShellUIState) watchLayout(cx *core.Scope) {
	app := sh.app
	cx.Effect(func() {
		active := app.ActivePane.Get()
		split := app.SplitPane.Get()
		tabs := app.OpenFiles.Get()
		cur := app.OpenFilePath.Get()
		sideChat := app.SideChatID.Get()
		splitSession := app.SplitSessionID.Get()
		ratio := app.SplitRatio.Get()
		tools := app.OpenToolPanes.Get()
		terminals := app.TerminalLayout.Get()
		cx.Untrack(func() {
			wsID := app.SelectedWorkspaceID.GetUntracked()
			if wsID == "" || sh.switching || sh.pendingRestore[wsID] {
				return
			}
			sh.storeLayout(wsID, WorkspaceLayout{ActivePane: active, SplitPane: split, OpenFiles: sh.layoutFiles(wsID, tabs), ActiveFile: cur, SideChat: sideChat, SplitSession: splitSession, SplitRatio: ratio, ToolPanes: tools, Terminals: terminals})
		})
	})
}

// layoutFiles are the paths of workspace wsID's editor tabs, with those that wait to be read.
func (sh *ShellUIState) layoutFiles(wsID string, tabs []OpenFileTab) []string {
	paths := make([]string, 0, len(tabs)+len(sh.unreadFiles[wsID]))
	for _, t := range tabs {
		paths = append(paths, t.Path)
	}
	if unread := sh.unreadFiles[wsID]; len(unread) > 0 {
		// One that was opened by hand meanwhile is a tab like any other.
		sh.unreadFiles[wsID] = slices.DeleteFunc(slices.Clone(unread), func(p string) bool { return slices.Contains(paths, p) })
		paths = append(paths, sh.unreadFiles[wsID]...)
	}
	return paths
}

func (sh *ShellUIState) storeLayout(wsID string, l WorkspaceLayout) {
	sh.storeLayoutWithKey(sh.layoutKey(wsID), l)
}

func (sh *ShellUIState) storeLayoutWithKey(key string, l WorkspaceLayout) {
	cur := core.Untracked(sh.app.Scope, sh.WorkspaceLayouts.Get)
	if old, ok := cur[key]; ok && sameLayout(old, l) {
		return
	}
	next := make(map[string]WorkspaceLayout, len(cur)+1)
	for k, v := range cur {
		next[k] = v
	}
	next[key] = l
	_ = sh.WorkspaceLayouts.Set(next)
}

func sameLayout(a, b WorkspaceLayout) bool {
	return a.ActivePane == b.ActivePane && a.SplitPane == b.SplitPane && a.ActiveFile == b.ActiveFile && a.SideChat == b.SideChat && a.SplitSession == b.SplitSession && a.SplitRatio == b.SplitRatio &&
		slices.Equal(a.OpenFiles, b.OpenFiles) && slices.Equal(a.ToolPanes, b.ToolPanes) && sameTerminalLayout(a.Terminals, b.Terminals)
}

// PurgeWorkspaceLayout forgets an archived workspace's tabs, as Paseo's purgeWorkspace does.
func (sh *ShellUIState) PurgeWorkspaceLayout(wsID string) {
	delete(sh.sessions, wsID)
	delete(sh.preferSession, wsID)
	key := sh.layoutKey(wsID)
	cur := core.Untracked(sh.app.Scope, sh.WorkspaceLayouts.Get)
	if _, ok := cur[key]; !ok {
		return
	}
	next := make(map[string]WorkspaceLayout, len(cur))
	for k, v := range cur {
		if k != key {
			next[k] = v
		}
	}
	_ = sh.WorkspaceLayouts.Set(next)
}

// saveWorkspaceSession keeps what workspace wsID shows before the app switches away from it. SelectWorkspace calls it before clearing the workspace-scoped signals.
func (sh *ShellUIState) saveWorkspaceSession(wsID string) {
	sh.switching = true
	if wsID == "" {
		return
	}
	app := sh.app
	tabs := app.OpenFiles.GetUntracked()
	paths := sh.layoutFiles(wsID, tabs)
	layout := WorkspaceLayout{
		ActivePane:   app.ActivePane.GetUntracked(),
		SplitPane:    app.SplitPane.GetUntracked(),
		OpenFiles:    paths,
		ActiveFile:   app.OpenFilePath.GetUntracked(),
		SideChat:     app.SideChatID.GetUntracked(),
		SplitSession: app.SplitSessionID.GetUntracked(),
		SplitRatio:   app.SplitRatio.GetUntracked(),
		ToolPanes:    app.OpenToolPanes.GetUntracked(),
		Terminals:    app.TerminalLayout.GetUntracked(),
	}
	var openFilesCopy []OpenFileTab
	if len(tabs) > 0 {
		openFilesCopy = append([]OpenFileTab(nil), tabs...)
	}
	att := app.PendingAttachments.GetUntracked()
	var attCopy []protocol.SessionAttachment
	if len(att) > 0 {
		attCopy = append([]protocol.SessionAttachment(nil), att...)
	}
	sess := sh.sessions[wsID]
	var prevLayout WorkspaceLayout
	var prevStored bool
	var prevHost, prevKey string
	if sess == nil {
		sess = &workspaceLayoutState{}
		sh.sessions[wsID] = sess
	} else {
		prevLayout = sess.layout
		prevStored = sess.layoutStored
		prevHost = sess.layoutHost
		prevKey = sess.layoutKey
	}
	host := app.ActiveHostID.GetUntracked()
	if !prevStored || prevHost != host {
		prevKey = host + ":" + wsID
		prevHost = host
		prevStored = false
	}
	*sess = workspaceLayoutState{
		layout:          layout,
		layoutStored:    prevStored,
		layoutHost:      prevHost,
		layoutKey:       prevKey,
		openFiles:       openFilesCopy,
		openFilePath:    app.OpenFilePath.GetUntracked(),
		openFileLang:    app.OpenFileLang.GetUntracked(),
		openFileContent: app.OpenFileContent.GetUntracked(),
		openFileOrig:    app.OpenFileOriginal.GetUntracked(),
		selectedDiff:    app.SelectedDiffPath.GetUntracked(),
		activeTerminal:  app.ActiveTerminalID.GetUntracked(),
		attachments:     attCopy,
		draft:           app.ComposerDraft.GetUntracked(),
		sessionID:       app.SelectedSessionID.GetUntracked(),
	}
	if !sh.pendingRestore[wsID] && (!prevStored || !sameLayout(prevLayout, layout)) {
		sh.storeLayoutWithKey(prevKey, layout)
		sess.layoutStored = true
	}
}

// restoreWorkspaceSession brings back what workspace wsID showed when the user left it, or its persisted layout from an earlier launch, after SelectWorkspace cleared the previous workspace's signals.
func (sh *ShellUIState) restoreWorkspaceSession(wsID string) {
	defer func() { sh.switching = false }()
	app := sh.app
	app.ComposerDraft.Set("")
	app.TaskDrawer.Set("")
	if sess, ok := sh.sessions[wsID]; ok {
		if len(sess.openFiles) > 0 || len(app.OpenFiles.GetUntracked()) > 0 {
			app.OpenFiles.Set(sess.openFiles)
		}
		app.OpenFilePath.Set(sess.openFilePath)
		app.OpenFileLang.Set(sess.openFileLang)
		app.OpenFileContent.Set(sess.openFileContent)
		app.OpenFileOriginal.Set(sess.openFileOrig)
		// The files may have changed while nobody watched them.
		app.resubscribeOpenFiles()
		app.SelectedDiffPath.Set(sess.selectedDiff)
		app.ActiveTerminalID.Set(sess.activeTerminal)
		if len(sess.attachments) > 0 || len(app.PendingAttachments.GetUntracked()) > 0 {
			app.PendingAttachments.Set(sess.attachments)
		}
		app.ComposerDraft.Set(sess.draft)
		sh.applyPanes(sess.layout)
		if sess.sessionID != "" {
			sh.preferSession[wsID] = sess.sessionID
		}
		sh.resumeRestore(wsID)
		return
	}
	layouts := core.Untracked(app.Scope, sh.WorkspaceLayouts.Get)
	l, ok := layouts[sh.layoutKey(wsID)]
	if !ok {
		sh.applyPanes(WorkspaceLayout{})
		return
	}
	sh.applyPanes(l)
	if len(l.OpenFiles) > 0 {
		sh.reopenFiles(wsID, l)
	}
}

func (sh *ShellUIState) applyPanes(l WorkspaceLayout) {
	// A layout saved before tool panes were tracked has them only as the shown panes.
	// Restore only supported documents, retaining the first occurrence of each tab.
	tools := withShownToolPanes(nil, l.ToolPanes...)

	active := l.ActivePane
	if active == "" || sh.app.CompactLayout.GetUntracked() {
		active = PaneChat
	}

	split := l.SplitPane
	// A side chat archived or deleted while the workspace was away leaves nothing to show.
	if split == PaneSideChat && !sh.liveSideChat(l.SideChat) {
		split = ""
	}
	// So does a session archived or gone; the split keeps a session of another workspace.
	if split == PaneSessionChat && !splitCandidate(sh.app.sessionUntracked(l.SplitSession)) {
		split = ""
	}
	if !sameTerminalLayout(sh.app.TerminalLayout.GetUntracked(), l.Terminals) {
		sh.app.TerminalLayout.Set(l.Terminals)
	}
	sh.app.SplitRatio.Set(l.SplitRatio)
	if split == PaneSessionChat {
		sh.app.SplitSessionID.Set(l.SplitSession)
		sh.app.LoadTimeline(l.SplitSession)
	} else {
		sh.app.SplitSessionID.Set("")
	}
	nextTools := withShownToolPanes(tools, active, split)
	// Publish the three signals together so the previous workspace’s split can never be reopened in this one.
	sh.app.Scope.Batch(func() {
		sh.app.ActivePane.Set(active)
		sh.app.SplitPane.Set(split)
		if !slices.Equal(sh.app.OpenToolPanes.GetUntracked(), nextTools) {
			sh.app.OpenToolPanes.Set(nextTools)
		}
	})
	if split == PaneSideChat {
		sh.app.SideChatID.Set(l.SideChat)
		sh.app.LoadTimeline(l.SideChat)
	} else {
		sh.app.SideChatID.Set("")
	}
}

func (sh *ShellUIState) liveSideChat(id string) bool {
	a := sh.app.sessionUntracked(id)
	return a != nil && a.SideChatOf != "" && !a.Archived
}

// reopenFiles loads a persisted layout's editor tabs from the host, beside those that are open, without moving the user to the editor.
func (sh *ShellUIState) reopenFiles(wsID string, l WorkspaceLayout) {
	app := sh.app
	// Until the files are read the stored layout stays as it is, also while the host is away.
	sh.pendingRestore[wsID] = true
	cl := app.Client()
	var cwd string
	for _, w := range app.Workspaces.GetUntracked() {
		if w.ID == wsID {
			cwd = w.Cwd
		}
	}
	if cl == nil || cwd == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		tabs := make([]OpenFileTab, 0, len(l.OpenFiles))
		var unread []string
		for _, p := range l.OpenFiles {
			res, err := cl.ReadFile(ctx, cwd, p)
			if err != nil {
				// A file the host cannot read is gone, and its tab with it. One it was not reached for is not.
				if ctx.Err() != nil || errors.Is(err, client.ErrConnectionLost) {
					unread = append(unread, p)
				}
				continue
			}
			tabs = append(tabs, openFileTabFrom(res))
		}
		app.Scope.Post(func() {
			if app.Client() != cl || app.ConnStatus.GetUntracked() == "disconnected" || app.SelectedWorkspaceID.GetUntracked() != wsID {
				// They are read again with the next connection, or when the workspace is opened again.
				return
			}
			delete(sh.pendingRestore, wsID)
			sh.unreadFiles[wsID] = unread
			open := app.OpenFiles.GetUntracked()
			tabs = slices.DeleteFunc(tabs, func(t OpenFileTab) bool {
				return slices.ContainsFunc(open, func(o OpenFileTab) bool { return o.Path == t.Path })
			})
			app.OpenFiles.Set(append(slices.Clone(open), tabs...))
			active := tabs
			if len(open) > 0 {
				active = nil
			}
			for _, t := range tabs {
				if t.Path == l.ActiveFile && len(open) == 0 {
					active = []OpenFileTab{t}
				}
			}
			if len(active) > 0 {
				t := active[len(active)-1]
				app.OpenFilePath.Set(t.Path)
				app.OpenFileLang.Set(t.Language)
				app.OpenFileContent.Set(t.Content)
				app.OpenFileOriginal.Set(t.Original)
			}
			for _, t := range tabs {
				app.subscribeOpenFile(cl, cwd, t.Path)
			}
		})
	}()
}

// resumeRestore reopens the files of workspace wsID that could not be read before.
func (sh *ShellUIState) resumeRestore(wsID string) {
	if sh.pendingRestore[wsID] {
		sh.reopenFiles(wsID, core.Untracked(sh.app.Scope, sh.WorkspaceLayouts.Get)[sh.layoutKey(wsID)])
	} else if unread := sh.unreadFiles[wsID]; len(unread) > 0 {
		sh.reopenFiles(wsID, WorkspaceLayout{OpenFiles: unread})
	}
}

// preferredSession returns the session the workspace showed when the user left it, if it is still there.
func (sh *ShellUIState) preferredSession(wsID string) string {
	id := sh.preferSession[wsID]
	delete(sh.preferSession, wsID)
	if id == "" {
		return ""
	}
	for _, a := range sh.app.Sessions.GetUntracked() {
		if a.ID == id && a.WorkspaceID == wsID && !a.Archived {
			return id
		}
	}
	return ""
}

// --- Workspace document tabs ---

// ToolPane reports whether the workspace shows k as a closable tab once opened.
func ToolPane(k PaneKind) bool {
	switch k {
	case PaneDesign, PaneDiff, PaneGit, PaneTerminal, PaneEditor, PaneBrowser, PaneScripts, PaneRepository, PaneDeploy, PaneCanvas:
		return true
	}
	return false
}

// withShownToolPanes returns open with the tool panes among shown added at its end, in their order; open itself when none is new.
func withShownToolPanes(open []PaneKind, shown ...PaneKind) []PaneKind {
	next := open
	for _, k := range shown {
		if ToolPane(k) && !slices.Contains(next, k) {
			next = append(slices.Clip(next), k)
		}
	}
	return next
}

// watchToolPanes opens a tool pane's tab as it shows, in the main view or the split, whichever way it was opened: the new-tab menu, a key, the command center or a link.
func (sh *ShellUIState) watchToolPanes(cx *core.Scope) {
	app := sh.app
	cx.Effect(func() {
		active, split := app.ActivePane.Get(), app.SplitPane.Get()
		cx.Untrack(func() {
			open := app.OpenToolPanes.Get()
			if next := withShownToolPanes(open, active, split); len(next) != len(open) {
				app.OpenToolPanes.Set(next)
			}
		})
	})
}

// CloseToolPane closes tool pane k's tab; the main view goes back to the chat if it showed k, and the split closes if it did.
func (sh *ShellUIState) CloseToolPane(k PaneKind) {
	app := sh.app
	app.OpenToolPanes.Set(slices.DeleteFunc(slices.Clone(app.OpenToolPanes.GetUntracked()), func(p PaneKind) bool { return p == k }))
	if app.SplitPane.GetUntracked() == k {
		app.SplitPane.Set("")
	}
	if app.ActivePane.GetUntracked() == k {
		app.ActivePane.Set(PaneChat)
	}
}

// TogglePane shows pane k in the workspace view, or, when it already shows there, goes back to the pane shown before it (pane.review.toggle, pane.terminal.toggle): the chat when that pane is gone or its tab was closed.
func (sh *ShellUIState) TogglePane(k PaneKind) bool {
	app := sh.app
	if app.SelectedWorkspaceID.GetUntracked() == "" {
		return false
	}
	cur := app.ActivePane.GetUntracked()
	if app.ActiveNav.GetUntracked() != NavWorkspace || cur != k {
		app.ActiveNav.Set(NavWorkspace)
		sh.paneBefore = cur
		app.ActivePane.Set(k)
		return true
	}
	back := sh.paneBefore
	if back == "" || back == k || (ToolPane(back) && !slices.Contains(app.OpenToolPanes.GetUntracked(), back)) {
		back = PaneChat
	}
	app.ActivePane.Set(back)
	return true
}

// --- Editor tab commands (Paseo workspace-tabs/close/internal/bulk.ts) ---

// RequestCloseFiles closes editor tabs, asking first when any has unsaved edits.
func (sh *ShellUIState) RequestCloseFiles(paths []string) {
	if len(paths) == 0 {
		return
	}
	want := map[string]bool{}
	for _, p := range paths {
		want[p] = true
	}
	var dirty []string
	for _, t := range sh.app.OpenFiles.GetUntracked() {
		if want[t.Path] && t.Dirty() {
			dirty = append(dirty, t.Path)
		}
	}
	if len(dirty) > 0 {
		sh.DirtyClose.Set(&DirtyCloseRequest{Paths: paths, Dirty: dirty})
		return
	}
	sh.closeFiles(paths)
}

// ConfirmDirtyClose discards the unsaved edits of the pending request and closes its tabs.
func (sh *ShellUIState) ConfirmDirtyClose() {
	req := sh.DirtyClose.GetUntracked()
	sh.DirtyClose.Set(nil)
	if req != nil {
		sh.closeFiles(req.Paths)
	}
}

func (sh *ShellUIState) closeFiles(paths []string) {
	for _, p := range paths {
		sh.app.CloseOpenFile(p)
	}
}

// FileTabsBeside returns the open editor tabs other than path: those before it, those after it, or all others, for close left/right/others.
func (sh *ShellUIState) FileTabsBeside(path, side string) []string {
	tabs := sh.app.OpenFiles.GetUntracked()
	ids := make([]string, len(tabs))
	for i, t := range tabs {
		ids[i] = t.Path
	}
	return sideOf(ids, path, side)
}

// WorkspaceTabsBeside is FileTabsBeside for the open workspace tab bar.
func (sh *ShellUIState) WorkspaceTabsBeside(wsID, side string) []string {
	return sideOf(sh.app.OpenWorkspaceTabs.GetUntracked(), wsID, side)
}

func sideOf(ids []string, id, side string) []string {
	idx := -1
	for i, v := range ids {
		if v == id {
			idx = i
		}
	}
	if idx < 0 {
		return nil
	}
	var out []string
	for i, v := range ids {
		switch {
		case side == "left" && i < idx, side == "right" && i > idx, side == "others" && i != idx:
			out = append(out, v)
		}
	}
	return out
}

// CloseWorkspaceTabs closes several workspace tabs at once.
func (sh *ShellUIState) CloseWorkspaceTabs(ids []string) {
	for _, id := range ids {
		sh.app.CloseWorkspaceTab(id)
	}
}

// NavigateWorkspaceTab moves delta tabs along the open workspace tab bar, wrapping around (Paseo workspace.tab.navigate.relative).
func (sh *ShellUIState) NavigateWorkspaceTab(delta int) {
	tabs := sh.app.OpenWorkspaceTabs.GetUntracked()
	if len(tabs) == 0 {
		return
	}
	cur := sh.app.SelectedWorkspaceID.GetUntracked()
	idx := 0
	for i, id := range tabs {
		if id == cur {
			idx = i
		}
	}
	sh.app.SelectWorkspace(tabs[((idx+delta)%len(tabs)+len(tabs))%len(tabs)])
}

// NavigateWorkspace moves delta workspaces along ordered, the sidebar's visible order (Paseo workspace.navigate.relative).
func (sh *ShellUIState) NavigateWorkspace(ordered []string, delta int) {
	if len(ordered) == 0 {
		return
	}
	cur := sh.app.SelectedWorkspaceID.GetUntracked()
	idx := -1
	for i, id := range ordered {
		if id == cur {
			idx = i
		}
	}
	if idx < 0 {
		if delta > 0 {
			idx = -1
		} else {
			idx = 0
		}
	}
	sh.app.SelectWorkspace(ordered[((idx+delta)%len(ordered)+len(ordered))%len(ordered)])
}

// NavigateFileTab moves delta tabs along the open editor tabs.
func (sh *ShellUIState) NavigateFileTab(delta int) {
	tabs := sh.app.OpenFiles.GetUntracked()
	if len(tabs) == 0 {
		return
	}
	cur := sh.app.OpenFilePath.GetUntracked()
	idx := 0
	for i, t := range tabs {
		if t.Path == cur {
			idx = i
		}
	}
	sh.app.SwitchOpenFile(tabs[((idx+delta)%len(tabs)+len(tabs))%len(tabs)].Path)
}
