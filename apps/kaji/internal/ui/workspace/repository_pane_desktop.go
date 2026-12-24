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
	// holds are the operations waiting for the user to let them run beside an agent, the first one asked about.
	holds *core.Signal[[]*repositoryHold]
	// layout is the view's own state as JSON.
	layout *core.Persisted[string]
}

type openRepository struct {
	workspace protocol.Workspace
	view      *gitview.View
	host      *daemonHost
	top       string
	// consented is until when, and beside which agents, the user let operations run.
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
	r.host = newDaemonHost(app, ws.ID, func(ctx context.Context, dir string) error { return p.hold(ctx, r, dir) })
	var remembered gitview.State
	_ = json.Unmarshal([]byte(p.layout.GetUntracked()), &remembered)
	r.view = gitview.New(gitview.Options{
		Dispatch: cx.Post,
		Host:     r.host,
		Language: app.LanguagePref.GetUntracked(),
		State:    remembered,
		OnState: func(s gitview.State) {
			if data, err := json.Marshal(s); err == nil {
				_ = p.layout.Set(string(data))
			}
		},
		OnWrite:      func(string, string) { app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch) },
		OpenFile:     func(path string) error { p.openPath(r, path); return nil },
		RevealFile:   func(path string) { p.reveal(r, path) },
		OpenWorktree: p.openWorktree,
		Toaster:      app.Toasts,
	})
	r.view.Bind(cx)
	p.failed.Set("")
	p.open.Set(r)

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
		top, err := repositoryTop(ctx, r.host, ws.Cwd)
		cx.Post(func() {
			if err != nil {
				p.failed.Set(err.Error())
				return
			}
			r.top = top
			r.view.SetPath(top)
		})
	}()

	cx.Effect(func() {
		language := app.LanguagePref.Get()
		r.view.SetLanguage(language)
		r.host.setLanguage(language)
	})
	// The daemon watches the checkout, so what an agent, a terminal or the Git pane does to it arrives as its status.
	seen := core.NewMemoFunc(cx, func() protocol.CheckoutStatus {
		st := app.CheckoutStatus.Get()
		if st == nil {
			return protocol.CheckoutStatus{}
		}
		return protocol.CheckoutStatus{HeadSHA: st.HeadSHA, Branch: st.Branch, Upstream: st.Upstream, Ahead: st.Ahead, Behind: st.Behind, StagedCount: st.StagedCount, ModifiedCount: st.ModifiedCount, Untracked: st.Untracked, Additions: st.Additions, Deletions: st.Deletions, ConflictFiles: st.ConflictFiles, Operation: st.Operation}
	}, sameCheckout)
	first, pending := true, 0
	cx.Effect(func() {
		seen.Get()
		if first {
			first = false
			return
		}
		pending++
		mine := pending
		cx.AfterFunc(repositoryReloadDelay, func() {
			if mine == pending && r.top != "" {
				r.view.Reload()
			}
		})
	})
}

func sameCheckout(a, b protocol.CheckoutStatus) bool {
	return a.HeadSHA == b.HeadSHA && a.Branch == b.Branch && a.Upstream == b.Upstream && a.Ahead == b.Ahead && a.Behind == b.Behind && a.StagedCount == b.StagedCount && a.ModifiedCount == b.ModifiedCount && a.Untracked == b.Untracked && a.Additions == b.Additions && a.Deletions == b.Deletions && a.Operation == b.Operation && slices.Equal(a.ConflictFiles, b.ConflictFiles)
}

// repositoryTop is the top directory of the worktree at cwd, which the view works in.
func repositoryTop(ctx context.Context, h host.Host, cwd string) (string, error) {
	var out, errOut strings.Builder
	code, err := h.Run(ctx, host.Command{Name: "git", Args: []string{"rev-parse", "--show-toplevel"}, Dir: cwd, Stdout: &out, Stderr: &errOut})
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", errors.New(strings.TrimSpace(errOut.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// hold lets an operation of r's view on the checkout at dir run at once while no agent works there, and otherwise once the user agrees.
func (p *repositoryPane) hold(ctx context.Context, r *openRepository, dir string) error {
	answered := make(chan bool, 1)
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
		if p.open.GetUntracked() != r || ctx.Err() != nil {
			h.answer(false)
			return
		}
		id := r.workspace.ID
		if dir != "" && dir != r.top && dir != r.workspace.Cwd {
			id = ""
		}
		h.names = p.app.AgentsWorkingIn(id, dir)
		if len(h.names) == 0 || time.Now().Before(r.consentedUntil) && slices.Equal(h.names, r.consentedNames) {
			h.answer(true)
			return
		}
		answer := h.answer
		h.answer = func(run bool) {
			if run {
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
			return errors.New(r.host.messages().RepositoryAgentHeld())
		}
		return nil
	case <-ctx.Done():
		p.app.Scope.Post(drop)
		return ctx.Err()
	}
}

// workspacePath is path, on the daemon's machine, relative to the workspace, or false outside it.
func (r *openRepository) workspacePath(path string) (string, bool) {
	path = host.ToSlash(r.host.os, path)
	for _, root := range []string{r.workspace.Cwd, r.top} {
		root = strings.TrimRight(host.ToSlash(r.host.os, root), "/")
		if rel, ok := strings.CutPrefix(path, root+"/"); ok && root != "" {
			return rel, true
		}
	}
	return "", false
}

// openPath opens a file of the workspace in the editor and shows a folder in the file tree. The view also hands over copies of files from commits, which it wrote on this machine. It runs off the graph.
func (p *repositoryPane) openPath(r *openRepository, path string) {
	rel, ok := r.workspacePath(path)
	if !ok {
		if filepath.IsAbs(path) {
			copied := (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/")}).String()
			p.app.Scope.Post(func() { p.app.Scope.OpenURL(copied, nil) })
		}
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
	if rel, ok := r.workspacePath(path); ok {
		p.app.Scope.Post(func() { p.showInFiles(rel) })
	}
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

// holdDialog asks before an operation changes a checkout an agent is working in.
func (p *repositoryPane) holdDialog(cx *core.Scope) core.Node {
	asked := func() *repositoryHold {
		if holds := p.holds.Get(); len(holds) > 0 {
			return holds[0]
		}
		return nil
	}
	// A second operation joining within the first frame must not run the dialog's Open again, which would leave it transparent.
	open := core.NewMemo(cx, func() bool { return asked() != nil })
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
		TestID:    "repository-agent-confirm",
		Open:      open.Get,
		TitleFunc: func() string { return locales.RepositoryAgentTitle(cx) },
		DescriptionFunc: func() string {
			if h := asked(); h != nil {
				return locales.RepositoryAgentDesc(cx, strings.Join(h.names, ", "))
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
			{TestID: "repository-agent-confirm-run", TextFunc: func() string { return locales.RepositoryAgentContinue(cx) }, Role: core.AlertDestructive, Variant: ui.ButtonDanger, OnPress: func() { answer(true) }},
		},
	}
}
