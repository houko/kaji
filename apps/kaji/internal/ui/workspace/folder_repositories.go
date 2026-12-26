package workspace

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func PerRepository(cx *core.Scope, app *state.AppState, list, pane func(*core.Scope) core.Node) core.Node {
	repository := core.NewMemo(cx, app.ActiveRepository)
	return core.Dynamic(func(*core.Scope) core.Node {
		repository.Get()
		return core.Show{When: app.HoldsRepositories, Then: list, Else: pane}
	})
}

// OpenRepositoryWorkspace opens the chosen repository as a workspace of its own, the one it has or a new one.
func OpenRepositoryWorkspace(app *state.AppState) {
	ws := core.Untracked(app.Scope, app.GitWorkspace)
	if ws == nil {
		return
	}
	for _, w := range app.Workspaces.GetUntracked() {
		if filepath.Clean(w.Cwd) == filepath.Clean(ws.Cwd) && !w.Archived {
			app.SelectWorkspace(w.ID)
			return
		}
	}
	app.CreateWorkspace(protocol.CreateWorkspaceRequest{Cwd: ws.Cwd})
}

// RepositoriesIncomplete says under the list that the folder may hold more, when it was too large to search.
func RepositoriesIncomplete(cx *core.Scope, app *state.AppState, text func(func() string) core.Node) core.Node {
	return core.Show{When: func() bool { return app.FolderRepositories.Get().Incomplete }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "folder-repositories-incomplete", Style: core.Style{Padding: core.Symmetric(10, 14)}, Children: []core.Node{text(func() string { return locales.FolderRepositoriesIncomplete(cx) })}}
	}}
}

// SearchRepositories is the list's Refresh: it looks for the repositories anew and reads the folder again, which may be a repository itself by now.
func SearchRepositories(app *state.AppState) {
	app.SearchRepositories()
	RefreshCheckout(app)
}

func EachRepository(app *state.AppState, row func(cx *core.Scope, id string, item func() protocol.FolderRepository) core.Node) core.Node {
	return core.EachFunc(func() []protocol.FolderRepository { return app.FolderRepositories.Get().Repositories }, func(r protocol.FolderRepository) string { return r.Path }, equalFolderRepository, func(cx *core.Scope, item func() protocol.FolderRepository, _ func() int) core.Node {
		return row(cx, "folder-repository-"+core.Untracked(cx, item).Path, item)
	})
}

// equalFolderRepository compares what a row shows.
func equalFolderRepository(a, b protocol.FolderRepository) bool {
	return a.Path == b.Path && a.Status.Branch == b.Status.Branch && a.Status.ChangedFiles == b.Status.ChangedFiles && a.Status.Ahead == b.Status.Ahead && a.Status.Behind == b.Status.Behind
}

// RepositoryStanding says in words how many files of a repository changed, and in arrows how far it is from its upstream.
func RepositoryStanding(cx *core.Scope, st protocol.CheckoutStatus) string {
	parts := []string{locales.DiffNoChanges(cx)}
	if st.ChangedFiles > 0 {
		parts[0] = locales.FolderRepositoryChanged(cx, st.ChangedFiles)
	}
	if st.Ahead > 0 {
		parts = append(parts, "↑"+strconv.Itoa(st.Ahead))
	}
	if st.Behind > 0 {
		parts = append(parts, "↓"+strconv.Itoa(st.Behind))
	}
	return strings.Join(parts, " · ")
}

// RepositoryLabel is a row as a screen reader says it, with words for the arrows.
func RepositoryLabel(cx *core.Scope, app *state.AppState, r protocol.FolderRepository) string {
	parts := []string{app.RepositoryName(r.Path), r.Status.Branch, locales.DiffNoChanges(cx)}
	if r.Status.ChangedFiles > 0 {
		parts[2] = locales.FolderRepositoryChanged(cx, r.Status.ChangedFiles)
	}
	if r.Status.Ahead > 0 {
		parts = append(parts, locales.FolderRepositoryAhead(cx, r.Status.Ahead))
	}
	if r.Status.Behind > 0 {
		parts = append(parts, locales.FolderRepositoryBehind(cx, r.Status.Behind))
	}
	return strings.Join(parts, ", ")
}
