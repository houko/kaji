package workspace

import (
	"cmp"
	"context"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"slices"
	"strconv"
	"strings"

	basediff "github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uidiff "github.com/nsgo-dev/nsgo/ui/diff"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// diffScopeTurnPrefix starts a scope picker value that selects a turn; the prefix alone is the latest turn.
const diffScopeTurnPrefix = "turn:"

// diffTreeMinPaneWidth is the narrowest diff pane that shows the file tree beside the stacked diffs.
const diffTreeMinPaneWidth = 600

// diffNav moves through the stacked diffs for the Review keys (shortcuts_review.go): from file to file, and from change to change across files.
type diffNav struct {
	// stack is the stack's scroll view.
	stack *core.Ref
	// file steps to the next or previous file and reports whether there was one; diffFilesView sets it while it shows files.
	file func(step int) bool
	// hunks are the changes of each file diff on screen.
	hunks map[*diffFileHunks]bool
}

// diffFileHunks are one file diff's changes: its path, its body and diff view, and the changes' boxes in the view, which the view reports as they move.
type diffFileHunks struct {
	path   string
	body   *core.Ref
	view   *basediff.Ref
	bounds []basediff.HunkBounds
}

// diffHunkMark is a change in the stack: its file, its first line and side, and its top's distance below the top of the stack's viewport.
type diffHunkMark struct {
	path string
	side protocol.ReviewNoteSide
	line int
	top  core.Points
}

// hunk scrolls the next (step 1) or previous (step -1) change below or above the top of the stack's viewport to its top, and reports it; ok is false when there is none that way.
func (n *diffNav) hunk(step int) (diffHunkMark, bool) {
	view, ok := n.stack.Bounds()
	if !ok {
		return diffHunkMark{}, false
	}
	type entry struct {
		mark  diffHunkMark
		owner *diffFileHunks
		box   core.Bounds
	}
	var marks []entry
	for h := range n.hunks {
		body, ok := h.body.Bounds()
		if !ok {
			continue
		}
		hunks := h.view.Hunks()
		for _, b := range h.bounds {
			if b.Index < 0 || b.Index >= len(hunks) {
				continue
			}
			hk := hunks[b.Index]
			m := diffHunkMark{path: h.path, side: protocol.ReviewNoteSideNew, line: max(hk.NewStart-1, 0), top: body.Origin.Y + b.Bounds.Origin.Y - view.Origin.Y}
			if hk.NewLines == 0 {
				m.side, m.line = protocol.ReviewNoteSideOld, max(hk.OldStart-1, 0)
			}
			marks = append(marks, entry{mark: m, owner: h, box: b.Bounds})
		}
	}
	slices.SortFunc(marks, func(a, b entry) int { return cmp.Compare(a.mark.top, b.mark.top) })
	pick := -1
	for i, e := range marks {
		if step > 0 && e.mark.top > 1 {
			pick = i
			break
		}
		if step < 0 && e.mark.top < -1 {
			pick = i
		}
	}
	if pick < 0 {
		return diffHunkMark{}, false
	}
	e := marks[pick]
	e.owner.body.RevealBox(e.box, core.RevealOptions{Vertical: core.ScrollAlignStart})
	return e.mark, true
}

// GitOp runs one git mutation on the selected workspace's checkout and refreshes the diff.
type GitOp func(op func(ctx context.Context, cwd string) error, okMsg string)

// RefreshCheckout reads the selected workspace's checkout again. Goroutines may call it, so the selection is read on the graph goroutine.
func RefreshCheckout(app *state.AppState) {
	app.Scope.Post(func() {
		if ws := app.SelectedWorkspace(); ws != nil {
			app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
		}
	})
}

// DiffGitOp runs a git command of a page about changes on the selected workspace's checkout, and reads that again.
func DiffGitOp(app *state.AppState) GitOp {
	return func(op func(ctx context.Context, cwd string) error, okMsg string) {
		ws := app.GitWorkspace()
		if ws == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), state.GitChangeTimeout)
			defer cancel()
			if err := op(ctx, ws.Cwd); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				if okMsg != "" {
					app.NotifyInfo(okMsg)
				}
			})
			RefreshCheckout(app)
		}()
	}
}

// diffScopeSelect picks what the Review pane compares, remembered per workspace: the branch against its base with uncommitted edits (the default), the latest session turn or one earlier turn, the uncommitted changes, the index, or the branch's commits (t3code's DiffPanel scope picker).
func diffScopeSelect(cx *core.Scope, app *state.AppState, refresh func()) core.Node {
	return motion.Select[string]{
		TestID: "diff-mode-select",
		Style:  core.Style{Width: core.Pt(220), Height: core.Pt(28), FontSize: 12},
		Value: func() string {
			if mode := app.DiffMode.Get(); mode != protocol.DiffModeTurn {
				return string(mode)
			}
			return diffScopeTurnPrefix + app.DiffReview.TurnID.Get()
		},
		OnChange: func(v string) {
			if id, ok := strings.CutPrefix(v, diffScopeTurnPrefix); ok {
				app.DiffReview.ChooseMode(protocol.DiffModeTurn, id)
			} else {
				app.DiffReview.ChooseMode(protocol.CheckoutDiffMode(v), "")
			}
			refresh()
		},
		OptionsFunc: func() []ui.Option[string] {
			opts := []ui.Option[string]{
				{Value: string(protocol.DiffModeAll), Label: locales.DiffAllChanges(cx), TestID: "diff-scope-" + string(protocol.DiffModeAll)},
				{Value: diffScopeTurnPrefix, Label: locales.DiffLatestTurn(cx), TestID: "diff-scope-latest-turn"},
				{Value: string(protocol.DiffModeWorkingTree), Label: locales.DiffWorkingTree(cx), TestID: "diff-scope-" + string(protocol.DiffModeWorkingTree)},
				{Value: string(protocol.DiffModeStaged), Label: locales.DiffStaged(cx), TestID: "diff-scope-" + string(protocol.DiffModeStaged)},
				{Value: string(protocol.DiffModeBranchBase), Label: locales.DiffBranchBase(cx), TestID: "diff-scope-" + string(protocol.DiffModeBranchBase)},
			}
			colors := ui.ColorsOf(cx)
			for _, t := range app.DiffReview.Turns.Get() {
				prompt := ClipEllipsis(t.Prompt, 40)
				opts = append(opts, ui.Option[string]{
					Value:    diffScopeTurnPrefix + t.TurnID,
					Label:    locales.DiffTurnOption(cx, strconv.Itoa(t.Number), prompt),
					Group:    locales.DiffTurnsGroup(cx),
					TestID:   "diff-scope-turn-" + t.TurnID,
					Trailing: theme.Text(turnStatLabel(cx, t), 11, ui.Regular, colors.Muted),
				})
			}
			return opts
		},
	}
}

// turnStatLabel is a turn's "+N −M · K files" summary (t3code DiffStatLabel), or that it is still running.
func turnStatLabel(cx *core.Scope, t state.TurnDiff) string {
	if t.Running() {
		return locales.DiffTurnInProgress(cx)
	}
	if t.Stat == nil {
		return ""
	}
	return locales.DiffTurnStat(cx, strconv.Itoa(t.Stat.Additions), strconv.Itoa(t.Stat.Deletions), t.Stat.Files)
}

// DiffSharesWorktree reports whether the turn shown ran beside another session in the same checkout (tracked).
func DiffSharesWorktree(app *state.AppState) bool {
	if app.DiffMode.Get() != protocol.DiffModeTurn {
		return false
	}
	t := app.DiffReview.SelectedTurn()
	return t != nil && t.Stat != nil && t.Stat.SharedWorktree
}

// diffSharedWorktreeHint warns that a turn diff includes other sessions' edits, when another session ran in the same checkout during the turn.
func diffSharedWorktreeHint(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return DiffSharesWorktree(app) },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "diff-shared-worktree",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(5, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					theme.Icon(lucide.Users, 13, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
					theme.Textf(func() string { return locales.DiffSharedWorktree(cx) }, 12, ui.Regular, colors.Muted),
				},
			}
		},
	}
}

// DiffEmptyText says why there is no file to show (tracked).
func DiffEmptyText(cx *core.Scope, app *state.AppState) string {
	switch {
	case app.DiffReview.Error.Get() != nil:
		if app.DiffReview.Error.Get().Code == protocol.CheckoutErrCheckpointMissing {
			return locales.DiffCheckpointMissing(cx)
		}
		return app.DiffReview.Error.Get().Message
	case app.DiffMode.Get() == protocol.DiffModeTurn && app.DiffReview.SelectedTurn() == nil:
		return locales.DiffNoTurns(cx)
	case app.DiffReview.Loading.Get():
		return locales.DiffLoading(cx)
	case len(app.DiffFiles.Get()) > 0:
		return locales.DiffOnlyTests(cx)
	}
	return locales.DiffNoChanges(cx)
}

// DiffEmptyProblem reports whether something is in the way of the changes, rather than there being none: they could not be read, or there is no turn to show (tracked).
func DiffEmptyProblem(app *state.AppState) bool {
	return app.DiffReview.Error.Get() != nil || app.DiffMode.Get() == protocol.DiffModeTurn && app.DiffReview.SelectedTurn() == nil
}

// DiffRetryable reports whether reading the changes again may help: a checkpoint that is gone stays gone (tracked).
func DiffRetryable(app *state.AppState) bool {
	e := app.DiffReview.Error.Get()
	return e != nil && e.Code != protocol.CheckoutErrCheckpointMissing
}

// diffEmptyState explains why the pane shows no file: they are still being read or could not be, a turn checkpoint the repository no longer holds, no turn to show, only test files changed while they are hidden, or no changes at all.
func diffEmptyState(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	problem := func() bool { return DiffEmptyProblem(app) }
	return core.Show{
		When: func() bool { return app.DiffReview.Loading.Get() && !problem() },
		Then: func(cx *core.Scope) core.Node {
			return PaneLoading("diff-loading", colors.Muted, func() string { return DiffEmptyText(cx, app) })
		},
		Else: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "diff-empty",
				Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8, Padding: core.All(16)},
				Children: []core.Node{
					core.Show{When: func() bool { return !problem() }, Then: func(*core.Scope) core.Node { return motion.Dial(cx, "pane-diff") }},
					theme.IconOf(func() *core.SVG {
						if problem() {
							return lucide.TriangleAlert()
						}
						return lucide.CircleCheck()
					}, 24, func() core.Color {
						if problem() {
							return theme.StatusWarning(cx.Dark())
						}
						return theme.StatusSuccess(cx.Dark())
					}),
					theme.Textf(func() string { return DiffEmptyText(cx, app) }, 14, ui.Medium, colors.Text),
					core.Show{When: func() bool { return DiffRetryable(app) }, Then: func(cx *core.Scope) core.Node {
						return motion.Action{TestID: "diff-retry", TextFunc: func() string { return locales.GitReadRetry(cx) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: app.DiffReview.Retry}
					}},
				},
			}
		},
	}
}

// PaneLoading stands in the middle of a pane for what is still being read; label is read out for it.
func PaneLoading(id string, tint func() core.Color, label func() string) core.Node {
	return core.View{TestID: id, Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{
		ui.Spinner{Size: 20, LineWidth: 2, Tint: tint, LabelFunc: label},
	}}
}

// orderDiffFiles lists files in the order the stack shows them (state.OrderedPaths): the paths of order first, then the file tree's order, generated files last, keeping a path's staged and unstaged entries together.
func orderDiffFiles(files []protocol.CheckoutDiffFile, order []string) []protocol.CheckoutDiffFile {
	if len(files) <= 1 {
		return files
	}
	firstIdx := make(map[string]int, len(files))
	var nextIdx []int
	for i := range files {
		p := strings.Trim(files[i].Path, "/")
		if prev, exists := firstIdx[p]; !exists {
			firstIdx[p] = i
		} else {
			if nextIdx == nil {
				nextIdx = make([]int, len(files))
				for j := range nextIdx {
					nextIdx[j] = -1
				}
			}
			cur := prev
			for nextIdx[cur] >= 0 {
				cur = nextIdx[cur]
			}
			nextIdx[cur] = i
		}
	}
	out := make([]protocol.CheckoutDiffFile, 0, len(files))
	for _, p := range state.OrderedPaths(files, order) {
		idx, ok := firstIdx[strings.Trim(p, "/")]
		if !ok {
			continue
		}
		out = append(out, files[idx])
		if nextIdx != nil {
			for idx = nextIdx[idx]; idx >= 0; idx = nextIdx[idx] {
				out = append(out, files[idx])
			}
		}
	}
	return out
}

// diffLanguageForPath maps common file extensions to Chroma canonical lexer names so uidiff.View hits O(1) lexers.Get instead of scanning 300+ glob patterns in lexers.Match. Unrecognized paths fall back to p unchanged.
func diffLanguageForPath(p string) string {
	dot := strings.LastIndexByte(p, '.')
	if dot < 0 || dot == len(p)-1 {
		return p
	}
	if slash := strings.LastIndexByte(p, '/'); slash > dot {
		return p
	}
	switch strings.ToLower(p[dot+1:]) {
	case "go":
		return "go"
	case "ts":
		return "typescript"
	case "tsx":
		return "tsx"
	case "js", "mjs", "cjs":
		return "javascript"
	case "jsx":
		return "jsx"
	case "py":
		return "python"
	case "rs":
		return "rust"
	case "json":
		return "json"
	case "yaml", "yml":
		return "yaml"
	case "toml":
		return "toml"
	case "md", "markdown":
		return "markdown"
	case "sh", "bash", "zsh":
		return "bash"
	case "css":
		return "css"
	case "scss":
		return "scss"
	case "html", "htm":
		return "html"
	case "xml":
		return "xml"
	case "sql":
		return "sql"
	case "swift":
		return "swift"
	case "c", "h":
		return "c"
	case "cpp", "cc", "cxx", "hpp":
		return "cpp"
	case "java":
		return "java"
	case "kt", "kts":
		return "kotlin"
	case "rb":
		return "ruby"
	case "php":
		return "php"
	case "cs":
		return "csharp"
	case "proto":
		return "protobuf"
	case "graphql", "gql":
		return "graphql"
	case "tf":
		return "terraform"
	case "lua":
		return "lua"
	case "zig":
		return "zig"
	case "dart":
		return "dart"
	case "txt", "log":
		return "plaintext"
	}
	return p
}

// DiffStatusLetter returns a single-character git diff status badge.
func DiffStatusLetter(status string) string {
	switch status {
	case "added":
		return "A"
	case "deleted":
		return "D"
	case "renamed":
		return "R"
	case "untracked":
		return "U"
	}
	return "M"
}

func DiffStatusColor(cx *core.Scope, status string) core.Color {
	switch status {
	case "added", "untracked":
		return theme.StatusSuccess(cx.Dark())
	case "deleted":
		return theme.StatusDanger(cx.Dark())
	}
	return theme.StatusWarning(cx.Dark())
}

// diffCounts shows a file's or folder's added and deleted line counts.
func diffCounts(cx *core.Scope, additions, deletions func() int) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, Gap: 4, FlexShrink: core.NoShrink},
		Children: []core.Node{
			core.Text{ContentFunc: func() string { return "+" + strconv.Itoa(additions()) }, Style: core.Style{FontFamily: ui.Mono, FontSize: 10.5},
				StyleFunc: func() core.Style { return core.Style{Color: theme.StatusSuccess(cx.Dark())} }},
			core.Text{ContentFunc: func() string { return "−" + strconv.Itoa(deletions()) }, Style: core.Style{FontFamily: ui.Mono, FontSize: 10.5},
				StyleFunc: func() core.Style { return core.Style{Color: theme.StatusDanger(cx.Dark())} }},
		},
	}
}

// diffFilesView shows the changed files as a folder tree beside their diffs stacked one under another (t3code DiffFileTree and DiffPanel): choosing a file in the tree scrolls to its diff, and each diff collapses on its own. Generated files come last, greyed in the tree and closed under one "N generated files" row in the stack.
func diffFilesView(cx *core.Scope, app *state.AppState, files func() []protocol.CheckoutDiffFile, runGitOp GitOp, notes diffNoteHooks, hooks diffStackHooks) core.Node {
	colors := ui.ColorsOf(cx)
	paneWidth := core.NewSignal(cx, core.Points(0))
	refs := map[string]*core.Ref{}
	generatedOpen := core.NewSignal(cx, false)
	selected := app.SelectedDiffPath
	if hooks.commit != nil {
		selected = hooks.commit.selected
	}
	versionOpen, version := core.NewSignal(cx, false), core.NewSignalFunc(cx, protocol.CheckoutDiffFile{}, nil)
	hooks.version = func(f protocol.CheckoutDiffFile) {
		version.Set(f)
		versionOpen.Set(true)
	}
	type partitionedFiles struct {
		authored  []protocol.CheckoutDiffFile
		generated []protocol.CheckoutDiffFile
	}
	partitioned := core.NewMemoFunc(cx, func() partitionedFiles {
		all := files()
		p := partitionedFiles{authored: make([]protocol.CheckoutDiffFile, 0, len(all))}
		for _, f := range all {
			if f.Generated {
				p.generated = append(p.generated, f)
			} else {
				p.authored = append(p.authored, f)
			}
		}
		return p
	}, func(a, b partitionedFiles) bool {
		return diffFilesEqual(a.authored, b.authored) && diffFilesEqual(a.generated, b.generated)
	})
	authored := func() []protocol.CheckoutDiffFile { return partitioned.Get().authored }
	generated := func() []protocol.CheckoutDiffFile { return partitioned.Get().generated }
	if hooks.commit == nil && notes.anchored == nil {
		notes.anchored = newAnchoredNotesMemo(cx, app).Get
	}
	checkout := core.NewMemo(cx, app.CheckoutID).Get
	revealNow := func(p string) bool {
		r := refs[p]
		if r != nil {
			r.Reveal(core.RevealOptions{Vertical: core.ScrollAlignStart, Animated: true})
		}
		return r != nil
	}
	// reveal scrolls to a file's diff, first opening the generated files when it is one of them: its section mounts with the next commit, so the reveal waits for it.
	reveal := func(p string) {
		selected.Set(p)
		if revealNow(p) {
			return
		}
		if slices.ContainsFunc(core.Untracked(cx, generated), func(f protocol.CheckoutDiffFile) bool { return f.Path == p }) {
			generatedOpen.Set(true)
			app.Scope.Post(func() { revealNow(p) })
		}
	}

	type diffTreeIndex struct {
		roots     []*state.DiffTreeNode
		rootKeys  []any
		byKey     map[string]*state.DiffTreeNode
		childKeys map[string][]any
	}
	treeIdx := core.NewMemoFunc(cx, func() diffTreeIndex {
		roots := state.BuildDiffTree(files())
		ix := diffTreeIndex{
			roots:     roots,
			rootKeys:  make([]any, len(roots)),
			byKey:     make(map[string]*state.DiffTreeNode, len(roots)*2+4),
			childKeys: make(map[string][]any, len(roots)+4),
		}
		var walk func(ns []*state.DiffTreeNode, dst []any)
		walk = func(ns []*state.DiffTreeNode, dst []any) {
			for i, n := range ns {
				dst[i] = n.Key
				ix.byKey[n.Key] = n
				if len(n.Children) > 0 {
					ck := make([]any, len(n.Children))
					walk(n.Children, ck)
					ix.childKeys[n.Key] = ck
				}
			}
		}
		walk(roots, ix.rootKeys)
		return ix
	}, nil)
	closedDirs := core.NewSignalFunc(cx, map[string]bool{}, nil)
	motion.Reflow(cx, func() { closedDirs.Get() })
	selection := ui.NewSelection(cx, false)
	// A note picked in the notes list opens its file.
	if notes.reveal != nil {
		cx.Effect(func() {
			p := notes.reveal.Get()
			if p == "" {
				return
			}
			cx.Untrack(func() {
				notes.reveal.Set("")
				reveal(p)
			})
		})
	}
	cx.Effect(func() {
		key, _ := selection.Cursor().(string)
		p, ok := strings.CutPrefix(key, "f:")
		if !ok {
			return
		}
		cx.Untrack(func() { reveal(p) })
	})
	node := func(key any) *state.DiffTreeNode {
		k, _ := key.(string)
		return treeIdx.Get().byKey[k]
	}

	tree := ui.Tree{
		TestID:      "diff-file-tree",
		Label:       locales.DiffChangedFiles(cx),
		ToggleLabel: locales.DiffToggleFolder(cx),
		Selection:   selection,
		Roots:       func() []any { return treeIdx.Get().rootKeys },
		Children: func(key any) []any {
			k, _ := key.(string)
			return treeIdx.Get().childKeys[k]
		},
		Expanded: func(key any) bool { k, _ := key.(string); return !closedDirs.Get()[k] },
		OnExpand: func(key any, expanded bool) {
			k, _ := key.(string)
			closedDirs.Update(func(m map[string]bool) map[string]bool {
				next := make(map[string]bool, len(m)+1)
				for kk, v := range m {
					next[kk] = v
				}
				if expanded {
					delete(next, k)
				} else {
					next[k] = true
				}
				return next
			})
		},
		RowLabel: func(key any) string {
			if n := node(key); n != nil {
				return n.Path
			}
			return ""
		},
		Row: func(cx *core.Scope, item ui.TreeItem) core.Node {
			type treeRowMeta struct {
				name      string
				dir       bool
				status    string
				additions int
				deletions int
				generated bool
			}
			cur := core.NewMemo(cx, func() treeRowMeta {
				if n := node(item.Key()); n != nil {
					return treeRowMeta{
						name:      n.Name,
						dir:       n.Dir,
						status:    n.Status,
						additions: n.Additions,
						deletions: n.Deletions,
						generated: n.Generated,
					}
				}
				return treeRowMeta{}
			}).Get
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					theme.IconOf(func() *core.SVG {
						if cur().dir {
							return lucide.Folder()
						}
						return lucide.File()
					}, 13, colors.Muted),
					core.Text{ContentFunc: func() string { return cur().name }, MaxLines: 1,
						Style: core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						StyleFunc: func() core.Style {
							if cur().generated {
								return core.Style{Color: colors.Muted()}
							}
							return core.Style{Color: colors.Text()}
						}},
					diffCounts(cx, func() int { return cur().additions }, func() int { return cur().deletions }),
					core.Show{
						When: func() bool { return !cur().dir },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{ContentFunc: func() string { return DiffStatusLetter(cur().status) },
								Style:     core.Style{FontFamily: ui.Mono, FontSize: 10.5, FontWeight: core.FontWeightSemibold, Width: core.Pt(10)},
								StyleFunc: func() core.Style { return core.Style{Color: DiffStatusColor(cx, cur().status)} }}
						},
					},
				},
			}
		},
		Style: core.Style{FlexGrow: 1},
	}

	section := func(cx *core.Scope, item func() protocol.CheckoutDiffFile, _ func() int) core.Node {
		ref := &core.Ref{}
		path := item().Path
		if refs[path] == nil {
			refs[path] = ref
		}
		cx.Cleanup(func() {
			if refs[path] == ref {
				delete(refs, path)
			}
		})
		return core.View{Ref: ref, Children: []core.Node{diffFileSection(cx, app, checkout, item, runGitOp, notes, hooks)}}
	}
	type diffSectionKey struct {
		staged bool
		path   string
	}
	sectionKey := func(f protocol.CheckoutDiffFile) diffSectionKey {
		return diffSectionKey{staged: f.Staged, path: f.Path}
	}
	// j and k step through the files in the stack's order, selecting each in the tree.
	hooks.nav.file = func(step int) bool {
		fs := files()
		if len(fs) == 0 {
			return false
		}
		at := max(slices.IndexFunc(fs, func(f protocol.CheckoutDiffFile) bool { return f.Path == selected.GetUntracked() }), 0)
		next := at + step
		if next < 0 || next >= len(fs) {
			return false
		}
		p := fs[next].Path
		selection.Set("f:" + p)
		reveal(p)
		return true
	}
	cx.Cleanup(func() { hooks.nav.file = nil })
	stack := core.Scroll{
		Ref:    hooks.nav.stack,
		TestID: "diff-file-stack",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		// A stack scrolled away from its first file is being read, so a first ranking no longer reorders it on its own.
		OnScroll: func(e core.ScrollEvent) {
			if scrolled := e.Offset.Y > 1; scrolled != hooks.scrolled.GetUntracked() {
				hooks.scrolled.Set(scrolled)
			}
		},
		Children: []core.Node{
			core.View{
				Ref: hooks.top,
				Children: []core.Node{
					core.Each(authored, sectionKey, section),
					core.Show{
						When: func() bool { return len(generated()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{Children: []core.Node{
								diffGeneratedGroupHeader(cx, func() int { return len(generated()) }, generatedOpen),
								motion.Reveal{
									When: generatedOpen.Get,
									Then: func(cx *core.Scope) core.Node {
										return core.View{Children: []core.Node{core.Each(generated, sectionKey, section)}}
									},
								},
							}}
						},
					},
				},
			},
		},
	}

	return core.View{
		Style:    core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		OnLayout: func(b core.Bounds) { paneWidth.Set(b.Size.Width) },
		Children: []core.Node{
			core.Show{
				When: func() bool { return paneWidth.Get() >= diffTreeMinPaneWidth },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Width: core.Pt(236), FlexShrink: core.NoShrink, MinHeight: core.Pt(0), Borders: core.Edges{Right: 1}},
						StyleFunc: func() core.Style {
							return core.Style{BorderColors: core.EdgeColors{Right: colors.Line()}}
						},
						Children: []core.Node{tree},
					}
				},
			},
			stack,
			fileVersionDialog(cx, app, versionOpen, version),
		},
	}
}

// diffFileSection is one file of the stacked diffs: a header with its path, counts and actions, and its diff unless collapsed.
func diffFileSection(cx *core.Scope, app *state.AppState, checkout func() string, file func() protocol.CheckoutDiffFile, runGitOp GitOp, notes diffNoteHooks, hooks diffStackHooks) core.Node {
	colors := ui.ColorsOf(cx)
	readOnly := hooks.commit != nil
	var collapsed func() bool
	var toggle func()
	if readOnly {
		collapsed = core.NewMemo(cx, func() bool { return hooks.commit.closed.Get()[file().Path] }).Get
		toggle = func() { hooks.commit.setClosed(file().Path, !collapsed()) }
	} else {
		collapsed = core.NewMemo(cx, func() bool { return app.DiffReview.Collapsed(checkout(), file()) }).Get
		toggle = func() { app.DiffReview.SetCollapsed(checkout(), file().Path, !collapsed()) }
	}
	// The stack keys sections by path, so a section's test IDs stay put.
	path := core.Untracked(cx, file).Path
	id := func(part string) string { return "diff-file-" + part + "-" + path }
	gitButton := func(part string, icon func() *core.SVG, label func() string, op func(cl *client.Client, ctx context.Context, cwd string, paths []string) error) core.Node {
		return motion.IconButton{
			TestID:    id(part),
			Icon:      icon,
			Size:      24,
			LabelFunc: label,
			OnPress: func() {
				cl := app.Client()
				if cl == nil {
					return
				}
				p := app.CheckoutPath(file().Path)
				runGitOp(func(ctx context.Context, cwd string) error { return op(cl, ctx, cwd, []string{p}) }, "")
			},
		}
	}

	return core.View{
		TestID:    "diff-file-" + path,
		Style:     core.Style{Borders: core.Edges{Bottom: 1}},
		StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(4, 10), MinHeight: core.Pt(34)},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset()}
				},
				Children: []core.Node{
					motion.Button{
						TestID: id("toggle"),
						LabelFunc: func() string {
							if collapsed() {
								return locales.DiffExpandFile(cx)
							}
							return locales.DiffCollapseFile(cx)
						},
						Expanded: func() bool { return !collapsed() },
						OnPress:  func(core.PressEvent) { toggle() },
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0),
							Padding: core.Symmetric(2, 4), CornerRadius: 6},
						StyleFunc: func() core.Style {
							return core.Style{Hover: &core.Style{Background: colors.Hover()}}
						},
						Children: []core.Node{
							theme.IconOf(func() *core.SVG {
								if collapsed() {
									return lucide.ChevronRight()
								}
								return lucide.ChevronDown()
							}, 14, colors.Muted),
							core.Text{ContentFunc: func() string { return DiffStatusLetter(file().Status) },
								Style:     core.Style{FontFamily: ui.Mono, FontSize: 11, FontWeight: core.FontWeightSemibold},
								StyleFunc: func() core.Style { return core.Style{Color: DiffStatusColor(cx, file().Status)} }},
							core.Text{
								ContentFunc: func() string {
									f := file()
									if f.OldPath != "" {
										return f.OldPath + " → " + f.Path
									}
									return f.Path
								},
								MaxLines: 1,
								Style:    core.Style{FontFamily: ui.Mono, FontSize: 12, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
								StyleFunc: func() core.Style {
									if file().Generated {
										return core.Style{Color: colors.Muted()}
									}
									return core.Style{Color: colors.Text()}
								},
							},
							diffCounts(cx, func() int { return file().Additions }, func() int { return file().Deletions }),
							core.Show{
								When: func() bool { return !readOnly && app.DiffReview.ViewedChanged(checkout(), file()) },
								Then: func(cx *core.Scope) core.Node {
									return motion.Badge{TextFunc: func() string { return locales.DiffFileChanged(cx) }, Variant: ui.BadgeWarn}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink},
						Children: []core.Node{
							motion.IconButton{
								TestID:    id("copy"),
								Icon:      lucide.Copy,
								Size:      24,
								LabelFunc: func() string { return locales.DiffCopyPath(cx) },
								OnPress:   func() { cx.SetClipboard(file().Path) },
							},
							core.Show{
								When: func() bool { return readOnly || app.DiffMode.Get() == protocol.DiffModeTurn },
								Then: func(cx *core.Scope) core.Node {
									return motion.IconButton{
										TestID:    id("version"),
										Icon:      lucide.FileClock,
										Size:      24,
										LabelFunc: func() string { return locales.DiffViewVersion(cx) },
										Disabled:  func() bool { return !hasVersion(file()) },
										OnPress:   func() { hooks.version(file()) },
									}
								},
							},
							core.Show{
								When: func() bool { return !readOnly },
								Then: func(cx *core.Scope) core.Node {
									return core.Group{
										motion.IconButton{
											TestID:    id("open"),
											Icon:      lucide.SquarePen,
											Size:      24,
											LabelFunc: func() string { return locales.DiffOpenInEditor(cx) },
											Disabled:  func() bool { return file().Status == "deleted" },
											OnPress:   func() { app.OpenFile(app.WorkspacePath(file().Path)) },
										},
										core.Show{
											When: func() bool { return file().Staged },
											Then: func(cx *core.Scope) core.Node {
												return gitButton("unstage", lucide.Minus, func() string { return locales.DiffUnstageFile(cx) }, (*client.Client).UnstageFiles)
											},
											Else: func(cx *core.Scope) core.Node {
												return gitButton("stage", lucide.Plus, func() string { return locales.DiffStageFile(cx) }, (*client.Client).StageFiles)
											},
										},
										core.Show{
											When: func() bool { return app.DiffMode.Get() == protocol.DiffModeWorkingTree && !file().Staged },
											Then: func(cx *core.Scope) core.Node {
												return gitButton("discard", lucide.Undo2, func() string { return locales.DiffDiscard(cx) }, (*client.Client).DiscardFiles)
											},
										},
										motion.Checkbox{
											TestID:   id("viewed"),
											Checked:  func() bool { return app.DiffReview.Viewed(checkout(), file()) },
											OnChange: func(v bool) { app.DiffReview.SetViewed(checkout(), file(), v) },
											TextFunc: func() string { return locales.DiffViewed(cx) },
										},
									}
								},
							},
						},
					},
				},
			},
			core.Show{
				When: func() bool { return !collapsed() },
				Then: func(cx *core.Scope) core.Node { return diffFileBody(cx, app, file, notes, hooks) },
			},
		},
	}
}

// diffFileBody is one stacked file's diff, with its inline review annotations. A uidiff.View has no height of its own: its rows scroll in an absolutely positioned core.Scroll (nsgo base/diff/view.go:453-455), so the body starts at an estimated height, takes the content height the view reports through OnScroll, and the pane's scroll view scrolls the whole stack (https://github.com/nsgo-dev/nsgo/issues/3021). Each file gets its own view, built from the file's whole old and new content, under the stack's own header with its viewed state, collapse and notices, rather than one multi-file Patch view.
func diffFileBody(cx *core.Scope, app *state.AppState, file func() protocol.CheckoutDiffFile, notes diffNoteHooks, hooks diffStackHooks) core.Node {
	height := core.NewSignal(cx, core.Points(160))
	sized := core.Style{Width: core.Pct(100)}
	styleFunc := func() core.Style { return core.Style{Height: core.Pt(height.Get())} }
	onScroll := func(e core.ScrollEvent) {
		if h := e.ContentSize.Height; h > 0 {
			height.Set(h)
		}
	}
	fileFn := func() *protocol.CheckoutDiffFile { f := file(); return &f }
	path := core.NewMemo(cx, func() string { return file().Path }).Get
	lang := core.NewMemo(cx, func() string { return diffLanguageForPath(path()) }).Get
	// The view reports its changes' boxes, which n and p step through across the stack.
	hunks := &diffFileHunks{path: core.Untracked(cx, file).Path, body: &core.Ref{}, view: &basediff.Ref{}}
	hooks.nav.hunks[hunks] = true
	cx.Cleanup(func() { delete(hooks.nav.hunks, hunks) })
	onHunks := func(b []basediff.HunkBounds) { hunks.bounds = b }
	showsPatch := core.NewMemo(cx, func() bool { return DiffShowsPatch(app, file()) }).Get
	var annotations func() []basediff.Annotation
	if notes.anchored != nil {
		annotations = reviewNoteAnnotationsWith(cx, notes.anchored, path)
	} else {
		annotations = core.NewMemoFunc(cx, ReviewNoteAnnotations(app, path), slices.Equal).Get
	}
	selectLines := func(lines *basediff.LineRange) { notes.selectLines(file().Path, lines) }
	renderAnnotation := func(cx *core.Scope, a basediff.Annotation) core.Node {
		return reviewNoteCardWith(cx, app, notes.anchored, path, a.ID)
	}
	renderAdd := func(cx *core.Scope, lines basediff.LineRange) core.Node {
		return motion.IconButton{
			Icon:    lucide.MessageSquarePlus,
			Size:    20,
			Label:   locales.DiffReviewComment(cx),
			OnPress: func() { notes.start(file().Path, lines) },
		}
	}
	// The notes and the whitespace choice belong to the review of the workspace's own changes.
	if hooks.commit != nil {
		showsPatch = core.NewMemo(cx, func() bool { return file().TooLarge }).Get
		annotations, selectLines, renderAnnotation, renderAdd = nil, nil, nil, nil
	}
	withheld := core.NewMemo(cx, func() bool { return DiffWithheld(file()) }).Get
	showsImages := core.NewMemo(cx, func() bool { return DiffShowsImages(file()) }).Get
	oldVal := core.NewMemo(cx, func() string { return file().OldContent }).Get
	newVal := core.NewMemo(cx, func() string { return file().NewContent }).Get
	return core.View{
		Children: []core.Node{
			diffFileNotice(cx, fileFn, hooks),
			core.Show{When: showsImages, Then: func(cx *core.Scope) core.Node { return DiffImages(cx, app, file, false) }},
			// The diff's own box, which its changes' boxes are in.
			core.View{Ref: hunks.body, Children: []core.Node{core.Show{
				When: func() bool { return !withheld() },
				Then: func(cx *core.Scope) core.Node {
					return core.Show{
						When: showsPatch,
						Then: func(cx *core.Scope) core.Node {
							return patchDiffView(cx, app, fileFn, onScroll, styleFunc, hunks.view, onHunks)
						},
						Else: func(cx *core.Scope) core.Node {
							return atCodeSize(app, func(_ *core.Scope, size core.Points) core.Node {
								return uidiff.View{
									TestID:                "diff-viewer",
									OldValue:              oldVal,
									NewValue:              newVal,
									LanguageFunc:          lang,
									UnifiedFunc:           app.DiffUnified.Get,
									SoftWrapFunc:          app.DiffReview.WrapLines.Get,
									Selectable:            true,
									FontFamily:            app.CodeFamily(),
									FontSize:              size,
									Annotations:           annotations,
									RenderAnnotation:      renderAnnotation,
									RenderAddAnnotation:   renderAdd,
									OnLineSelectionChange: selectLines,
									OnScroll:              onScroll,
									OnHunkBoundsChange:    onHunks,
									Ref:                   hunks.view,
									Style:                 sized,
									StyleFunc:             styleFunc,
								}
							})
						},
					}
				},
			}}},
		},
	}
}

// turnDiffChip is the compact "+N −M · K files" summary under a finished turn's reply; pressing it opens the diff pane scoped to that turn (t3code DiffStatLabel in the chat timeline).
func turnDiffChip(cx *core.Scope, app *state.AppState, turnID func() string) core.Node {
	colors := ui.ColorsOf(cx)
	turn := func() *state.TurnDiff {
		id := turnID()
		if id == "" {
			return nil
		}
		return app.DiffReview.TurnByID(id)
	}
	return core.Show{
		When: func() bool { t := turn(); return t != nil && !t.Running() && t.Stat != nil && t.Stat.Files > 0 },
		Then: func(cx *core.Scope) core.Node {
			return motion.Button{
				TestID:    "turn-diff-chip-" + core.Untracked(cx, turnID),
				LabelFunc: func() string { return locales.DiffViewTurnChanges(cx) },
				OnPress:   func(core.PressEvent) { app.DiffReview.OpenTurn(turnID()) },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(2, 8), CornerRadius: 999, BorderWidth: 1},
				StyleFunc: func() core.Style {
					return core.Style{BorderColor: colors.Line(), Hover: &core.Style{Background: colors.Hover()}}
				},
				Children: []core.Node{
					theme.Icon(lucide.FileDiff, 12, colors.Muted),
					theme.Textf(func() string {
						if t := turn(); t != nil {
							return turnStatLabel(cx, *t)
						}
						return ""
					}, 11, ui.Regular, colors.Muted),
					core.Show{
						When: func() bool { t := turn(); return t != nil && t.Stat != nil && t.Stat.SharedWorktree },
						Then: func(cx *core.Scope) core.Node {
							return theme.Icon(lucide.Users, 12, func() core.Color { return theme.StatusWarning(cx.Dark()) })
						},
					},
				},
			}
		},
	}
}
