package state

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A completion belongs to the settled agent tree. Reading, pinning and renaming do not change its timeline.
func completionStamp(id string, agents []protocol.AgentSnapshot) (string, bool) {
	type position struct {
		Epoch    int
		Sequence int64
		Status   protocol.AgentStatus
		Failure  string
	}
	tree := map[string]position{}
	inScope := map[string]bool{}
	for _, a := range agents {
		if a.WorkspaceID == id {
			inScope[a.ID] = true
		}
	}
	for grew := true; grew; {
		grew = false
		for _, a := range agents {
			if a.ParentAgentID != "" && inScope[a.ParentAgentID] && !inScope[a.ID] {
				inScope[a.ID] = true
				grew = true
			}
		}
	}
	for _, a := range agents {
		if a.Archived || !inScope[a.ID] {
			continue
		}
		if a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing || a.ActiveTurnID != "" || len(a.PendingPermissions)+len(a.PendingQuestions)+len(a.QueuedMessages) > 0 || a.UsageLimit.WaitingForReset() || hasRunningSubagent(a) {
			return "", false
		}
		tree[a.ID] = position{a.Epoch, a.LastSequence, a.Status, a.LastError}
	}
	if len(tree) == 0 {
		return "", false
	}
	data, _ := json.Marshal(tree)
	return fmt.Sprintf("%x", sha256.Sum256(data)), true
}

func (sh *ShellUIState) IsCompleted(id string) bool {
	host := sh.app.ActiveHostID.Get()
	key := hostDraftKey(host, id)
	mark := sh.completions.Get()[key]
	if mark == "" {
		return false
	}
	stamp, ok := completionStamp(id, sh.app.Agents.Get())
	return ok && stamp == mark
}

func (sh *ShellUIState) CanComplete(id string) bool {
	_, ok := completionStamp(id, sh.app.Agents.Get())
	return ok && !sh.IsCompleted(id)
}

func (sh *ShellUIState) ReopenTask(id string) {
	key := hostDraftKey(sh.app.ActiveHostID.GetUntracked(), id)
	book := maps.Clone(sh.completions.GetUntracked())
	delete(book, key)
	if err := sh.completions.Set(book); err != nil {
		sh.app.NotifyError(err.Error())
	}
}

// DoneWorkspaces records the same non-destructive action for manual and scheduled tasks. Never close editors or remove a checkout here.
func (sh *ShellUIState) DoneWorkspaces(ids []string) {
	app := sh.app
	host := app.ActiveHostID.GetUntracked()
	marks := maps.Clone(sh.completions.GetUntracked())
	if marks == nil {
		marks = map[string]string{}
	}
	completed := map[string]string{}
	unread := map[string]bool{}
	agents := app.Agents.GetUntracked()
	for _, w := range app.Workspaces.GetUntracked() {
		if w.Archived || !slices.Contains(ids, w.ID) {
			continue
		}
		stamp, ok := completionStamp(w.ID, agents)
		key := hostDraftKey(host, w.ID)
		if !ok || marks[key] == stamp {
			continue
		}
		completed[w.ID] = stamp
		marks[key] = stamp
		for _, a := range agents {
			if a.WorkspaceID == w.ID && !a.Archived && a.AttentionRequired {
				unread[w.ID] = true
			}
		}
	}
	if len(completed) == 0 {
		return
	}
	cur := app.SelectedWorkspaceID.GetUntracked()
	order := sh.untrackedNeedsOrder()
	order = slices.DeleteFunc(slices.Clone(order), func(id string) bool { return id != cur && completed[id] != "" })
	if err := sh.completions.Set(marks); err != nil {
		app.NotifyError(err.Error())
		return
	}
	sh.ClearSelection()
	if completed[cur] != "" && app.ActiveNav.GetUntracked() == NavWorkspace {
		next := NextAfterDone(order, cur)
		if next == "" && !slices.Contains(order, cur) && len(order) > 0 {
			next = order[0]
		}
		if next != "" {
			app.SelectWorkspace(next)
		}
	}
	for id := range unread {
		app.MarkWorkspaceRead(id)
	}
	seq := sh.offerUndo(func() {
		book := maps.Clone(sh.completions.GetUntracked())
		for id, stamp := range completed {
			key := hostDraftKey(host, id)
			if book[key] != stamp {
				continue
			}
			delete(book, key)
			if host == app.ActiveHostID.GetUntracked() && unread[id] && sh.IsCompleted(id) {
				app.MarkWorkspaceUnread(id)
			}
		}
		if err := sh.completions.Set(book); err != nil {
			app.NotifyError(err.Error())
		}
	})
	app.Toasts.Show(ui.ToastContent{Title: fmt.Sprintf("%s · %d", locales.InboxDone(app.Scope), len(completed)), Action: locales.ShellUndo(app.Scope), OnAction: func() { sh.runUndo(seq) }, Duration: undoWindow, OnClose: func() { sh.closeUndo(seq) }})
}
