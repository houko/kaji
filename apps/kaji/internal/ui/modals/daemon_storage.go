package modals

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func storageName(cx *core.Scope, kind protocol.StorageKind) string {
	switch kind {
	case protocol.StorageConversations:
		return locales.StorageConversations(cx)
	case protocol.StorageSearch:
		return locales.StorageSearch(cx)
	case protocol.StorageDatabase:
		return locales.StorageDatabase(cx)
	case protocol.StorageCopies:
		return locales.StorageCopies(cx)
	case protocol.StorageVersions:
		return locales.StorageVersions(cx)
	case protocol.StorageProjects:
		return locales.StorageProjects(cx)
	case protocol.StorageBots:
		return locales.StorageBots(cx)
	case protocol.StorageModels:
		return locales.StorageModels(cx)
	case protocol.StorageLogs:
		return locales.DaemonLogs(cx)
	}
	return locales.StorageOther(cx)
}

func storageBytes(n int64) string { return protocol.FormatBytes(uint64(max(0, n))) }

func storageTotal(cx *core.Scope, usage protocol.StorageUsage) string {
	if usage.Partial {
		return locales.StorageAtLeast(cx, storageBytes(usage.Total))
	}
	return storageBytes(usage.Total)
}

// daemonStorageDialog lists what the active daemon keeps on the disk and gives back what its database no longer uses.
func daemonStorageDialog(cx *core.Scope, app *state.AppState) core.Node {
	st := app.Lifecycle.Storage
	title := func() string { return locales.DaemonStorage(cx) }
	tidyText := func() string { return locales.StorageTidy(cx, storageBytes(st.Usage.Get().Unused)) }
	items := func() []protocol.StorageItem { return st.Usage.Get().Items }
	key := func(item protocol.StorageItem) string { return string(item.Kind) }
	if cx.Env().Idiom() == core.IdiomPhone {
		return phone.Sheet{TestID: "daemon-storage-dialog", Open: st.Open.Get, OnClose: func() { st.Open.Set(false) }, Title: title, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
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
						core.Each(items, key, func(cx *core.Scope, item func() protocol.StorageItem, _ func() int) core.Node {
							return core.Group{phone.OrderFact(cx, "storage-"+key(core.Untracked(cx, item)), func() string { return storageName(cx, item().Kind) }, func() string { return storageBytes(item().Bytes) }), phone.Hairline(cx, phone.Inset)}
						}),
						sheetFacts(cx,
							phone.OrderFact(cx, "storage-total", func() string { return locales.StorageTotal(cx) }, func() string { return storageTotal(cx, st.Usage.Get()) }),
							phone.OrderFact(cx, "storage-free", func() string { return locales.StorageFree(cx) }, func() string { return protocol.FormatBytes(st.Usage.Get().Free) }),
						),
						core.Show{When: st.CanTidy, Then: func(*core.Scope) core.Node {
							return core.View{Style: core.Style{Padding: core.Edges{Top: 12, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{
								phone.Button{TestID: "storage-tidy", Text: tidyText, Busy: st.Tidying.Get, Disabled: func() bool { return !phone.Online(app) }, OnPress: app.TidyDaemonStorage},
							}}
						}},
					}
				}},
			}
		})}}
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
							line("storage-"+key(core.Untracked(cx, item)), func() string { return storageName(cx, item().Kind) }, func() string { return storageBytes(item().Bytes) }),
							core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{usageview.Meter(cx, colors, share, func() state.UsageTone { return state.UsageToneDefault }, 4)}},
						}}
					}),
					core.View{Style: core.Style{Gap: 8, Borders: core.Edges{Top: 1}, Padding: core.Edges{Top: 12}}, StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}} }, Children: []core.Node{
						line("storage-total", func() string { return locales.StorageTotal(cx) }, func() string { return storageTotal(cx, st.Usage.Get()) }),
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
