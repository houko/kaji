package workspace

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	uieditor "github.com/nsgo-dev/nsgo/ui/editor"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// commitStack is what a commit's files keep to themselves in the stack of diffs: the review pane's selected and closed files belong to the workspace's own changes.
type commitStack struct {
	selected *core.Signal[string]
	closed   *core.Signal[map[string]bool]
}

func newCommitStack(cx *core.Scope) *commitStack {
	return &commitStack{selected: core.NewSignal(cx, ""), closed: core.NewSignalFunc(cx, map[string]bool{}, nil)}
}

func (c *commitStack) setClosed(path string, closed bool) {
	c.closed.Update(func(m map[string]bool) map[string]bool {
		next := maps.Clone(m)
		next[path] = closed
		return next
	})
}

// commitFilesView shows the files of the chosen commit as the review pane shows changed files, to read only.
func (g *GitOps) commitFilesView(cx *core.Scope) core.Node {
	files := core.NewMemoFunc(cx, func() []protocol.CheckoutDiffFile {
		if d := g.commitDiff.Get(); d != nil {
			return orderDiffFiles(d.Files, nil)
		}
		return nil
	}, nil)
	hooks := diffStackHooks{
		nav:      &diffNav{stack: &core.Ref{}, hunks: map[*diffFileHunks]bool{}},
		scrolled: core.NewSignal(cx, false),
		top:      &core.Ref{},
		load:     g.loadCommitFile,
		loading:  func(f protocol.CheckoutDiffFile) bool { return g.commitLoads.Get()[f.Path] },
		commit:   newCommitStack(cx),
	}
	return core.View{
		TestID:   "git-commit-diff-viewer",
		Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{diffKindsBar(cx, files.Get), diffFilesView(cx, g.app, files.Get, nil, diffNoteHooks{}, hooks)},
	}
}

// loadCommitFile loads a file the commit's diff left out.
func (g *GitOps) loadCommitFile(f protocol.CheckoutDiffFile) {
	cl, d := g.app.Client(), g.commitDiff.GetUntracked()
	if cl == nil || d == nil || g.commitLoads.GetUntracked()[f.Path] {
		return
	}
	cwd, sha := d.Cwd, d.Sha
	setLoading := func(on bool) {
		g.commitLoads.Update(func(m map[string]bool) map[string]bool {
			next := maps.Clone(m)
			next[f.Path] = on
			return next
		})
	}
	setLoading(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := cl.CommitFileDiff(ctx, cwd, sha, f.Path, f.OldPath)
		g.app.Scope.Post(func() {
			setLoading(false)
			cur := g.commitDiff.GetUntracked()
			if cur == nil || cur.Cwd != cwd || cur.Sha != sha {
				return
			}
			if err != nil {
				g.app.NotifyError(err.Error())
				return
			}
			next := *cur
			next.Files = withLoadedFiles(cur.Files, resp.Files)
			g.commitDiff.Set(&next)
		})
	}()
}

// withLoadedFiles puts the files loaded on request in the place of the ones left out. A file stays in its group: its header, which says whether it is generated, shows only once it is loaded.
func withLoadedFiles(files, loaded []protocol.CheckoutDiffFile) []protocol.CheckoutDiffFile {
	out := slices.Clone(files)
	for _, full := range loaded {
		if i := slices.IndexFunc(out, func(f protocol.CheckoutDiffFile) bool { return f.Path == full.Path }); i >= 0 {
			full.Generated, full.GeneratedReason = out[i].Generated, out[i].GeneratedReason
			out[i] = full
		}
	}
	return out
}

// hasVersion reports whether a diff carries the text its file had after the change.
func hasVersion(f protocol.CheckoutDiffFile) bool {
	return f.Status != "deleted" && !f.Binary && !f.Deferred && !f.TooLarge
}

// fileVersionDialog shows the whole text a file had after the change on show. It is a window of its own rather than an editor tab, which stands for the file on disk and could be saved over it.
func fileVersionDialog(cx *core.Scope, app *state.AppState, open *core.Signal[bool], file *core.Signal[protocol.CheckoutDiffFile]) core.Node {
	return motion.Dialog{
		TestID:          "diff-file-version",
		Open:            open.Get,
		OnOpenChange:    func(v bool, _ base.Reason) { open.Set(v) },
		TitleFunc:       func() string { return file.Get().Path },
		DescriptionFunc: func() string { return locales.DiffVersionReadOnly(cx) },
		StyleFunc: func() core.Style {
			if win := cx.Env().Window(); win.Width > 0 {
				return core.Style{Width: core.Pt(min(win.Width-120, 1000))}
			}
			return core.Style{Width: core.Pt(860)}
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					h := core.Points(560)
					if win := cx.Env().Window(); win.Height > 0 {
						h = max(win.Height-260, 200)
					}
					return core.Style{Height: core.Pt(h), MinWidth: core.Pt(0)}
				},
				Children: []core.Node{atCodeSize(app, func(_ *core.Scope, size core.Points) core.Node {
					return uieditor.Editor{
						TestID:       "diff-file-version-text",
						Value:        func() string { return file.Get().NewContent },
						LanguageFunc: func() string { return file.Get().Path },
						Label:        locales.DiffViewVersion(cx),
						ReadOnly:     true,
						SoftWrapFunc: app.DiffReview.WrapLines.Get,
						FontFamily:   app.CodeFamily(),
						FontSize:     size,
						Style:        core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
					}
				})},
			},
		},
		Footer: []core.Node{motion.Action{TestID: "diff-file-version-close", TextFunc: func() string { return locales.ActionClose(cx) }, OnPress: func() { open.Set(false) }}},
	}
}
