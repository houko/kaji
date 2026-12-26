package state

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// CanAddFolders reports whether the host lets a workspace span further folders (tracked).
func (s *AppState) CanAddFolders() bool {
	return s.ServerInfo.Get().Features.WorkspaceFolders
}

// AddWorkspaceFolder adds the folder dir of the host to the workspace on screen. done hears whether the host took it, on the graph goroutine.
func (s *AppState) AddWorkspaceFolder(dir string, done func(ok bool)) {
	if ws := s.SelectedWorkspace(); ws != nil {
		s.setWorkspaceFolders(*ws, append(slices.Clone(ws.ExtraDirs), dir), done)
	}
}

// RemoveWorkspaceFolder takes the further folder dir, as its entry names it, out of the workspace on screen. The folder itself stays.
func (s *AppState) RemoveWorkspaceFolder(dir string) {
	if ws := s.SelectedWorkspace(); ws != nil {
		if repository := s.ActiveRepository(); repository == dir || strings.HasPrefix(repository, dir+"/") {
			s.ChooseRepository("")
		}
		s.setWorkspaceFolders(*ws, slices.DeleteFunc(slices.Clone(ws.ExtraDirs), func(d string) bool { return slashed(d) == dir }), nil)
	}
}

func (s *AppState) setWorkspaceFolders(ws protocol.Workspace, dirs []string, done func(ok bool)) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := cl.SetWorkspaceFolders(ctx, protocol.WorkspaceFoldersRequest{WorkspaceID: ws.ID, Folders: dirs})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
			} else {
				s.upsertWorkspace(saved)
				s.SearchRepositories()
				s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
			}
			if done != nil {
				done(err == nil)
			}
		})
	}()
}

// slashed is how entries name a folder of the host.
func slashed(dir string) string { return strings.ReplaceAll(dir, `\`, "/") }

// ExtraDirOf is the further folder of the workspace on screen that holds the entry p, as its own entry names it, "" for an entry of the workspace's own folder.
func (s *AppState) ExtraDirOf(p string) string {
	if ws := s.SelectedWorkspace(); ws != nil {
		for _, dir := range ws.ExtraDirs {
			if dir = slashed(dir); p == dir || strings.HasPrefix(p, dir+"/") {
				return dir
			}
		}
	}
	return ""
}

// FullPath is where ws has the entry p: one of its own folder is named from there, one of a further folder by its full path.
func FullPath(ws protocol.Workspace, p string) string {
	file := filepath.FromSlash(p)
	if filepath.IsAbs(file) || strings.HasPrefix(p, "/") {
		return file
	}
	return filepath.Join(ws.Cwd, file)
}
