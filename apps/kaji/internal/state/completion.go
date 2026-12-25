package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type completionPosition struct {
	Epoch    int
	Sequence int64
	Status   protocol.SessionStatus
	Failure  string
}

func canCompleteFromIndices(sessions []protocol.SessionSnapshot, indices []int) bool {
	if len(indices) == 0 {
		return false
	}
	hasLive := false
	for _, idx := range indices {
		a := &sessions[idx]
		if a.Archived {
			continue
		}
		if sessionWorkingPtr(a) || a.ActiveTurnID != "" || len(a.PendingPermissions)+len(a.PendingQuestions)+len(a.QueuedMessages) > 0 || a.UsageLimit.WaitingForReset() {
			return false
		}
		hasLive = true
	}
	return hasLive
}

func completionStampFromIndices(sessions []protocol.SessionSnapshot, indices []int) (string, bool) {
	if len(indices) == 0 {
		return "", false
	}
	tree := make(map[string]completionPosition, len(indices))
	for _, idx := range indices {
		a := &sessions[idx]
		if a.Archived {
			continue
		}
		if sessionWorkingPtr(a) || a.ActiveTurnID != "" || len(a.PendingPermissions)+len(a.PendingQuestions)+len(a.QueuedMessages) > 0 || a.UsageLimit.WaitingForReset() {
			return "", false
		}
		tree[a.ID] = completionPosition{a.Epoch, a.LastSequence, a.Status, a.LastError}
	}
	if len(tree) == 0 {
		return "", false
	}
	data, _ := json.Marshal(tree)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), true
}

// A completion belongs to the settled session tree. Reading, pinning and renaming do not change its timeline.
func completionStamp(id string, sessions []protocol.SessionSnapshot) (string, bool) {
	var direct []int
	hasParents := false
	for i := range sessions {
		if sessions[i].WorkspaceID == id {
			direct = append(direct, i)
		}
		if sessions[i].ParentSessionID != "" {
			hasParents = true
		}
	}
	indices := direct
	if hasParents && len(direct) > 0 {
		children := make(map[string][]int)
		for i := range sessions {
			if p := sessions[i].ParentSessionID; p != "" {
				children[p] = append(children[p], i)
			}
		}
		hasKids := false
		for _, idx := range direct {
			if len(children[sessions[idx].ID]) > 0 {
				hasKids = true
				break
			}
		}
		if hasKids {
			seen := make(map[int]struct{}, len(direct)*2)
			queue := make([]int, 0, len(direct)*2)
			for _, idx := range direct {
				seen[idx] = struct{}{}
				queue = append(queue, idx)
			}
			for head := 0; head < len(queue); head++ {
				for _, childIdx := range children[sessions[queue[head]].ID] {
					if _, ok := seen[childIdx]; !ok {
						seen[childIdx] = struct{}{}
						queue = append(queue, childIdx)
					}
				}
			}
			indices = queue
		}
	}
	return completionStampFromIndices(sessions, indices)
}

func (sh *ShellUIState) computeCompletedSet() map[string]bool {
	marks := sh.completions.Get()
	if len(marks) == 0 {
		return nil
	}
	host := hostDraftKey(sh.app.ActiveHostID.Get(), "")
	var candidates []string
	for key, mark := range marks {
		if mark == "" {
			continue
		}
		if id, ok := strings.CutPrefix(key, host); ok {
			candidates = append(candidates, id)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	sessions := sh.app.Sessions.Get()
	if len(sessions) == 0 {
		return nil
	}
	var ix *sessionTreeIndex
	if sh.app.sessionTree != nil {
		ix = sh.app.sessionTree.Get()
	} else {
		ix = buildSessionTreeIndex(sessions)
	}
	out := make(map[string]bool, len(candidates))
	var scratch []int
	for _, id := range candidates {
		mark := marks[host+id]
		scratch = ix.scopeIndices(id, scratch)
		if stamp, ok := completionStampFromIndices(sessions, scratch); ok && stamp == mark {
			out[id] = true
		}
	}
	return out
}

func (sh *ShellUIState) IsCompleted(id string) bool {
	if sh.completedSet != nil {
		return sh.completedSet.Get()[id]
	}
	host := sh.app.ActiveHostID.Get()
	key := hostDraftKey(host, id)
	mark := sh.completions.Get()[key]
	if mark == "" {
		return false
	}
	stamp, ok := completionStamp(id, sh.app.Sessions.Get())
	return ok && stamp == mark
}

func (sh *ShellUIState) CanComplete(id string) bool {
	if sh.IsCompleted(id) {
		return false
	}
	if sh.app.sessionTree != nil {
		ix := sh.app.sessionTree.Get()
		var buf [16]int
		indices := ix.scopeIndices(id, buf[:0])
		return canCompleteFromIndices(ix.sessions, indices)
	}
	_, ok := completionStamp(id, sh.app.Sessions.Get())
	return ok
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
	sessions := app.Sessions.GetUntracked()
	for _, w := range app.Workspaces.GetUntracked() {
		if w.Archived || !slices.Contains(ids, w.ID) {
			continue
		}
		stamp, ok := completionStamp(w.ID, sessions)
		key := hostDraftKey(host, w.ID)
		if !ok || marks[key] == stamp {
			continue
		}
		completed[w.ID] = stamp
		marks[key] = stamp
		for _, a := range sessions {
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
		if next := nextNeeding(order, cur); next != "" {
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
