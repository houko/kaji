package pages

import (
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/hostview"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var emptyHostPressure protocol.HostPressure

// PhonePressure names the scarce resource and the heaviest process trees, each with a Stop that asks first.
func PhonePressure(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
	hide := core.NewSignal(cx, false)
	notice := func() *protocol.HostPressure {
		if p := app.Resources.Notice(); p != nil {
			return p
		}
		return &emptyHostPressure
	}
	return phone.Notice{TestID: "host-pressure-notice", Icon: lucide.TriangleAlert, Title: func() string { return hostview.PressureTitle(cx, notice().Kind) }, Tint: func() core.Color {
		if notice().Severity == protocol.PressureSevere {
			return colors.Danger()
		}
		return colors.Waiting()
	}, End: motion.Menu{
		TestID: "host-pressure-hide", LabelFunc: func() string { return locales.PressureHide(cx) }, Open: hide.Get, OnOpenChange: func(o bool, _ base.Reason) { hide.Set(o) },
		Face:     core.View{Style: core.Style{Width: core.Pt(phone.Target), Height: core.Pt(phone.Target), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{theme.Icon(lucide.X, 20, colors.Muted)}},
		Children: hostview.PressureHideItems(cx, app, func() { hide.Set(false) }),
	}, Children: []core.Node{core.Each(func() []protocol.ResourceUsage { return notice().Heaviest }, func(u protocol.ResourceUsage) string { return u.Kind + "/" + u.WorkspaceID + "/" + u.ID }, func(cx *core.Scope, item func() protocol.ResourceUsage, _ func() int) core.Node {
		return core.View{TestID: "host-pressure-row-" + item().ID, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Margin: core.Edges{Right: -8}}, Children: []core.Node{
			phone.Label(func() string { return item().Name }, phone.TypeBody.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}), colors.Muted, 1),
			phone.Label(func() string { return hostview.PressureAmount(cx, notice().Kind, item()) }, phone.TypeMeta, colors.Faint, 1),
			phone.TextAction(cx, "host-pressure-stop-"+item().ID, func() string { return locales.PressureStop(cx) }, func() { app.Resources.ConfirmEnd(item()) }),
		}}
	})}}
}
