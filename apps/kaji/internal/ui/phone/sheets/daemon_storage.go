package sheets

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StorageSheet lists what the active daemon keeps on the disk and gives back what its database no longer uses.
func StorageSheet(cx *core.Scope, app *state.AppState) core.Node {
	st := app.Lifecycle.Storage
	key := func(item protocol.StorageItem) string { return string(item.Kind) }
	return phone.Sheet{TestID: "daemon-storage-dialog", Open: st.Open.Get, OnClose: func() { st.Open.Set(false) }, Title: func() string { return locales.DaemonStorage(cx) }, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		colors := phone.ColorsOf(cx)
		return core.Group{
			core.Show{When: func() bool { return st.Err.Get() != "" }, Then: func(*core.Scope) core.Node {
				return phone.Pad(8, phone.Label(st.Err.Get, phone.TypeBody, colors.Danger, 0))
			}},
			core.Show{When: func() bool { return !st.Known.Get() && st.Err.Get() == "" }, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 22, LineWidth: 2, Tint: colors.Muted}}}
			}},
			core.Show{When: st.Known.Get, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					core.Each(func() []protocol.StorageItem { return st.Usage.Get().Items }, key, func(cx *core.Scope, item func() protocol.StorageItem, _ func() int) core.Node {
						return core.Group{phone.OrderFact(cx, "storage-"+key(core.Untracked(cx, item)), func() string { return formdata.StorageName(cx, item().Kind) }, func() string { return formdata.StorageBytes(item().Bytes) }), phone.Hairline(cx, phone.Inset)}
					}),
					sheetFacts(cx,
						phone.OrderFact(cx, "storage-total", func() string { return locales.StorageTotal(cx) }, func() string { return formdata.StorageTotal(cx, st.Usage.Get()) }),
						phone.OrderFact(cx, "storage-free", func() string { return locales.StorageFree(cx) }, func() string { return protocol.FormatBytes(st.Usage.Get().Free) }),
					),
					core.Show{When: st.CanTidy, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Padding: core.Edges{Top: 12, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{
							phone.Button{TestID: "storage-tidy", Text: func() string { return locales.StorageTidy(cx, formdata.StorageBytes(st.Usage.Get().Unused)) }, Busy: st.Tidying.Get, Disabled: func() bool { return !phone.Online(app) }, OnPress: app.TidyDaemonStorage},
						}}
					}},
				}
			}},
		}
	})}}
}
