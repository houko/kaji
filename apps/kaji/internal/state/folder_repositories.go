package state

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// readCheckout reads how the checkout in cwd stands and, when it is no repository, the repositories below it. listed says whether the list was read: a daemon from before it does not know the request, and the app then shows the folder as it always did.
func readCheckout(ctx context.Context, cl *client.Client, cwd, baseBranch string) (st protocol.CheckoutStatus, repositories protocol.FolderRepositories, listed bool, err error) {
	st, err = cl.CheckoutStatus(ctx, cwd, baseBranch)
	if err != nil || st.IsGitRepo {
		return st, repositories, err == nil, err
	}
	repositories, listErr := cl.FolderRepositories(ctx, cwd)
	return st, repositories, listErr == nil, nil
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
