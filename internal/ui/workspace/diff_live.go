package workspace

import (
	"context"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uidiff "github.com/nsgo-dev/nsgo/ui/diff"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// liveDiffKey identifies what the diff pane subscribes to; a change resubscribes.
type liveDiffKey struct {
	wsID, cwd, base  string
	mode             protocol.CheckoutDiffMode
	ignoreWhitespace bool
	// connected re-keys the subscription on reconnect: daemon subscriptions die with the old connection.
	connected bool
}

// subscribeLiveDiff keeps a daemon diff subscription for the selected workspace while the diff pane is mounted, so edits anywhere in the checkout reach the pane (Paseo's subscribe_checkout_diff_request).
func subscribeLiveDiff(cx *core.Scope, app *state.AppState) {
	key := core.NewMemo(cx, func() liveDiffKey {
		ws := app.SelectedWorkspace()
		if ws == nil {
			return liveDiffKey{}
		}
		return liveDiffKey{wsID: ws.ID, cwd: ws.Cwd, base: ws.BaseBranch, mode: app.DiffMode.Get(), ignoreWhitespace: app.DiffIgnoreWhitespace.Get(), connected: app.ConnStatus.Get() == "connected"}
	})
	cx.Effect(func() {
		k := key.Get()
		cl := app.Client()
		if k.cwd == "" || !k.connected || cl == nil {
			return
		}
		var mu sync.Mutex
		subID := ""
		cancelled := false
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			resp, err := cl.SubscribeCheckoutDiff(ctx, protocol.CheckoutDiffSubscribeRequest{Cwd: k.cwd, Mode: k.mode, BaseRef: k.base, IgnoreWhitespace: k.ignoreWhitespace}, func(d protocol.CheckoutDiffResponse) {
				app.Scope.Post(func() {
					if app.SelectedWorkspaceID.GetUntracked() == k.wsID && app.DiffMode.GetUntracked() == k.mode {
						app.DiffFiles.Set(d.Files)
					}
				})
			})
			if err != nil {
				return
			}
			mu.Lock()
			stale := cancelled
			if !stale {
				subID = resp.SubscriptionID
			}
			mu.Unlock()
			if stale {
				_ = cl.UnsubscribeCheckoutDiff(ctx, resp.SubscriptionID)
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
	})
}

// diffFileNotice explains why a binary or oversized file has no diff body.
func diffFileNotice(cx *core.Scope, file func() *protocol.CheckoutDiffFile) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { f := file(); return f != nil && (f.Binary || f.TooLarge) },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "diff-file-notice",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(8, 12), FlexShrink: core.NoShrink},
				Children: []core.Node{
					ui.Icon(lucide.FileText, 14, colors.Muted),
					ui.Textf(func() string {
						if f := file(); f != nil && f.Binary {
							return locales.DiffBinaryFile(cx)
						}
						return locales.DiffTooLargeFile(cx)
					}, 12.5, ui.Regular, colors.Muted),
				},
			}
		},
	}
}

// whitespaceFreeDiffView renders the file's `git diff -w` patch, which leaves whitespace-only lines out.
func whitespaceFreeDiffView(cx *core.Scope, app *state.AppState, file func() *protocol.CheckoutDiffFile) core.Node {
	return uidiff.View{
		TestID: "diff-viewer-ignore-whitespace",
		Patch: func() string {
			if f := file(); f != nil {
				return f.Patch
			}
			return ""
		},
		UnifiedFunc: app.DiffUnified.Get,
		Selectable:  true,
		FontSize:    core.Points(app.CodeSize.Get()),
		Style:       core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
	}
}
