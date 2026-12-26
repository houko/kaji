package state

import (
	"context"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// folderRepositoriesPause is the shortest time between two reads of the list. The daemon reports a plain folder whenever a file below it is created, removed or renamed, up to twice a second while a session works, and each read asks git about every repository.
const folderRepositoriesPause = 5 * time.Second

// readRepositories reads the repositories the workspace at cwd has besides its own: those below its folder, then those of its further folders, by their full paths.
func readRepositories(ctx context.Context, cl *client.Client, req protocol.FolderRepositoriesRequest) (protocol.FolderRepositories, error) {
	list, err := cl.FolderRepositories(ctx, req)
	list.Repositories = append(list.Repositories, list.Further...)
	list.Further = nil
	return list, err
}

// readCheckout reads how the checkout in cwd stands and, when it is no repository or the workspace has further folders, and its list is not known yet, the repositories below it. listed says whether the list was read: a daemon from before it does not know the request, and the app then shows the folder as it always did.
func readCheckout(ctx context.Context, cl *client.Client, cwd, baseBranch string, further, known bool) (st protocol.CheckoutStatus, repositories protocol.FolderRepositories, listed bool, err error) {
	st, err = cl.CheckoutStatus(ctx, cwd, baseBranch)
	if err != nil || st.IsGitRepo && !further || known {
		return st, repositories, false, err
	}
	repositories, listErr := readRepositories(ctx, cl, protocol.FolderRepositoriesRequest{Cwd: cwd})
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
		list, err := readRepositories(ctx, cl, protocol.FolderRepositoriesRequest{Cwd: cwd, Fresh: fresh})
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

// chosenRepository is the repository below a workspace's folder that the app works with, as a slash path from that folder, and when it was chosen.
type chosenRepository struct {
	Path string `json:"path"`
	At   int64  `json:"at"`
}

func (s *AppState) chosenRepositoryOf(wsID string) string {
	if s.chosenRepositories == nil {
		// A state that a test builds in part has no choices.
		return ""
	}
	return s.chosenRepositories.Get()[wsID].Path
}

// ActiveRepository is the repository chosen in the open workspace's folder, "" for a workspace that has none to choose or while the list of them shows (tracked).
func (s *AppState) ActiveRepository() string {
	return s.chosenRepositoryOf(s.SelectedWorkspaceID.Get())
}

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

// repositoryDir is where repository, a slash path in folder or a full one, is on the host that has folder.
func repositoryDir(folder, repository string) string {
	if isHostPath(repository) {
		if strings.Contains(folder, `\`) && !strings.Contains(folder, "/") {
			return strings.ReplaceAll(repository, "/", `\`)
		}
		return repository
	}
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
	if !ok || below != "" && !strings.ContainsAny(below[:1], `/\`) {
		if dir := slashed(w.Cwd); slices.ContainsFunc(own.ExtraDirs, func(extra string) bool { return pathWithin(dir, slashed(extra)) }) {
			return checkoutID(w.ID, dir)
		}
		return w.ID
	}
	return checkoutID(w.ID, strings.Trim(strings.ReplaceAll(below, `\`, "/"), "/"))
}

// InCheckout reports whether w, a GitWorkspace of some moment, is still the checkout on screen, for answers that come later than the user moved on.
func (s *AppState) InCheckout(w protocol.Workspace) bool {
	return s.SelectedWorkspaceID.GetUntracked() == w.ID && core.Untracked(s.Scope, s.CheckoutID) == s.checkoutIDOf(w)
}

// inWorkspace is where the open workspace has file, which a diff, a conflict or a pull request names from the root of the chosen repository. An ordinary workspace has it where it says (tracked).
func (s *AppState) inWorkspace(file string) string {
	if repository := s.ActiveRepository(); repository != "" && file != "" {
		return path.Join(repository, file)
	}
	return file
}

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
func readRepository(ctx context.Context, cl *client.Client, folder, repository string, further, known bool) (st protocol.CheckoutStatus, repositories protocol.FolderRepositories, listed, gone bool, err error) {
	st, err = cl.CheckoutStatus(ctx, repositoryDir(folder, repository), "")
	if err == nil && isChosenRepository(repository, st) {
		if !known {
			var listErr error
			repositories, listErr = readRepositories(ctx, cl, protocol.FolderRepositoriesRequest{Cwd: folder})
			listed = listErr == nil
		}
		return st, repositories, listed, false, nil
	}
	readErr := err
	st, repositories, listed, err = readCheckout(ctx, cl, folder, "", further, false)
	if err != nil {
		return st, repositories, listed, false, err
	}
	if readErr != nil && (!listed || slices.ContainsFunc(repositories.Repositories, func(r protocol.FolderRepository) bool { return r.Path == repository })) {
		return st, repositories, listed, false, readErr
	}
	return st, repositories, listed, true, nil
}

func isRepositoryRoot(st protocol.CheckoutStatus) bool { return st.IsGitRepo && st.Dir == "" }

// isChosenRepository reports whether st is the repository that was chosen. A further folder of the workspace may be a part of one.
func isChosenRepository(repository string, st protocol.CheckoutStatus) bool {
	return isRepositoryRoot(st) || st.IsGitRepo && isHostPath(repository)
}

// isHostPath reports whether p, in slashes, is a full path on some host rather than one in a workspace.
func isHostPath(p string) bool {
	return strings.HasPrefix(p, "/") || len(p) > 2 && p[1] == ':' && p[2] == '/'
}

// RepositoryName is what the app calls repository, one of FolderRepositories or "" for the open workspace's own: its path in the workspace, where a further folder goes by its name (tracked).
func (s *AppState) RepositoryName(repository string) string {
	if repository == "" {
		if ws := s.SelectedWorkspace(); ws != nil {
			return path.Base(slashed(ws.Cwd))
		}
	}
	if dir := s.ExtraDirOf(repository); dir != "" {
		return path.Base(dir) + strings.TrimPrefix(repository, dir)
	}
	return repository
}

// ChoosesRepositories reports whether the open workspace is a repository and has others in its further folders to switch to (tracked).
func (s *AppState) ChoosesRepositories() bool {
	list := s.FolderRepositories.Get()
	return list.Inside && len(list.Repositories) > 0
}

// repositoryGone goes back to the list of the repositories in ws's folder and says which one is gone.
func (s *AppState) repositoryGone(ws protocol.Workspace, repository string) {
	s.setRepository(ws, "")
	s.NotifyError(locales.FolderRepositoryGone(s.Scope, repository))
	s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
}
