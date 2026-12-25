package workspace

import (
	"context"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// diffRankTimeout bounds one ranking request, which may wait on the metadata model.
const diffRankTimeout = 2 * time.Minute

// diffStackHooks connect the stacked diffs to the pane's file order and the loading of deferred files.
type diffStackHooks struct {
	// scrolled is whether the stack is scrolled away from its first file: the reader is in it, so a first ranking waits behind the apply button rather than reordering it.
	scrolled *core.Signal[bool]
	// top is the stack's content, revealed to scroll back to the first file.
	top *core.Ref
	// load fetches a deferred file's diff, and loading reports one in flight.
	load    func(f protocol.CheckoutDiffFile)
	loading func(f protocol.CheckoutDiffFile) bool
	// nav moves through the stack for the Review keys.
	nav *diffNav
	// commit is set for the files of a commit, which can only be read.
	commit *commitStack
	// version shows the whole text of a file as the diff has it.
	version func(f protocol.CheckoutDiffFile)
}

// scrollTop scrolls the stack back to its first file.
func (h diffStackHooks) scrollTop() {
	h.top.RevealBox(core.Bounds{Size: core.Size{Width: 1, Height: 1}}, core.RevealOptions{Vertical: core.ScrollAlignStart, Animated: true})
}

// orderedDiffFiles is the pane's files in the order the stack shows them: the applied importance order while Importance order is on, else the file tree's, generated files last either way.
func orderedDiffFiles(app *state.AppState, files []protocol.CheckoutDiffFile) []protocol.CheckoutDiffFile {
	var order []string
	if app.DiffReview.Order.Get() == state.DiffOrderImportance {
		order = app.DiffReview.AppliedOrder()
	}
	return orderDiffFiles(files, order)
}

func diffFilesEqual(a, b []protocol.CheckoutDiffFile) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// visibleDiffFiles are the diff's files in the stack's order, loaded diffs swapped in and test files left out while Hide tests is on.
func visibleDiffFiles(cx *core.Scope, app *state.AppState, loads *generatedLoads) *core.Memo[[]protocol.CheckoutDiffFile] {
	return core.NewMemoFunc(cx, func() []protocol.CheckoutDiffFile {
		files := loads.substitute(app, app.DiffFiles.Get())
		if app.DiffReview.HideTests.Get() {
			kept := make([]protocol.CheckoutDiffFile, 0, len(files))
			for _, f := range files {
				if !state.IsTestPath(f.Path) {
					kept = append(kept, f)
				}
			}
			files = kept
		}
		return orderedDiffFiles(app, files)
	}, diffFilesEqual)
}

// diffOrderSelect switches the stack between the file tree's order and the importance order (Amp's smart diff file ordering).
func diffOrderSelect(cx *core.Scope, app *state.AppState) core.Node {
	return motion.Select[string]{
		TestID:    "diff-order-select",
		Style:     core.Style{Width: core.Pt(170), Height: core.Pt(28), FontSize: 12},
		LabelFunc: func() string { return locales.DiffFileOrder(cx) },
		Value:     app.DiffReview.Order.Get,
		OnChange: func(v string) {
			_ = app.DiffReview.Order.Set(v)
			// Choosing the importance order is the reader's own reorder, so the latest ranking of the scope shows at once.
			if v == state.DiffOrderImportance {
				app.DiffReview.ApplyPending()
			}
		},
		OptionsFunc: func() []ui.Option[string] {
			return []ui.Option[string]{
				{Value: state.DiffOrderTree, Label: locales.DiffOrderTree(cx), TestID: "diff-order-" + state.DiffOrderTree},
				{Value: state.DiffOrderImportance, Label: locales.DiffOrderImportance(cx), TestID: "diff-order-" + state.DiffOrderImportance},
			}
		},
	}
}

// diffApplyOrderButton offers a ranking that orders the shown diff differently from the stack, so files never move while being read; applying it scrolls back to the first file.
func diffApplyOrderButton(cx *core.Scope, app *state.AppState, files func() []protocol.CheckoutDiffFile, hooks diffStackHooks) core.Node {
	return core.Show{
		When: func() bool {
			return app.DiffReview.Order.Get() == state.DiffOrderImportance && app.DiffReview.PendingOrder(files()) != nil
		},
		Then: func(cx *core.Scope) core.Node {
			return motion.Action{
				TestID:   "diff-apply-order",
				TextFunc: func() string { return locales.DiffApplyFileOrder(cx) },
				Icon:     lucide.ListOrdered,
				Variant:  ui.ButtonSecondary,
				Size:     ui.SizeSmall,
				OnPress: func() {
					app.DiffReview.ApplyPending()
					hooks.scrollTop()
				},
			}
		},
	}
}

// requestDiffRanking asks the daemon to rank the shown diff's files while Importance order is on, once the diff has settled (its turn ended) and has protocol.DiffRankMinFiles to DiffRankMaxFiles files, and stores the answer for its scope. A scope's first ranking shows at once while the stack is still at its first file; any other waits behind diffApplyOrderButton.
func requestDiffRanking(cx *core.Scope, app *state.AppState, scrolled *core.Signal[bool]) {
	inFlight := map[string]bool{}
	cx.Effect(func() {
		if app.DiffReview.Order.Get() != state.DiffOrderImportance || !app.DiffReview.RankSettled() {
			return
		}
		files := app.DiffFiles.Get()
		scope := app.DiffReview.RankScope()
		ws := app.SelectedWorkspace()
		rank := state.DiffRankFiles(files)
		if scope == "" || ws == nil || len(rank) < protocol.DiffRankMinFiles || len(rank) > protocol.DiffRankMaxFiles {
			return
		}
		hash := state.DiffOrderHash(files)
		if r, ok := app.DiffReview.Ranked(scope); ok && r.Hash == hash {
			return
		}
		// One ranking runs per scope at a time: a diff that changed meanwhile is ranked again once the answer is stored, so a burst of edits asks the metadata model once more rather than once per edit.
		key := scope
		cl := core.Untracked(cx, app.Client)
		if cl == nil || inFlight[key] {
			return
		}
		inFlight[key] = true
		cwd := ws.Cwd
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), diffRankTimeout)
			defer cancel()
			resp, err := cl.RankDiffFiles(ctx, protocol.CheckoutDiffRankRequest{Cwd: cwd, Scope: scope, Files: rank})
			app.Scope.Post(func() {
				delete(inFlight, key)
				if err != nil || resp.Source == protocol.DiffRankSourceSkipped {
					return
				}
				// The pane may have moved on, or the diff changed, while the ranking ran: it is kept for its scope but only shown on the diff it was made from.
				current := core.Untracked(cx, app.DiffReview.RankScope) == scope && state.DiffOrderHash(app.DiffFiles.GetUntracked()) == hash
				fresh := current && !scrolled.GetUntracked() && len(core.Untracked(cx, app.DiffReview.AppliedOrder)) == 0
				app.DiffReview.StoreRanking(scope, hash, resp.Paths, fresh)
			})
		}()
	})
	// A new scope's stack starts at its first file.
	cx.Effect(func() {
		app.DiffReview.RankScope()
		cx.Untrack(func() { scrolled.Set(false) })
	})
}

// generatedLoads keeps the diffs of deferred files the reader loaded, generated or left out of a very large diff, keyed by scope, side and what the deferred file changes from and to, so a changed file defers again.
type generatedLoads struct {
	loaded  *core.Signal[map[string]protocol.CheckoutDiffFile]
	loading *core.Signal[map[string]bool]
}

func generatedLoadKey(app *state.AppState, f protocol.CheckoutDiffFile) string {
	return app.DiffReview.RankScope() + "\x00" + strconv.FormatBool(f.Staged) + "\x00" + f.Path + "\x00" + state.DiffFileFingerprint(f) + "\x00" + f.OldBlob + "\x00" + strconv.Itoa(f.Additions) + "\x00" + strconv.Itoa(f.Deletions)
}

func newGeneratedLoads(cx *core.Scope) *generatedLoads {
	return &generatedLoads{
		loaded:  core.NewSignalFunc(cx, map[string]protocol.CheckoutDiffFile{}, nil),
		loading: core.NewSignalFunc(cx, map[string]bool{}, nil),
	}
}

// substitute swaps deferred files for their loaded diffs. It tracks.
func (g *generatedLoads) substitute(app *state.AppState, files []protocol.CheckoutDiffFile) []protocol.CheckoutDiffFile {
	loaded := g.loaded.Get()
	if len(loaded) == 0 {
		return files
	}
	out := make([]protocol.CheckoutDiffFile, len(files))
	for i, f := range files {
		out[i] = f
		if full, ok := loaded[generatedLoadKey(app, f)]; ok && f.Deferred {
			out[i] = full
		}
	}
	return out
}

func (g *generatedLoads) isLoading(app *state.AppState, f protocol.CheckoutDiffFile) bool {
	return g.loading.Get()[generatedLoadKey(app, f)]
}

// load asks the daemon for one deferred file's full diff in the pane's scope.
func (g *generatedLoads) load(app *state.AppState, f protocol.CheckoutDiffFile) {
	cl := app.Client()
	ws := app.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	paths := []string{f.Path}
	if f.OldPath != "" {
		// git finds a rename only with both of its paths.
		paths = append(paths, f.OldPath)
	}
	req, ok := app.DiffReview.Request(protocol.CheckoutDiffRequest{Cwd: ws.Cwd, BaseRef: ws.BaseBranch, IgnoreWhitespace: app.DiffIgnoreWhitespace.GetUntracked(), Paths: paths, LoadGenerated: true})
	if !ok {
		return
	}
	key := core.Untracked(app.Scope, func() string { return generatedLoadKey(app, f) })
	setFlag := func(on bool) {
		g.loading.Update(func(m map[string]bool) map[string]bool {
			next := make(map[string]bool, len(m)+1)
			for k, v := range m {
				next[k] = v
			}
			if on {
				next[key] = true
			} else {
				delete(next, key)
			}
			return next
		})
	}
	setFlag(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := cl.CheckoutDiff(ctx, req)
		app.Scope.Post(func() {
			setFlag(false)
			if err != nil {
				app.NotifyError(err.Error())
				return
			}
			for _, full := range resp.Files {
				if full.Path != f.Path || full.Staged != f.Staged {
					continue
				}
				// A header can show only now that the file is generated. It stays where it was opened instead of moving into the closed group of generated files.
				full.Generated, full.GeneratedReason = f.Generated, f.GeneratedReason
				g.loaded.Update(func(m map[string]protocol.CheckoutDiffFile) map[string]protocol.CheckoutDiffFile {
					next := make(map[string]protocol.CheckoutDiffFile, len(m)+1)
					for k, v := range m {
						next[k] = v
					}
					next[key] = full
					return next
				})
			}
		})
	}()
}

// diffGeneratedGroupHeader is the "N generated files" row that opens and closes the generated files at the end of the stack.
func diffGeneratedGroupHeader(cx *core.Scope, count func() int, open *core.Signal[bool]) core.Node {
	colors := ui.ColorsOf(cx)
	return motion.Button{
		TestID:    "diff-generated-group",
		LabelFunc: func() string { return locales.DiffGeneratedFiles(cx, count()) },
		Expanded:  open.Get,
		OnPress:   func(core.PressEvent) { open.Update(func(v bool) bool { return !v }) },
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 14), Borders: core.Edges{Bottom: 1}},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}, Hover: &core.Style{Background: colors.Hover()}}
		},
		Children: []core.Node{
			theme.IconOf(func() *core.SVG {
				if open.Get() {
					return lucide.ChevronDown()
				}
				return lucide.ChevronRight()
			}, 14, colors.Muted),
			theme.Icon(lucide.FileCog, 13, colors.Muted),
			theme.Textf(func() string { return locales.DiffGeneratedFiles(cx, count()) }, 12, ui.Medium, colors.Muted),
		},
	}
}
