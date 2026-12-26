package thread

import (
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
)

// phoneRows are the outline in a sheet on a phone, which close closes.
func outlineRows(o *workspace.DocumentOutline, cx *core.Scope, close func()) core.Node {
	return core.Each(o.Headings.All, func(h textview.Heading) string { return h.Anchor }, func(cx *core.Scope, h func() textview.Heading, _ func() int) core.Node {
		anchor := core.Untracked(cx, h).Anchor
		return core.View{StyleFunc: func() core.Style {
			return core.Style{Padding: core.Edges{Left: 14 * core.Points(workspace.OutlineLevel(o.Headings.All(), h()))}}
		}, Children: []core.Node{phone.ActionRow{
			TestID:  "editor-outline-" + anchor,
			Text:    func() string { return textview.PlainText(h().Content) },
			Checked: func() bool { return o.Current.Get() == anchor },
			OnPress: func() {
				close()
				o.Open(anchor)
			},
		}}}
	})
}
