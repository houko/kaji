package modals

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
)

// addHostForm is what the add computer dialog and its phone sheet share.
type addHostForm struct {
	name, link, err *core.Signal[string]
	tailnetReady    *core.Signal[bool]
	// scanned is the link a QR code held and the name of its computer.
	scanned      func() (link, host string)
	scan, submit func()
}

// addHostSheet adds a computer on a phone: one link, pasted or scanned. A name is only asked for with a bare address, since an invitation brings its own, and the sign-in to Tailscale only shows for an invitation that needs it.
func addHostSheet(cx *core.Scope, app *state.AppState, f addHostForm) core.Node {
	colors := phone.ColorsOf(cx)
	link := core.NewMemo(cx, func() string {
		if scanned, _ := f.scanned(); scanned != "" {
			return scanned
		}
		return strings.TrimSpace(f.link.Get())
	})
	overTailnet := core.NewMemo(cx, func() bool {
		offer, err := relay.DecodePairingURL(link.Get())
		return err == nil && offer.TailnetURL != "" && tailnet.Supported
	})
	bare := func() bool { return strings.HasPrefix(link.Get(), "ws://") || strings.HasPrefix(link.Get(), "wss://") }
	wait := func() bool { return link.Get() == "" || overTailnet.Get() && !f.tailnetReady.Get() }
	set := func(v string) { f.link.Set(v); f.err.Set("") }
	return phone.Sheet{TestID: "add-host-dialog", Open: app.AddHostOpen.Get, OnClose: func() { app.AddHostOpen.Set(false) }, Title: func() string { return locales.PhoneAddComputer(cx) }, Children: []core.Node{
		core.View{Style: core.Style{Gap: 12, Padding: core.Edges{Left: phone.Inset, Right: phone.Inset, Top: 4, Bottom: 16}}, Children: []core.Node{
			core.Show{When: func() bool { l, _ := f.scanned(); return l != "" }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "add-host-scanned", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 13, MinHeight: core.Pt(phone.Target)}, Children: []core.Node{
					theme.Icon(lucide.Monitor, 21, colors.Muted),
					phone.Label(func() string { _, host := f.scanned(); return host }, phone.TypeBody.Merge(core.Style{FlexShrink: core.Shrink(1)}), colors.Text, 1),
				}}
			}, Else: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{phone.Field{TestID: "add-host-url", Mono: true, Value: f.link.Get, OnChange: set, OnSubmit: f.submit, Placeholder: func() string { return locales.PhonePairingLink(cx) }}}}
			}},
			core.Show{When: bare, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{phone.Field{TestID: "add-host-name", Value: f.name.Get, OnChange: func(v string) { f.name.Set(v) }, OnSubmit: f.submit, Placeholder: func() string { return locales.ProjectsName(cx) }}}}
			}},
			core.Show{When: func() bool { return f.err.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "add-host-error", Children: []core.Node{phone.Label(f.err.Get, phone.TypeBody, colors.Danger, 0)}}
			}},
			core.Show{When: func() bool { return app.AddHostOpen.Get() && overTailnet.Get() }, Then: func(cx *core.Scope) core.Node {
				f.tailnetReady.Set(false)
				return shellkit.TailnetPanel(cx, app, false, func(st protocol.TailnetStatus) {
					f.tailnetReady.Set(st.IP != "")
					if st.IP != "" && f.err.GetUntracked() == locales.TailnetLoginNeeded(cx) {
						f.err.Set("")
					}
				})
			}},
			core.View{Style: core.Style{Gap: 8, Margin: core.Edges{Top: 4}}, Children: []core.Node{
				phone.Button{TestID: "add-host-submit", Kind: phone.Primary, Text: func() string { return locales.HostConnect(cx) }, Disabled: wait, OnPress: f.submit},
				core.Show{When: cx.Env().CanScanCode, Then: func(cx *core.Scope) core.Node {
					return phone.Button{TestID: "add-host-scan", Icon: lucide.QrCode, Text: func() string { return locales.SettingsPairingScan(cx) }, OnPress: f.scan}
				}},
			}},
		}},
	}}
}
