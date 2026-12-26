package modals

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// daemonStorageDialog lists what the active daemon keeps on the disk and gives back what its database no longer uses.
func daemonStorageDialog(cx *core.Scope, app *state.AppState) core.Node {
	st := app.Lifecycle.Storage
	title := func() string { return locales.DaemonStorage(cx) }
	tidyText := func() string { return locales.StorageTidy(cx, forms.StorageBytes(st.Usage.Get().Unused)) }
	items := func() []protocol.StorageItem { return st.Usage.Get().Items }
	key := func(item protocol.StorageItem) string { return string(item.Kind) }
	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.StorageSheet(cx, app)
	}
	colors := ui.ColorsOf(cx)
	line := func(id string, name, value func() string) core.Node {
		return core.View{
			TestID: id,
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
			Children: []core.Node{
				theme.Textf(name, 12.5, ui.Regular, colors.Text),
				theme.Textf(value, 12.5, ui.Medium, colors.Muted),
			},
		}
	}
	return motion.Dialog{
		TestID:       "daemon-storage-dialog",
		Open:         st.Open.Get,
		TitleFunc:    title,
		StyleFunc:    responsiveDialogStyle(cx, core.Pt(440), core.Pt(480)),
		OnOpenChange: func(open bool, _ base.Reason) { st.Open.Set(open) },
		Children: []core.Node{core.View{Style: core.Style{Gap: 14, Width: core.Pct(100)}, Children: []core.Node{
			core.Show{When: func() bool { return st.Err.Get() != "" }, Then: func(*core.Scope) core.Node {
				return theme.Textf(st.Err.Get, 12.5, ui.Regular, colors.Danger)
			}},
			core.Show{When: func() bool { return !st.Known.Get() && st.Err.Get() == "" }, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 20, LineWidth: 2, Tint: colors.Muted}}}
			}},
			core.Show{When: st.Known.Get, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
					core.Each(items, key, func(cx *core.Scope, item func() protocol.StorageItem, _ func() int) core.Node {
						share := func() float64 { return 100 * float64(item().Bytes) / float64(max(1, st.Usage.Get().Total)) }
						return core.View{Style: core.Style{Gap: 5}, Children: []core.Node{
							line("storage-"+key(core.Untracked(cx, item)), func() string { return forms.StorageName(cx, item().Kind) }, func() string { return forms.StorageBytes(item().Bytes) }),
							core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{usageview.Meter(cx, colors, share, func() state.UsageTone { return state.UsageToneDefault }, 4)}},
						}}
					}),
					core.View{Style: core.Style{Gap: 8, Borders: core.Edges{Top: 1}, Padding: core.Edges{Top: 12}}, StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}} }, Children: []core.Node{
						line("storage-total", func() string { return locales.StorageTotal(cx) }, func() string { return forms.StorageTotal(cx, st.Usage.Get()) }),
						line("storage-free", func() string { return locales.StorageFree(cx) }, func() string { return protocol.FormatBytes(st.Usage.Get().Free) }),
					}},
				}}
			}},
			core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8}, Children: []core.Node{
				core.Show{When: st.CanTidy, Then: func(*core.Scope) core.Node {
					return motion.Action{TestID: "storage-tidy", TextFunc: tidyText, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, Busy: st.Tidying.Get, OnPress: app.TidyDaemonStorage}
				}},
				motion.Action{TestID: "daemon-storage-close", TextFunc: func() string { return locales.ActionClose(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { st.Open.Set(false) }},
			}},
		}}},
	}
}
