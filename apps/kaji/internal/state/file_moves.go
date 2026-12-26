package state

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// CanMoveFile reports whether the workspace entry rel can go into the folder dir, "" for the workspace's own: it is not there yet, and a folder does not go into itself.
func CanMoveFile(rel, dir string) bool {
	return rel != "" && rel != dir && parentFolder(rel) != dir && !strings.HasPrefix(dir, rel+"/")
}

func parentFolder(rel string) string {
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return ""
}

// fileMove is where an entry of the workspace was and where it is to be.
type fileMove struct{ from, to string }

// MoveFiles moves entries of the workspace on screen into its folder dir, keeping the ones that cannot go there and those whose name is taken. Their open files stay open. moved hears where they are, on the graph goroutine, also when the user undoes it.
func (s *AppState) MoveFiles(rels []string, dir string, moved func(paths []string)) {
	var moves []fileMove
	for _, rel := range rels {
		if CanMoveFile(rel, dir) {
			moves = append(moves, fileMove{rel, path.Join(dir, path.Base(rel))})
		}
	}
	s.moveFiles(moves, true, moved)
}

func (s *AppState) moveFiles(moves []fileMove, undo bool, moved func(paths []string)) {
	cl, ws := s.Client(), s.SelectedWorkspace()
	if cl == nil || ws == nil || len(moves) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var done []fileMove
		var failed error
		for _, m := range moves {
			if failed = cl.RenameFile(ctx, ws.Cwd, m.from, m.to); failed != nil {
				break
			}
			done = append(done, m)
		}
		s.Scope.Post(func() {
			if failed != nil {
				s.NotifyError(failed.Error())
			}
			if len(done) == 0 || !s.workspaceSelected(ws.Cwd) {
				return
			}
			paths := make([]string, len(done))
			back := make([]fileMove, len(done))
			for i, m := range done {
				paths[i] = m.to
				back[len(done)-1-i] = fileMove{m.to, m.from}
				s.FollowMovedFile(m.from, m.to)
			}
			if undo {
				into := parentFolder(done[0].to)
				if into == "" {
					into = path.Base(strings.ReplaceAll(ws.Cwd, `\`, "/"))
				}
				what := path.Base(done[0].to)
				if len(done) > 1 {
					what = fmt.Sprintf("%s +%d", what, len(done)-1)
				}
				s.Toasts.Show(ui.ToastContent{Title: what + " → " + into, Action: locales.ShellUndo(s.Scope), OnAction: func() {
					if s.workspaceSelected(ws.Cwd) {
						s.moveFiles(back, false, moved)
					}
				}})
			}
			if moved != nil {
				moved(paths)
			}
		})
		if len(done) > 0 {
			s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
		}
	}()
}

// FollowMovedFile keeps the tabs of a file that was moved or renamed from one path of the workspace on screen to another, or of the files in such a folder, with what was typed in them.
func (s *AppState) FollowMovedFile(from, to string) {
	under := func(p string) (string, bool) {
		rest, ok := strings.CutPrefix(p, from)
		return to + rest, ok && (rest == "" || rest[0] == '/')
	}
	var old, gone, tabs []OpenFileTab
	var now []string
	for _, t := range s.OpenFiles.GetUntracked() {
		if at, ok := under(t.Path); ok {
			old = append(old, t)
			now = append(now, at)
		}
	}
	if len(old) == 0 {
		return
	}
	for _, t := range s.OpenFiles.GetUntracked() {
		if at, ok := under(t.Path); ok {
			t.Path, t.SubscriptionID, t.DiskState, t.DiskRevision = at, "", "", ""
		} else if slices.Contains(now, t.Path) {
			// It shows a file that was at the new path before and is no more.
			gone = append(gone, t)
			continue
		}
		tabs = append(tabs, t)
	}
	s.unsubscribeOpenFiles(append(gone, old...))
	s.OpenFiles.Set(tabs)
	if at, ok := under(s.OpenFilePath.GetUntracked()); ok {
		s.OpenFilePath.Set(at)
	}
	cl, ws := s.Client(), s.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	for i, p := range now {
		s.subscribeOpenFile(cl, ws.Cwd, p)
		if path.Ext(p) != path.Ext(old[i].Path) {
			// Another kind of file, which is shown another way.
			s.reloadOpenFile(p, true)
		}
	}
}

// OwnFiles are the dropped files by their paths in the workspace on screen, nil unless all of them lie in it: they are moved, where files from elsewhere are copied.
func (s *AppState) OwnFiles(uris []string) []string {
	ws := s.SelectedWorkspace()
	if ws == nil || !s.FilesOnThisDevice() {
		return nil
	}
	var out []string
	for _, uri := range uris {
		p, err := droppedPath(uri, runtime.GOOS == "windows")
		if err != nil || p == "" {
			return nil
		}
		rel, err := filepath.Rel(ws.Cwd, p)
		if rel = filepath.ToSlash(rel); err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			// A further folder of the workspace has its own by their full paths.
			if rel = filepath.ToSlash(p); s.ExtraDirOf(rel) == "" || s.ExtraDirOf(rel) == rel {
				return nil
			}
		} else if rel == "." {
			return nil
		}
		out = append(out, rel)
	}
	return out
}
