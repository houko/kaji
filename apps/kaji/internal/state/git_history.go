package state

import (
	"context"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// historyPage is how many commits a read of the history brings.
const historyPage = 50

// GitHistoryState is the part of the selected checkout's history that AppState.GitCommits holds: its first page, which every refresh of the workspace reads again, and the pages below it that the reader scrolled to.
type GitHistoryState struct {
	app *AppState
	// AllBranches lists the commits of every branch instead of only those of the checked-out one.
	AllBranches *core.Signal[bool]
	// Loading is true from the selection of a workspace until its history has been read, and Error says why that failed while no commit shows.
	Loading *core.Signal[bool]
	Error   *core.Signal[string]
	// of is what GitCommits holds the history of, and ended whether that is all of it.
	of      historyScope
	ended   bool
	loading bool
}

// historyScope is the checkout and the branches a history is read of.
type historyScope struct {
	host, cwd string
	all       bool
}

func newGitHistoryState(cx *core.Scope, s *AppState) *GitHistoryState {
	return &GitHistoryState{app: s, AllBranches: core.NewSignal(cx, false), Loading: core.NewSignal(cx, false), Error: core.NewSignal(cx, "")}
}

// scope is the history of checkout cwd the reader asks for now.
func (h *GitHistoryState) scope(cwd string) historyScope {
	return historyScope{host: h.app.ActiveHostID.GetUntracked(), cwd: cwd, all: h.AllBranches.GetUntracked()}
}

func (sc historyScope) request(skip, limit int) protocol.CheckoutCommitsRequest {
	return protocol.CheckoutCommitsRequest{Cwd: sc.cwd, Limit: limit, Skip: skip, AllBranches: sc.all}
}

// SetAllBranches switches between the history of every branch and that of the checked-out one.
func (h *GitHistoryState) SetAllBranches(all bool) {
	h.AllBranches.Set(all)
	h.reread()
}

// Retry reads the history again after it failed.
func (h *GitHistoryState) Retry() {
	h.clear()
	h.reread()
}

// clear forgets the history shown, which another one is about to replace.
func (h *GitHistoryState) clear() {
	h.of = historyScope{}
	if len(h.app.GitCommits.GetUntracked()) > 0 {
		h.app.GitCommits.Set(nil)
	}
	h.Error.Set("")
	h.Loading.Set(true)
}

func (h *GitHistoryState) reread() {
	if ws := h.app.SelectedWorkspace(); ws != nil {
		h.app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
	}
}

// applyFirst shows the first page of history sc, keeping the pages below it that are still its continuation. A read that failed leaves what an earlier one found, and says why when there was none.
func (h *GitHistoryState) applyFirst(sc historyScope, page []protocol.GitCommit, err error) {
	if sc != h.scope(sc.cwd) {
		// Read for the other choice of branches; the read for this one is on its way.
		return
	}
	h.Loading.Set(false)
	var loaded []protocol.GitCommit
	if sc == h.of {
		loaded = h.app.GitCommits.GetUntracked()
	}
	if err != nil {
		if sc != h.of {
			h.of = historyScope{}
			h.app.GitCommits.Set(nil)
			h.Error.Set(locales.GitCommitsReadFailed(h.app.Scope, h.app.failureReason(err)))
		}
		return
	}
	h.Error.Set("")
	next := joinHistory(loaded, page)
	if len(next) == len(page) {
		h.ended = len(page) < historyPage
	}
	h.of = sc
	h.app.GitCommits.Set(next)
}

// joinHistory is the first page of a history followed by what was loaded below it, or the page alone once the history was rewritten, so that what was loaded need not follow it.
func joinHistory(loaded, page []protocol.GitCommit) []protocol.GitCommit {
	if len(loaded) <= len(page) || len(page) < historyPage {
		return page
	}
	same := func(a, b protocol.GitCommit) bool { return a.Hash == b.Hash }
	// The page is what was loaded with added new commits on top.
	added := slices.IndexFunc(page, func(c protocol.GitCommit) bool { return c.Hash == loaded[0].Hash })
	if added < 0 || !slices.EqualFunc(page[added:], loaded[:len(page)-added], same) {
		return page
	}
	return slices.Concat(page, loaded[len(page)-added:])
}

// LoadMore reads the page below the commits shown. It asks for the last of them again: when another commit is in its place, the history changed meanwhile and is read from its start.
func (h *GitHistoryState) LoadMore() {
	cl, shown := h.app.Client(), h.app.GitCommits.GetUntracked()
	if cl == nil || h.loading || h.ended || len(shown) == 0 || h.of != h.scope(h.of.cwd) {
		return
	}
	h.loading = true
	sc, last := h.of, shown[len(shown)-1].Hash
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		page, err := cl.CheckoutCommits(ctx, sc.request(len(shown)-1, historyPage+1))
		h.app.Scope.Post(func() {
			h.loading = false
			cur := h.app.GitCommits.GetUntracked()
			if err != nil || sc != h.of || len(cur) != len(shown) || cur[len(cur)-1].Hash != last {
				return
			}
			switch {
			case len(page) > 0 && page[0].Hash == last:
				h.ended = len(page) <= historyPage
				h.app.GitCommits.Set(slices.Concat(cur, page[1:]))
			case len(shown) > 1 && len(page) > 0 && page[0].Hash == cur[0].Hash:
				// A daemon that knows no pages answers with the first one.
				h.ended = true
			default:
				h.app.GitCommits.Set(cur[:min(len(cur), historyPage)])
				h.reread()
			}
		})
	}()
}
