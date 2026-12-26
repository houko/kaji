package workspace

import (
	"strings"

	basediff "github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	uidiff "github.com/nsgo-dev/nsgo/ui/diff"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// toolDiffHeight is as high as an edit in the conversation gets before it scrolls.
	toolDiffHeight = 320
	toolDiffLine   = 18
)

// toolDiff shows an edit with its lines colored, without numbers, as it does not say where in the file they are.
func toolDiff(cx *core.Scope, app *state.AppState, detail func() *protocol.ToolCallDetail) core.Node {
	before := core.NewMemo(cx, func() string { b, _, _ := reviewdata.ToolEdit(detail()); return b }).Get
	after := core.NewMemo(cx, func() string { _, a, _ := reviewdata.ToolEdit(detail()); return a }).Get
	lang := core.NewMemo(cx, func() string {
		if d := detail(); d != nil {
			return diffLanguageForPath(d.FilePath)
		}
		return ""
	}).Get
	// The view does not size itself to its lines, so it begins as high as they can be and takes their height once it knows it.
	lines := core.Untracked(cx, func() int { return strings.Count(before(), "\n") + strings.Count(after(), "\n") + 2 })
	height := core.NewSignal(cx, min(core.Points(lines*toolDiffLine), toolDiffHeight))
	return atCodeSize(app, func(cx *core.Scope, size core.Points) core.Node {
		return uidiff.View{
			TestID: "tool-diff", OldValue: before, NewValue: after, LanguageFunc: lang,
			Unified: true, NoLineNumbers: true, SoftWrap: true, Selectable: true, Indicators: basediff.IndicatorClassic,
			FontFamily: app.CodeFamily(), FontSize: size, LineHeight: toolDiffLine,
			OnScroll: func(e core.ScrollEvent) {
				if h := e.ContentSize.Height; h > 0 {
					height.Set(min(h, toolDiffHeight))
				}
			},
			Style:     core.Style{Width: core.Pct(100)},
			StyleFunc: func() core.Style { return core.Style{Height: core.Pt(height.Get())} },
		}
	})
}
