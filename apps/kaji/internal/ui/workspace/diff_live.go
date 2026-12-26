package workspace

import (
	"context"
	"sync"
	"time"

	basediff "github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uidiff "github.com/nsgo-dev/nsgo/ui/diff"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// liveDiffKey identifies what the diff pane subscribes to; a change resubscribes.
type liveDiffKey struct {
	checkout         string // CheckoutID
	cwd, base        string
	mode             protocol.CheckoutDiffMode
	ignoreWhitespace bool
	// fromRef and toRef are a turn diff's checkpoints; a running turn's end checkpoint arriving resubscribes.
	fromRef, toRef string
	// noTurn is a turn scope while the session has no turn with a checkpoint: there is nothing to subscribe to.
	noTurn bool
	// connected and connGen re-key the subscription on reconnect: daemon subscriptions die with the old connection.
	connected bool
	connGen   uint64
}

// SubscribeLiveDiff keeps a daemon diff subscription for the selected workspace's checkout while the diff pane is mounted, so edits anywhere in the checkout reach the pane (Paseo's subscribe_checkout_diff_request).
func SubscribeLiveDiff(cx *core.Scope, app *state.AppState) {
	key := core.NewMemo(cx, func() liveDiffKey {
		ws := app.GitWorkspace()
		if ws == nil {
			return liveDiffKey{}
		}
		k := liveDiffKey{checkout: app.CheckoutID(), cwd: ws.Cwd, base: ws.BaseBranch, mode: app.DiffMode.Get(), ignoreWhitespace: app.DiffIgnoreWhitespace.Get(), connected: app.ConnStatus.Get() == "connected", connGen: app.ConnGen.Get()}
		if k.mode == protocol.DiffModeTurn {
			if t := app.DiffReview.SelectedTurn(); t != nil {
				k.fromRef, k.toRef = t.FromRef, t.ToRef
			} else {
				k.noTurn = true
			}
		}
		return k
	})
	cx.Effect(func() {
		k := key.Get()
		cl := app.Client()
		if k.cwd == "" || !k.connected || cl == nil {
			return
		}
		req := protocol.CheckoutDiffRequest{Cwd: k.cwd, Mode: k.mode, BaseRef: k.base, IgnoreWhitespace: k.ignoreWhitespace, FromRef: k.fromRef, ToRef: k.toRef}
		if k.noTurn {
			app.DiffReview.Show(req, protocol.CheckoutDiffResponse{})
			return
		}
		followCheckoutDiff(cx, app, cl, protocol.CheckoutDiffSubscribeRequest{Cwd: k.cwd, Mode: k.mode, BaseRef: k.base, IgnoreWhitespace: k.ignoreWhitespace, FromRef: k.fromRef, ToRef: k.toRef}, func(d protocol.CheckoutDiffResponse) {
			if liveDiffCurrent(app, k) {
				app.DiffReview.Show(req, d)
			}
		}, func(err error) {
			// The refresh of the workspace may have read the same diff meanwhile, which then only gets no live updates.
			if app.Client() == cl && !app.DiffReview.Shows(req) {
				app.DiffReview.ReadFailed(req, err)
			}
		})
	})
}

// followCheckoutDiff subscribes to a diff until cx ends and calls show, on the app's scope, with the first one and every change. It calls failed there when the subscription is refused before cx ends.
func followCheckoutDiff(cx *core.Scope, app *state.AppState, cl *client.Client, req protocol.CheckoutDiffSubscribeRequest, show func(protocol.CheckoutDiffResponse), failed func(error)) {
	var mu sync.Mutex
	subID := ""
	cancelled := false
	// updated is set once a pushed update arrived, which is newer than the subscription's initial diff.
	updated := false
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := cl.SubscribeCheckoutDiff(ctx, req, func(d protocol.CheckoutDiffResponse) {
			mu.Lock()
			updated = true
			mu.Unlock()
			app.Scope.Post(func() { show(d) })
		})
		if err != nil {
			app.Scope.Post(func() {
				mu.Lock()
				stale := cancelled
				mu.Unlock()
				if !stale {
					failed(err)
				}
			})
			return
		}
		mu.Lock()
		stale := cancelled
		if !stale {
			subID = resp.SubscriptionID
		}
		superseded := updated
		mu.Unlock()
		if stale {
			_ = cl.UnsubscribeCheckoutDiff(ctx, resp.SubscriptionID)
			return
		}
		// The daemon pushes only changes, so the initial diff fills the pane: a scope chosen without a refresh, such as a chat turn chip, shows at once.
		if !superseded {
			app.Scope.Post(func() { show(resp.Diff) })
		}
	}()
	cx.Cleanup(func() {
		mu.Lock()
		cancelled = true
		id := subID
		mu.Unlock()
		if id == "" {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = cl.UnsubscribeCheckoutDiff(ctx, id)
		}()
	})
}

// liveDiffCurrent reports whether an update of subscription k still matches what the pane shows, without tracking.
func liveDiffCurrent(app *state.AppState, k liveDiffKey) bool {
	if core.Untracked(app.Scope, app.CheckoutID) != k.checkout || app.DiffMode.GetUntracked() != k.mode {
		return false
	}
	if k.mode != protocol.DiffModeTurn {
		return true
	}
	t := core.Untracked(app.Scope, app.DiffReview.SelectedTurn)
	return t != nil && t.FromRef == k.fromRef && t.ToRef == k.toRef
}

// DiffWithheld reports a file without lines to show: a binary one, one left out until asked for, or one too large even for its patch.
func DiffWithheld(f protocol.CheckoutDiffFile) bool {
	return f.Binary || f.Deferred || (f.TooLarge && f.Patch == "")
}

// DiffWithheldReason says why a withheld file has no lines (tracked).
func DiffWithheldReason(cx *core.Scope, f protocol.CheckoutDiffFile) string {
	switch {
	case f.Binary:
		return locales.DiffBinaryFile(cx)
	case f.Deferred && f.Generated:
		return locales.DiffGeneratedDeferred(cx)
	case f.Deferred:
		return locales.DiffTooManyDeferred(cx)
	}
	return locales.DiffTooLargeFile(cx)
}

// DiffShowsPatch reports a file shown as git's patch rather than its two contents: whitespace is ignored, or the contents are too large to carry (tracked).
func DiffShowsPatch(app *state.AppState, f protocol.CheckoutDiffFile) bool {
	return f.Patch != "" && (app.DiffIgnoreWhitespace.Get() || f.TooLarge)
}

// diffFileNotice explains why a withheld file has no diff body, and offers to load a deferred one.
func diffFileNotice(cx *core.Scope, file func() *protocol.CheckoutDiffFile, hooks diffStackHooks) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { f := file(); return f != nil && DiffWithheld(*f) && !DiffShowsImages(*f) },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "diff-file-notice",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(8, 12), FlexShrink: core.NoShrink},
				Children: []core.Node{
					theme.Icon(lucide.FileText, 14, colors.Muted),
					theme.Textf(func() string {
						if f := file(); f != nil {
							return DiffWithheldReason(cx, *f)
						}
						return ""
					}, 12.5, ui.Regular, colors.Muted),
					core.Show{
						When: func() bool { f := file(); return f != nil && f.Deferred && !f.Binary },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{
								TestID:   "diff-file-load-" + core.Untracked(cx, file).Path,
								TextFunc: func() string { return locales.DiffLoadDiff(cx) },
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								Busy:     func() bool { return hooks.loading(*file()) },
								OnPress:  func() { hooks.load(*file()) },
							}
						},
					},
				},
			}
		},
	}
}

// patchDiffView renders the file's patch as git made it (see diffShowsPatch). With whitespace ignored that is `git diff -w`, which leaves whitespace-only lines out. onScroll and styleFunc size it inside the stacked diffs, and ref and onHunks report its changes to the Review keys (see diffFileBody).
func patchDiffView(cx *core.Scope, app *state.AppState, file func() *protocol.CheckoutDiffFile, onScroll func(core.ScrollEvent), styleFunc func() core.Style, ref *basediff.Ref, onHunks func([]basediff.HunkBounds)) core.Node {
	return atCodeSize(app, func(_ *core.Scope, size core.Points) core.Node {
		return uidiff.View{
			TestID: "diff-viewer-patch",
			Patch: func() string {
				if f := file(); f != nil {
					return f.Patch
				}
				return ""
			},
			UnifiedFunc:        app.DiffUnified.Get,
			SoftWrapFunc:       app.DiffReview.WrapLines.Get,
			Selectable:         true,
			FontFamily:         app.CodeFamily(),
			FontSize:           size,
			OnScroll:           onScroll,
			OnHunkBoundsChange: onHunks,
			Ref:                ref,
			Style:              core.Style{Width: core.Pct(100)},
			StyleFunc:          styleFunc,
		}
	})
}
