package state

import (
	"context"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// The sidebar's keys (state.ScopeList): j and k move a cursor over its rows, the other list keys act on the cursor's row, and mod+1 to mod+9 open the rows in the order shown (workspace.jump.N).

// Storage keys of the sidebar's two modes before they became one list grouped by status (migrateSidebarModes).
const (
	legacySidebarModeKey  = "kaji.sidebarMode"
	legacySidebarGroupKey = "kaji.sidebarGroupMode"
	legacySidebarInbox    = "inbox"
)

// migrateSidebarModes folds the sidebar's list and inbox modes into the one list, once: everyone lands on the status grouping, and a user of the workspace list, who saw the workspaces by project, is offered grouping by project once (SidebarProjectHint). A fresh install, which never chose a mode nor finished onboarding, is offered nothing.
func (sh *ShellUIState) migrateSidebarModes(cx *core.Scope) {
	if sh.SidebarMigrated.GetUntracked() {
		return
	}
	st := cx.Storage()
	_, hadMode := st.GetItem(legacySidebarModeKey)
	_, hadGroup := st.GetItem(legacySidebarGroupKey)
	mode := core.NewPersisted(cx, legacySidebarModeKey, "", core.PersistOptions{}).GetUntracked()
	if mode != legacySidebarInbox && (hadMode || hadGroup || sh.OnboardingCompleted.GetUntracked()) {
		_ = sh.SidebarProjectHint.Set(true)
	}
	st.RemoveItem(legacySidebarModeKey)
	st.RemoveItem(legacySidebarGroupKey)
	_ = sh.SidebarMigrated.Set(true)
}

// AnswerProjectHint closes the offer to group by project, grouping by project when accepted.
func (sh *ShellUIState) AnswerProjectHint(accept bool) {
	if accept {
		_ = sh.SidebarGrouping.Set(SidebarGroupProject)
	}
	_ = sh.SidebarProjectHint.Set(false)
}

// SidebarCursorRow is the workspace row the sidebar's keys act on (tracked): the cursor's row; once that row left the list, the row now where it was; before the keys moved, the open workspace's row, else the first row; "" for an empty list.
func (sh *ShellUIState) SidebarCursorRow() string {
	order := sh.VisibleWorkspaceOrder()
	if len(order) == 0 {
		return ""
	}
	if cur := sh.SidebarCursor.Get(); cur != "" {
		if slices.Contains(order, cur) {
			return cur
		}
		return order[min(sh.cursorIndex, len(order)-1)]
	}
	app := sh.app
	if sel := app.SelectedWorkspaceID.Get(); app.ActiveNav.Get() == NavWorkspace && slices.Contains(order, sel) {
		return sel
	}
	return order[0]
}

// moveSidebarCursor moves the cursor delta rows, and reports whether there was a row there.
func (sh *ShellUIState) moveSidebarCursor(from string, delta int) bool {
	order := core.Untracked(sh.app.Scope, sh.VisibleWorkspaceOrder)
	i := slices.Index(order, from) + delta
	if i < 0 || i >= len(order) {
		return false
	}
	sh.cursorIndex = i
	sh.SidebarCursor.Set(order[i])
	return true
}

// RunSidebarKey performs list action id (shortcuts_list.go) on the sidebar's cursor row, or on the selected rows when the cursor is among them, and reports whether it applied: the sidebar binds the list's keys to it while its list has the keyboard focus.
func (sh *ShellUIState) RunSidebarKey(id string) bool {
	app := sh.app
	wsID := core.Untracked(app.Scope, sh.SidebarCursorRow)
	if wsID == "" {
		return false
	}
	targets := []string{wsID}
	if sel := sh.SelectedWorkspaceIDs.GetUntracked(); slices.Contains(sel, wsID) {
		targets = slices.Clone(sel)
	}
	w := app.workspaceByID(wsID)
	if w == nil {
		return false
	}
	// An archived row, under Done, takes neither Snooze, Mute, Done nor Archive, as its menu offers none of them: a Snooze menu asked for there would have no row to open on, and would open once the workspace came back. Done and Archive still take a selection the row is part of.
	if w.Archived {
		switch id {
		case "list.snooze", "list.mute":
			return false
		case "list.done", "list.archive":
			if len(targets) == 1 {
				return false
			}
		}
	}
	switch id {
	case "list.down":
		return sh.moveSidebarCursor(wsID, 1)
	case "list.up":
		return sh.moveSidebarCursor(wsID, -1)
	case "list.open":
		app.OpenAttention(wsID)
	case "list.done":
		sh.DoneWorkspaces(targets)
	case "list.snooze":
		sh.SidebarSnoozeMenu.Set(wsID)
	case "list.pin":
		sh.TogglePin(wsID)
	case "list.mute":
		app.SetWorkspaceMute(wsID, !w.IsMuted(time.Now()), nil)
	case "list.rename":
		app.RenameWorkspaceID.Set(wsID)
	case "list.archive":
		if len(targets) > 1 {
			sh.RequestArchiveWorkspaces(targets)
			return true
		}
		sh.ConfirmArchiveWorkspace(*w, false)
	case "list.select":
		sh.ToggleWorkspaceSelected(wsID)
	default:
		return false
	}
	return true
}

// DoneWorkspaces is Done on the workspaces: one goes through DoneWorkspace, several archive in one step that one Undo takes back, those an automation still works on only marked read.
func (sh *ShellUIState) DoneWorkspaces(ids []string) {
	if len(ids) == 1 {
		sh.DoneWorkspace(ids[0])
		return
	}
	automated := sh.automatedUntracked()
	var archive []string
	for _, id := range ids {
		if automated[id] {
			sh.app.MarkWorkspaceRead(id)
		} else {
			archive = append(archive, id)
		}
	}
	sh.RequestArchiveWorkspaces(archive)
}

// ToggleWorkspaceSelected adds the workspace to the sidebar selection or takes it out, entering select mode with the first.
func (sh *ShellUIState) ToggleWorkspaceSelected(wsID string) {
	cur := sh.SelectedWorkspaceIDs.GetUntracked()
	if i := slices.Index(cur, wsID); i >= 0 {
		sh.SelectedWorkspaceIDs.Set(slices.Delete(slices.Clone(cur), i, i+1))
		return
	}
	sh.selectionAnchor = wsID
	sh.SelectedWorkspaceIDs.Set(append(slices.Clone(cur), wsID))
}

// TogglePin pins or unpins a workspace (Paseo workspace.pin).
func (sh *ShellUIState) TogglePin(wsID string) {
	app := sh.app
	cl := app.Client()
	w := app.workspaceByID(wsID)
	if cl == nil || w == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = cl.PinWorkspace(ctx, wsID, !w.Pinned)
	}()
}

// JumpSlots is how many sidebar rows mod+1 to mod+9 reach (workspace.jump.N).
const JumpSlots = 9

// JumpToWorkspace opens the workspace of the sidebar's row n (1-based) in the order it shows, which holds still while mod is held, where it waits (OpenAttention), and reports whether there was one.
func (sh *ShellUIState) JumpToWorkspace(n int) bool {
	order := core.Untracked(sh.app.Scope, sh.VisibleWorkspaceOrder)
	if n < 1 || n > len(order) {
		return false
	}
	sh.app.OpenAttention(order[n-1])
	return true
}

// JumpHint is the number shown on workspace row wsID while mod is held (tracked): its place among the first JumpSlots rows of order, the rows as shown, when a key opens it (workspace.jump.N), else 0.
func (sh *ShellUIState) JumpHint(order []string, wsID string) int {
	i := slices.Index(order, wsID)
	if i < 0 || i >= JumpSlots || sh.ShortcutCombo(WorkspaceJumpAction(i+1)) == "" {
		return 0
	}
	return i + 1
}
