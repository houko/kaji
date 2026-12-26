//go:build !js && !ios && !android

package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-onegit/gitview"
	"github.com/nsgo-dev/nsgo-onegit/gitview/host"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// repositoryReloadDelay joins the checkout updates a single operation causes into one reload.
	repositoryReloadDelay = 300 * time.Millisecond
	// repositoryConsent is how long a user's answer covers the next commands, since one operation of the view may run several.
	repositoryConsent = 30 * time.Second
)

// repositoryPane is the workspace's repository view: history, line staging, blame, conflicts, interactive rebase and bisect, from nsgo-onegit. The Git pane stays the place for pull requests and shipping.
type repositoryPane struct {
	cx  *core.Scope
	app *state.AppState
	// open is the view of the workspace whose repository tab is open, kept while another tab shows, and failed why its repository could not be read.
	open   *core.Signal[*openRepository]
	failed *core.Signal[string]
	// holds are the operations waiting for the user to let them run beside a session, the first one asked about.
	holds *core.Signal[[]*repositoryHold]
	// layout is the view's own state as JSON.
	layout *core.Persisted[string]
}

type openRepository struct {
	workspace protocol.Workspace
	view      *gitview.View
	host      *daemonHost
	// top is the checkout's top directory as git spells it, empty until it is known, and prefix the workspace's folder below it, empty or ending in a slash.
	top, prefix string
	// begun is the write of the view that was let run, by its number.
	begun uint64
	// consented is until when, and beside which sessions, the user let operations run.
	consentedUntil time.Time
	consentedNames []string
}

type repositoryHold struct {
	names  []string
	answer func(run bool)
}

func newRepositoryPane(cx *core.Scope, app *state.AppState) *repositoryPane {
	return &repositoryPane{
		cx: cx, app: app,
		open:   core.NewSignal[*openRepository](cx, nil),
		failed: core.NewSignal(cx, ""),
		holds:  core.NewSignalFunc(cx, []*repositoryHold(nil), nil),
		layout: core.NewPersisted(cx, "kaji.repositoryView", "", core.PersistOptions{}),
	}
}

// keeper holds the view for as long as the workspace's repository tab is open. It shows nothing itself.
func (p *repositoryPane) keeper() core.Node {
	workspace := core.NewMemo(p.cx, p.app.RepositoryPaneWorkspace)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		id := workspace.Get()
		cx.Untrack(func() {
			if ws := p.app.SelectedWorkspace(); id != "" && ws != nil && ws.ID == id {
				p.start(cx, *ws)
			}
		})
		return core.Group{}
	})
}

// start opens ws's repository until cx ends.
func (p *repositoryPane) start(cx *core.Scope, ws protocol.Workspace) {
	app := p.app
	r := &openRepository{workspace: ws}
	r.host = newDaemonHost(app, ws.ID, func(ctx context.Context, dir string) (bool, error) { return p.hold(ctx, r, dir) })
	var remembered gitview.State
	_ = json.Unmarshal([]byte(p.layout.GetUntracked()), &remembered)
	r.view = gitview.New(gitview.Options{
		// A write goes on when the tab closes, and its end is still to be told.
		Dispatch: app.Scope.Post,
		Host:     r.host,
		Language: app.LanguagePref.GetUntracked(),
		State:    remembered,
		OnState: func(s gitview.State) {
			if data, err := json.Marshal(s); err == nil {
				_ = p.layout.Set(string(data))
			}
		},
		OnWrite: func(string, string) {
			r.host.endWrite()
			app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
		},
		OpenFile:     func(path string) error { p.openPath(r, path); return nil },
		RevealFile:   func(path string) { p.reveal(r, path) },
		OpenWorktree: p.openWorktree,
		Toaster:      app.Toasts,
		// Between the refs and the app's side panels a row has no room for the author's name and the hash, which would cut off the branch labels.
		CompactCommitRows: true,
	})
	r.view.Bind(cx)
	p.failed.Set("")
	p.open.Set(r)

	ready := core.NewSignal(cx, false)
	ctx, cancel := context.WithCancel(context.Background())
	cx.Cleanup(func() {
		cancel()
		for _, h := range p.holds.GetUntracked() {
			h.answer(false)
		}
		p.open.Set(nil)
		r.view.Close()
	})
	go func() {
		top, prefix, err := repositoryTop(ctx, r.host, ws.Cwd)
		cx.Post(func() {
			if err != nil {
				p.failed.Set(err.Error())
				return
			}
			r.top, r.prefix = top, prefix
			r.view.SetPath(top)
			ready.Set(true)
		})
	}()

	cx.Effect(func() {
		language := app.LanguagePref.Get()
		r.view.SetLanguage(language)
		r.host.setLanguage(language)
	})
	// The daemon watches the checkout, so what a session, a terminal or the Git pane does to it arrives as its status.
	seen := core.NewMemoFunc(cx, func() protocol.CheckoutStatus {
		st := app.CheckoutStatus.Get()
		if st == nil {
			return protocol.CheckoutStatus{}
		}
		return protocol.CheckoutStatus{HeadSHA: st.HeadSHA, Branch: st.Branch, Upstream: st.Upstream, Ahead: st.Ahead, Behind: st.Behind, StagedCount: st.StagedCount, ModifiedCount: st.ModifiedCount, Untracked: st.Untracked, Additions: st.Additions, Deletions: st.Deletions, ConflictFiles: st.ConflictFiles, Operation: st.Operation}
	}, sameCheckout)
	var stopReload func() bool
	reload := func() {
		if stopReload != nil {
			stopReload()
		}
		stopReload = cx.AfterFunc(repositoryReloadDelay, func() {
			stopReload = nil
			if r.top != "" {
				r.view.Reload()
			}
		})
	}
	first := true
	cx.Effect(func() {
		seen.Get()
		if first {
			first = false
			return
		}
		reload()
	})
	// The status only counts lines, so an edit that keeps the counts shows in the diff alone. It is followed while the view is on screen.
	following := core.NewMemo(cx, func() workspace.LiveDiffKey {
		if !ready.Get() || !app.RepositoryPaneShown() {
			return workspace.LiveDiffKey{}
		}
		return workspace.LiveDiffKey{Cwd: r.top, Connected: app.ConnStatus.Get() == "connected", ConnGen: app.ConnGen.Get()}
	})
	cx.Effect(func() {
		k := following.Get()
		cl := app.Client()
		if k.Cwd == "" || !k.Connected || cl == nil {
			return
		}
		workspace.FollowCheckoutDiff(cx, app, cl, protocol.CheckoutDiffSubscribeRequest{Cwd: k.Cwd, Mode: protocol.DiffModeWorkingTree, ChangesOnly: true}, func(protocol.CheckoutDiffResponse) {
			if p.open.GetUntracked() == r {
				reload()
			}
		}, func(error) {})
	})
}

func sameCheckout(a, b protocol.CheckoutStatus) bool {
	return a.HeadSHA == b.HeadSHA && a.Branch == b.Branch && a.Upstream == b.Upstream && a.Ahead == b.Ahead && a.Behind == b.Behind && a.StagedCount == b.StagedCount && a.ModifiedCount == b.ModifiedCount && a.Untracked == b.Untracked && a.Additions == b.Additions && a.Deletions == b.Deletions && a.Operation == b.Operation && slices.Equal(a.ConflictFiles, b.ConflictFiles)
}

// repositoryTop is the top directory of the worktree at cwd, which the view works in, and what leads from there to cwd: nothing or a path ending in a slash.
func repositoryTop(ctx context.Context, h host.Host, cwd string) (top, prefix string, err error) {
	var out, errOut strings.Builder
	code, err := h.Run(ctx, host.Command{Name: "git", Args: []string{"rev-parse", "--show-toplevel", "--show-prefix"}, Dir: cwd, Stdout: &out, Stderr: &errOut})
	if err != nil {
		return "", "", err
	}
	if code != 0 {
		return "", "", errors.New(strings.TrimSpace(errOut.String()))
	}
	top, prefix, _ = strings.Cut(strings.ReplaceAll(out.String(), "\r\n", "\n"), "\n")
	return top, strings.TrimSuffix(prefix, "\n"), nil
}

// repositoryWorktrees are the top directories of the worktrees of the repository at top. Without them a session in one inside the checkout is taken to work in the checkout, which only asks once too often.
func repositoryWorktrees(ctx context.Context, h host.Host, top string) []string {
	var out strings.Builder
	if code, err := h.Run(ctx, host.Command{Name: "git", Args: []string{"worktree", "list", "--porcelain"}, Dir: top, Stdout: &out}); err != nil || code != 0 {
		return nil
	}
	var trees []string
	for line := range strings.Lines(out.String()) {
		if tree, ok := strings.CutPrefix(strings.TrimRight(line, "\r\n"), "worktree "); ok {
			trees = append(trees, tree)
		}
	}
	return trees
}

// hold lets a change of the checkout at dir, or of the workspace's own when dir is empty, be made at once while no session works there, and otherwise once the user agrees, which waited reports. A write of the view that has begun is not held again: stopped halfway, it could leave the user's changes in a stash.
func (p *repositoryPane) hold(ctx context.Context, r *openRepository, dir string) (waited bool, err error) {
	listCtx, cancel := context.WithTimeout(ctx, time.Minute)
	worktrees := repositoryWorktrees(listCtx, r.host, dir)
	cancel()
	answered, asked := make(chan bool, 1), false
	h := &repositoryHold{answer: func(run bool) {
		select {
		case answered <- run:
		default:
		}
	}}
	drop := func() {
		p.holds.Update(func(holds []*repositoryHold) []*repositoryHold {
			return slices.DeleteFunc(slices.Clone(holds), func(other *repositoryHold) bool { return other == h })
		})
	}
	p.app.Scope.Post(func() {
		if ctx.Err() != nil {
			h.answer(false)
			return
		}
		writing := r.view.Writing()
		if writing != 0 && r.begun == writing {
			h.answer(true)
			return
		}
		id, tops := "", []string{dir}
		if dir == "" || dir == r.top || dir == r.workspace.Cwd {
			id, tops = r.workspace.ID, []string{r.top, r.namedTop()}
		}
		h.names = p.app.SessionsWorkingIn(id, tops, worktrees)
		if len(h.names) == 0 || time.Now().Before(r.consentedUntil) && slices.Equal(h.names, r.consentedNames) {
			r.begun = writing
			h.answer(true)
			return
		}
		if p.open.GetUntracked() != r {
			// The tab closed before the write changed anything, and there is nowhere left to ask.
			h.answer(false)
			return
		}
		asked = true
		answer := h.answer
		h.answer = func(run bool) {
			if run {
				r.begun = writing
				r.consentedUntil, r.consentedNames = time.Now().Add(repositoryConsent), h.names
			}
			drop()
			answer(run)
		}
		p.holds.Update(func(holds []*repositoryHold) []*repositoryHold { return append(slices.Clip(holds), h) })
	})
	select {
	case run := <-answered:
		if !run {
			return asked, errors.New(r.host.messages().RepositorySessionHeld())
		}
		return asked, nil
	case <-ctx.Done():
		p.app.Scope.Post(drop)
		return false, ctx.Err()
	}
}

// namedTop is the checkout's top directory as the workspace spells it, which differs from git's when a link leads there.
func (r *openRepository) namedTop() string {
	cwd := strings.TrimRight(host.ToSlash(r.host.os, r.workspace.Cwd), "/")
	if top, ok := strings.CutSuffix(cwd+"/", "/"+r.prefix); ok && r.prefix != "" {
		return top
	}
	return cwd
}

// workspacePath is path, on the daemon's machine, relative to the workspace's folder. inCheckout tells a file elsewhere in the checkout, which the workspace does not show, from one outside it.
func (r *openRepository) workspacePath(path string) (rel string, inWorkspace, inCheckout bool) {
	below := func(dir string) (string, bool) {
		dir = strings.TrimRight(host.ToSlash(r.host.os, dir), "/")
		if dir == "" {
			return "", false
		}
		return strings.CutPrefix(host.ToSlash(r.host.os, path)+"/", dir+"/")
	}
	if rel, ok := below(r.workspace.Cwd); ok {
		return strings.TrimSuffix(rel, "/"), true, true
	}
	rel, ok := below(r.top)
	if !ok {
		return "", false, false
	}
	rel, inWorkspace = strings.CutPrefix(rel, r.prefix)
	return strings.TrimSuffix(rel, "/"), inWorkspace, true
}

// openPath opens a file of the workspace in the editor and shows a folder in the file tree. The view also hands over copies of files from commits, which it wrote on this machine. It runs off the graph.
func (p *repositoryPane) openPath(r *openRepository, path string) {
	rel, inWorkspace, inCheckout := r.workspacePath(path)
	if !inCheckout {
		if filepath.IsAbs(path) {
			copied := (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/")}).String()
			p.app.Scope.Post(func() { p.app.Scope.OpenURL(copied, nil) })
		}
		return
	}
	if !inWorkspace {
		p.outsideWorkspace(path)
		return
	}
	info, err := r.host.Stat(context.Background(), path)
	p.app.Scope.Post(func() {
		switch {
		case err != nil:
			p.app.NotifyError(err.Error())
		case info.IsDir():
			p.showInFiles(rel)
		default:
			p.app.OpenFile(rel)
		}
	})
}

func (p *repositoryPane) reveal(r *openRepository, path string) {
	switch rel, inWorkspace, inCheckout := r.workspacePath(path); {
	case inWorkspace:
		p.app.Scope.Post(func() { p.showInFiles(rel) })
	case inCheckout:
		p.outsideWorkspace(path)
	}
}

// outsideWorkspace says why a file of the checkout does not open: the editor and the file tree end at the workspace's folder.
func (p *repositoryPane) outsideWorkspace(path string) {
	p.app.Scope.Post(func() { p.app.NotifyError(locales.RepositoryOutsideWorkspace(p.cx, path)) })
}

func (p *repositoryPane) showInFiles(rel string) {
	p.app.ExplorerOpen.Set(true)
	p.app.RevealInExplorer(rel)
}

// openWorktree goes to the workspace of the worktree at path.
func (p *repositoryPane) openWorktree(path string) {
	path = host.ToSlash("windows", path)
	for _, ws := range p.app.Workspaces.GetUntracked() {
		if !ws.Archived && host.ToSlash("windows", ws.Cwd) == path {
			p.app.OpenWorkspacePane(ws.ID, state.PaneRepository)
			return
		}
	}
	p.app.NotifyError(locales.RepositoryNoWorkspace(p.cx, path))
}

// node shows the kept view.
func (p *repositoryPane) node(cx *core.Scope) core.Node {
	app, colors := p.app, ui.ColorsOf(cx)
	return core.View{
		TestID: "pane-repository",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				r := p.open.Get()
				if r == nil {
					return repositoryUnavailable(cx)
				}
				// The view binds keys of its own as it mounts. The app's shortcuts are bound again after it, so that those of the same key stay the app's.
				cx.Post(func() { app.Shell.ShortcutsRebind.Update(func(n int) int { return n + 1 }) })
				return core.Group{
					core.View{
						Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
						Children: []core.Node{
							theme.Icon(lucide.GitBranch, 15, colors.Muted),
							core.Text{ContentFunc: func() string {
								if st := app.CheckoutStatus.Get(); st != nil {
									return st.Branch
								}
								return ""
							}, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
							r.view.ToolbarUtilities(cx),
						},
					},
					core.Show{When: func() bool { return p.failed.Get() != "" }, Then: func(cx *core.Scope) core.Node {
						return core.View{TestID: "repository-failed", Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(24)}, Children: []core.Node{
							theme.Textf(p.failed.Get, 13, ui.Regular, colors.Muted),
						}}
					}, Else: func(cx *core.Scope) core.Node { return r.view.Node() }},
				}
			}),
			p.holdDialog(cx),
		},
	}
}

// holdDialog asks before an operation changes a checkout a session is working in.
func (p *repositoryPane) holdDialog(cx *core.Scope) core.Node {
	asked := func() *repositoryHold {
		if holds := p.holds.Get(); len(holds) > 0 {
			return holds[0]
		}
		return nil
	}
	answer := func(run bool) {
		if holds := p.holds.GetUntracked(); len(holds) > 0 {
			holds[0].answer(run)
		}
	}
	// An operation is not left waiting behind a tab that no longer shows.
	cx.Cleanup(func() {
		for _, h := range p.holds.GetUntracked() {
			h.answer(false)
		}
	})
	return motion.AlertDialog{
		TestID:    "repository-session-confirm",
		Open:      func() bool { return asked() != nil },
		TitleFunc: func() string { return locales.RepositorySessionTitle(cx) },
		DescriptionFunc: func() string {
			if h := asked(); h != nil {
				return locales.RepositorySessionDesc(cx, strings.Join(h.names, ", "))
			}
			return ""
		},
		OnOpenChange: func(open bool, reason base.Reason) {
			if !open && reason != base.ReasonSelect {
				answer(false)
			}
		},
		Actions: []ui.AlertAction{
			{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { answer(false) }},
			{TestID: "repository-session-confirm-run", TextFunc: func() string { return locales.RepositorySessionContinue(cx) }, Role: core.AlertDestructive, Variant: ui.ButtonDanger, OnPress: func() { answer(true) }},
		},
	}
}
