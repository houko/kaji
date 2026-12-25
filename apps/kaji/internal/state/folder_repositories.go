package state

import (
	"context"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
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

// chosenRepository is the repository below a workspace's folder that the app works with, as a slash path from that folder, and when it was chosen.
type chosenRepository struct {
	Path string `json:"path"`
	At   int64  `json:"at"`
}

func (s *AppState) chosenRepositoryOf(wsID string) string { return s.chosenRepositories.Get()[wsID].Path }

// ActiveRepository is the repository chosen in the open workspace's folder, "" for a workspace that has none to choose or while the list of them shows (tracked).
func (s *AppState) ActiveRepository() string { return s.chosenRepositoryOf(s.SelectedWorkspaceID.Get()) }

// GitWorkspace is where everything the app does with git happens: the open workspace, or a copy of it that stands in the repository chosen in its folder (tracked). Such a repository has its own project and default branch, so the copy names neither. Whatever starts work in it keeps the copy it started with, because the user can choose another repository before the work is done. Files, terminals and scripts stay with SelectedWorkspace.
func (s *AppState) GitWorkspace() *protocol.Workspace {
	ws := s.SelectedWorkspace()
	if ws == nil {
		return nil
	}
	if repository := s.chosenRepositoryOf(ws.ID); repository != "" {
		ws.Cwd = repositoryDir(ws.Cwd, repository)
		ws.ProjectID, ws.Branch, ws.BaseBranch, ws.OriginalWorkDir = "", "", "", ""
	}
	return ws
}

// repositoryDir is where repository, a slash path, is on the host that has folder.
func repositoryDir(folder, repository string) string {
	for name := range strings.SplitSeq(repository, "/") {
		folder = JoinHostPath(folder, name)
	}
	return folder
}

// CheckoutID names the checkout that GitWorkspace stands in, for what is remembered of it: the workspace's ID, with the repository chosen in its folder behind it (tracked).
func (s *AppState) CheckoutID() string {
	id := s.SelectedWorkspaceID.Get()
	return checkoutID(id, s.chosenRepositoryOf(id))
}

func checkoutID(wsID, repository string) string {
	if repository == "" {
		return wsID
	}
	return wsID + "/" + repository
}

// checkoutIDOf is the CheckoutID of a workspace GitWorkspace returned, whatever is chosen by now.
func (s *AppState) checkoutIDOf(w protocol.Workspace) string {
	own := s.workspaceByID(w.ID)
	if own == nil {
		return w.ID
	}
	below, ok := strings.CutPrefix(w.Cwd, strings.TrimRight(own.Cwd, `/\`))
	if !ok {
		return w.ID
	}
	return checkoutID(w.ID, strings.Trim(strings.ReplaceAll(below, `\`, "/"), "/"))
}

// inWorkspace is where the open workspace has file, which a diff, a conflict or a pull request names from the root of the chosen repository. An ordinary workspace has it where it says (tracked).
func (s *AppState) inWorkspace(file string) string { return path.Join(s.ActiveRepository(), file) }

// InRepository adds to a prompt about the checkout which repository it is about, when the session works in a folder with several.
func (s *AppState) InRepository(prompt string) string {
	if repository := s.ActiveRepository(); repository != "" {
		return prompt + "\n\nThis is about the git repository in the folder " + jsonString(repository) + " of this workspace."
	}
	return prompt
}

// ChooseRepository makes repository, one of FolderRepositories, the one the app works with in the open workspace, and remembers it. "" goes back to the list.
func (s *AppState) ChooseRepository(repository string) {
	ws := s.SelectedWorkspace()
	if ws == nil || repository == s.chosenRepositoryOf(ws.ID) {
		return
	}
	s.setRepository(*ws, repository)
	s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
}

// setRepository remembers the choice and clears what the app shows of the repository before it.
func (s *AppState) setRepository(ws protocol.Workspace, repository string) {
	next := maps.Clone(s.chosenRepositories.GetUntracked())
	if next == nil {
		next = map[string]chosenRepository{}
	}
	delete(next, ws.ID)
	if repository != "" {
		next[ws.ID] = chosenRepository{Path: repository, At: time.Now().UnixMilli()}
	}
	s.Scope.Batch(func() {
		_ = s.chosenRepositories.Set(pruneOldest(next, func(c chosenRepository) int64 { return c.At }))
		s.SelectedDiffPath.Set("")
		s.ForgeIssues.Set(nil)
		s.GitBranches.Set(nil)
		s.CheckoutStatus.Set(nil)
		if repository == "" && len(s.FolderRepositories.GetUntracked().Repositories) > 0 {
			// The list is known, so it shows at once.
			s.CheckoutStatus.Set(&protocol.CheckoutStatus{Cwd: ws.Cwd})
		}
		s.DiffReview.clear()
		s.GitHistory.clear()
	})
}

// readRepository reads how the repository chosen in folder stands, and the list it was chosen from when known is false. gone says that it is no repository any more: it was deleted or moved. Then st and repositories are the folder's. Git answers for a plain folder inside a repository too, so one that is not its repository's root is gone as well.
func readRepository(ctx context.Context, cl *client.Client, folder, repository string, known bool) (st protocol.CheckoutStatus, repositories protocol.FolderRepositories, listed, gone bool, err error) {
	st, err = cl.CheckoutStatus(ctx, repositoryDir(folder, repository), "")
	if err == nil && isRepositoryRoot(st) {
		if !known {
			var listErr error
			repositories, listErr = cl.FolderRepositories(ctx, folder)
			listed = listErr == nil
		}
		return st, repositories, listed, false, nil
	}
	readErr := err
	st, repositories, listed, err = readCheckout(ctx, cl, folder, "")
	if err != nil {
		return st, repositories, listed, false, err
	}
	if readErr != nil && (!listed || slices.ContainsFunc(repositories.Repositories, func(r protocol.FolderRepository) bool { return r.Path == repository })) {
		return st, repositories, listed, false, readErr
	}
	return st, repositories, listed, true, nil
}

func isRepositoryRoot(st protocol.CheckoutStatus) bool { return st.IsGitRepo && st.Dir == "" }

// repositoryGone goes back to the list of the repositories in ws's folder and says which one is gone.
func (s *AppState) repositoryGone(ws protocol.Workspace, repository string) {
	s.setRepository(ws, "")
	s.NotifyError(locales.FolderRepositoryGone(s.Scope, repository))
	s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
}
