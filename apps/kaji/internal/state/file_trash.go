package state

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// FilesGoToTrash reports whether the active host moves deleted files to its trash. Reactive.
func (s *AppState) FilesGoToTrash() bool { return s.ServerInfo.Get().Features.Trash }

// DeleteEntry deletes the file or folder rel of the selected workspace: into the host's trash with an Undo, or for good when forGood is set or the host has no trash. changed follows a deletion and its undoing, and noTrash gets the reason when the trash does not take the entry, which is still there then.
func (s *AppState) DeleteEntry(rel string, forGood bool, changed func(), noTrash func(reason string)) {
	cl, ws := s.Client(), s.SelectedWorkspace()
	if rel == "" || cl == nil || ws == nil {
		return
	}
	id, cwd, host, trash := ws.ID, ws.Cwd, s.ActiveHostID.GetUntracked(), !forGood && s.FilesGoToTrash()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		undoID, reason := "", ""
		var err error
		if trash {
			res, callErr := cl.TrashFile(ctx, cwd, rel)
			undoID, reason, err = res.UndoID, res.NoTrash, callErr
		} else {
			err = cl.DeleteFile(ctx, cwd, rel)
		}
		s.Scope.Post(func() {
			here := s.SelectedWorkspaceID.GetUntracked() == id && s.ActiveHostID.GetUntracked() == host
			switch {
			case err != nil:
				s.NotifyError(err.Error())
				return
			case reason != "":
				if here {
					noTrash(reason)
				} else {
					s.NotifyError(locales.ExplorerNoTrash(s.Scope, reason))
				}
				return
			}
			if here {
				for _, t := range s.OpenFiles.GetUntracked() {
					if t.Path == rel || strings.HasPrefix(t.Path, rel+"/") {
						s.CloseOpenFile(t.Path)
					}
				}
				changed()
			}
			if undoID == "" {
				s.NotifyInfo(locales.ExplorerDeleted(s.Scope, rel))
				return
			}
			sh := s.Shell
			seq := sh.offerUndo(func() { s.restoreEntry(host, id, cwd, rel, undoID, changed) })
			s.Toasts.Show(ui.ToastContent{Title: locales.ExplorerTrashed(s.Scope, rel), Action: locales.ShellUndo(s.Scope), OnAction: func() { sh.runUndo(seq) }, Duration: undoWindow, OnClose: func() { sh.closeUndo(seq) }})
		})
	}()
}

// restoreEntry puts rel, which DeleteEntry moved to the trash of host as undoID, back into the workspace id.
func (s *AppState) restoreEntry(host, id, cwd, rel, undoID string, changed func()) {
	cl := s.Client()
	if cl == nil || s.ActiveHostID.GetUntracked() != host {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := cl.RestoreFile(ctx, cwd, undoID)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.NotifyInfo(locales.ExplorerRestored(s.Scope, rel))
			if s.SelectedWorkspaceID.GetUntracked() == id && s.ActiveHostID.GetUntracked() == host {
				changed()
			}
		})
	}()
}

// DeleteWarning says what deleting an entry does: where it goes, or that it is gone for good, with the reason why the trash did not take it. Reactive.
func (s *AppState) DeleteWarning(reason string) string {
	switch {
	case reason != "":
		return locales.ExplorerNoTrash(s.Scope, reason) + "\n" + locales.ConfirmDeleteDesc(s.Scope)
	case !s.FilesGoToTrash():
		return locales.ConfirmDeleteDesc(s.Scope)
	case s.LocalProviderHost():
		return locales.ExplorerToTrash(s.Scope)
	}
	return locales.ExplorerToTrashOf(s.Scope, s.ActiveHostName())
}
