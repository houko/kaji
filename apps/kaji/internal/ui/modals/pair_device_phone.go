package modals

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// pairDeviceSheet is pairDeviceDialog on a phone: the invitation to the computer it is connected to, to be scanned by another device. A phone has no daemon of its own, so there is no tailnet to join first.
func pairDeviceSheet(cx *core.Scope, app *state.AppState, qr func() []byte, caption func() string, copyLink func()) core.Node {
	colors := phone.ColorsOf(cx)
	return phone.Sheet{TestID: "pair-device-dialog", Open: app.PairDialogOpen.Get, OnClose: func() { app.PairDialogOpen.Set(false) }, Title: func() string { return locales.HostPair(cx) }, Children: []core.Node{
		core.View{Style: core.Style{AlignItems: core.AlignCenter, Gap: 14, Padding: core.Symmetric(10, phone.Inset)}, Children: []core.Node{
			// As high as the code it waits for, so that the sheet does not jump.
			core.View{Style: core.Style{Width: core.Pt(252), Height: core.Pt(252), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{
				core.Show{When: func() bool { return len(qr()) > 0 }, Then: func(*core.Scope) core.Node {
					// A camera needs the code dark on white in the dark theme as well.
					return core.View{Style: core.Style{Padding: core.All(16), Background: core.RGB(0xffffff)}.Merge(phone.Rounded(phone.RadiusCard)), Children: []core.Node{
						core.Image{SourceFunc: func() core.ImageSource { return core.ImageSource{Data: qr()} }, Style: core.Style{Width: core.Pt(220), Height: core.Pt(220)}},
					}}
				}, Else: func(*core.Scope) core.Node { return ui.Spinner{Size: 28, LineWidth: 3, Tint: colors.Muted} }},
			}},
			phone.Label(caption, phone.TypeBody.Merge(core.Style{TextAlign: core.TextAlignCenter}), colors.Muted, 0),
		}},
		sheetEnd(phone.Button{Kind: phone.Primary, TestID: "pair-device-copy", Icon: lucide.Copy, Text: func() string { return locales.SettingsCopyLink(cx) }, Disabled: func() bool { return app.PairingLink.Get() == "" }, OnPress: copyLink}),
	}}
}
