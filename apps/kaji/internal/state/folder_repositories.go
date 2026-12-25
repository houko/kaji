package state

import (
	"context"
	"path/filepath"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// folderRepositoriesPause is the shortest time between two reads of the list. The daemon reports a plain folder whenever a file below it is created, removed or renamed, up to twice a second while a session works, and each read asks git about every repository.
const folderRepositoriesPause = 5 * time.Second

// readCheckout reads how the checkout in cwd stands and, when it is no repository and its list is not known yet, the repositories below it. listed says whether the list was read: a daemon from before it does not know the request, and the app then shows the folder as it always did.
func readCheckout(ctx context.Context, cl *client.Client, cwd, baseBranch string, known bool) (st protocol.CheckoutStatus, repositories protocol.FolderRepositories, listed bool, err error) {
	st, err = cl.CheckoutStatus(ctx, cwd, baseBranch)
	if err != nil || st.IsGitRepo || known {
		return st, repositories, false, err
	}
	repositories, listErr := cl.FolderRepositories(ctx, protocol.FolderRepositoriesRequest{Cwd: cwd})
	return st, repositories, listErr == nil, nil
}

// showRepositories shows a list and leaves the next one its pause.
func (s *AppState) showRepositories(list protocol.FolderRepositories) {
	s.repositoriesAt = s.Scope.Now()
	s.FolderRepositories.Set(list)
}

// refreshRepositories has the list on screen read again: at once, or when folderRepositoriesPause has passed since the last time.
func (s *AppState) refreshRepositories() {
	if s.repositoriesDue {
		return
	}
	wait := folderRepositoriesPause - s.Scope.Now().Sub(s.repositoriesAt)
	if wait <= 0 {
		s.readRepositories(false)
		return
	}
	s.repositoriesDue = true
	s.Scope.AfterFunc(wait, func() {
		s.repositoriesDue = false
		s.readRepositories(false)
	})
}

// SearchRepositories looks anew for the repositories below the open workspace's folder, when that is a plain folder.
func (s *AppState) SearchRepositories() { s.readRepositories(true) }

func (s *AppState) readRepositories(fresh bool) {
	cl, cwd := s.Client(), s.FolderRepositories.GetUntracked().Cwd
	if cl == nil || cwd == "" {
		return
	}
	s.repositoriesAt = s.Scope.Now()
	s.repositoriesRead++
	read := s.repositoriesRead
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		list, err := cl.FolderRepositories(ctx, protocol.FolderRepositoriesRequest{Cwd: cwd, Fresh: fresh})
		s.Scope.Post(func() {
			if err == nil && read == s.repositoriesRead && s.Client() == cl && s.FolderRepositories.GetUntracked().Cwd == cwd {
				s.showRepositories(list)
			}
		})
	}()
}

// HoldsRepositories reports whether the open workspace is a plain folder with git repositories below it (tracked).
func (s *AppState) HoldsRepositories() bool {
	if len(s.FolderRepositories.Get().Repositories) == 0 {
		return false
	}
	st := s.CheckoutStatus.Get()
	return st != nil && !st.IsGitRepo
}

// noteFolderRepository puts a status the daemon pushed for one of the listed repositories in its row.
func (s *AppState) noteFolderRepository(cwd string, st protocol.CheckoutStatus) {
	folder := s.FolderRepositories.GetUntracked()
	list := folder.Repositories
	i := slices.IndexFunc(list, func(r protocol.FolderRepository) bool {
		return filepath.Clean(r.Status.Cwd) == filepath.Clean(cwd)
	})
	if i < 0 || !st.IsGitRepo || st.UpdatedAt.Before(list[i].Status.UpdatedAt) {
		return
	}
	folder.Repositories = slices.Clone(list)
	folder.Repositories[i].Status = st
	s.FolderRepositories.Set(folder)
}
