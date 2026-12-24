package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// visual is visualTimelineCard on a phone: the page under its title, which opens it in a sheet with the actions.
func (t *phoneThread) visual(cx *core.Scope, item protocol.TimelineItem) core.Node {
	colors, v := t.colors, newVisual(cx, t.app, item)
	expanded := core.NewSignal(cx, false)
	id, title := item.VisualID, func() string { return item.Title }
	return core.Group{
		core.View{TestID: "timeline-visual-" + id, Style: core.Style{Overflow: core.Hidden}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
			base.Button{TestID: "visual-expand-" + id, LabelFunc: func() string { return item.Title + ", " + locales.VisualExpand(cx) }, Disabled: func() bool { return !v.shows() }, OnPress: func(core.PressEvent) { expanded.Set(true) },
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(8, 14)}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
					theme.Icon(lucide.ChartColumn, 20, colors.Muted),
					phone.Label(title, phone.TypeLabel.Merge(core.Style{FontWeight: ui.Semibold}).Merge(phone.Grow), colors.Text, 2),
					core.Show{When: v.shows, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Maximize2, 18, colors.Faint) }},
				}},
			core.Show{When: v.shows, Then: func(cx *core.Scope) core.Node {
				return visualWebView(cx, "visual-webview-"+id, v.page.Get, func() core.Style { return core.Style{Width: core.Pct(100), Height: core.Pt(v.height)} }, v.openLink)
			}, Else: func(cx *core.Scope) core.Node {
				return core.Show{When: func() bool { return v.away() != "" }, Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "visual-unavailable-" + id, Style: core.Style{Padding: core.Edges{Bottom: 12, Left: 46, Right: 14}}, Children: []core.Node{phone.Label(v.away, phone.TypeBody, colors.Muted, 0)}}
				}, Else: func(*core.Scope) core.Node {
					// It is as high as the page, so that the conversation does not jump once that is read.
					return core.View{Style: core.Style{Height: core.Pt(v.height), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{ui.Spinner{Size: 20, LineWidth: 2, Tint: colors.Faint}}}
				}}
			}},
		}},
		phone.Sheet{TestID: "visual-expanded-" + id, Open: expanded.Get, OnClose: func() { expanded.Set(false) }, Title: title, Fill: true,
			Trailing: core.View{Style: core.Style{Direction: core.Row, FlexShrink: core.NoShrink}, Children: []core.Node{
				phone.IconButton{TestID: "visual-copy-" + id, Icon: lucide.Copy, Size: 20, Label: saying(cx, locales.VisualCopyHtml), OnPress: v.copy},
				phone.IconButton{TestID: "visual-save-" + id, Icon: lucide.Download, Size: 20, Label: saying(cx, locales.VisualSaveAs), OnPress: v.save},
			}},
			Children: []core.Node{core.Show{When: v.shows, Then: func(cx *core.Scope) core.Node {
				return visualWebView(cx, "visual-expanded-webview-"+id, v.page.Get, func() core.Style { return phone.Fill }, v.openLink)
			}}}},
		ui.AlertDialog{TestID: "visual-link-dialog-" + id, Open: func() bool { return v.link.Get() != "" }, TitleFunc: saying(cx, locales.VisualOpenLinkTitle), DescriptionFunc: v.link.Get, OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				v.link.Set("")
			}
		}, Actions: []ui.AlertAction{
			{TestID: "visual-link-cancel-" + id, Role: core.AlertCancel, Variant: ui.ButtonOutline, TextFunc: saying(cx, locales.ActionCancel)},
			{TestID: "visual-link-open-" + id, Variant: ui.ButtonPrimary, TextFunc: saying(cx, locales.VisualOpenLink), OnPress: v.followLink},
		}},
	}
}
