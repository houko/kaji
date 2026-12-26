package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

func homeDispatchRecords(cx *core.Scope, h *state.HomeState) core.Node {
	return core.Show{When: func() bool { return len(h.Dispatches()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Scroll{TestID: "home-dispatch-records", Style: core.Style{MaxHeight: core.Pt(154)}, Children: []core.Node{
			core.EachFunc(h.Dispatches, func(r state.HomeDispatch) string { return r.Key }, companydata.EqualHomeDispatch, func(cx *core.Scope, item func() state.HomeDispatch, _ func() int) core.Node {
				key := item().Key
				colors := ui.ColorsOf(cx)
				confirm := core.NewSignal(cx, false)
				busy := func() bool { return h.Running(key) }
				unavailable := func() bool { return !h.CanDispatch(item()) }
				status := func() string { return companydata.DispatchStatus(cx, h, item()) }
				return core.View{Style: core.Style{Gap: 4, Padding: core.Symmetric(6, 8)}, Children: []core.Node{
					core.Text{ContentFunc: func() string {
						r := item()
						return r.HostName + " / " + companydata.NonEmptyStr(r.ProjectName, r.Path) + "   ·   " + strings.TrimSpace(r.Text)
					}, MaxLines: 1, Style: core.Style{FontSize: 13}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
					theme.Textf(status, 12, ui.Regular, colors.Muted),
					core.Show{When: func() bool { return !busy() }, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 5}, Children: []core.Node{
							core.Show{When: unavailable, Then: func(cx *core.Scope) core.Node {
								return motion.Action{Size: ui.SizeSmall, Variant: ui.ButtonOutline, TextFunc: func() string { return item().ProjectName }, OnPress: func() { h.SetProject(item().ProjectID) }}
							}},
							motion.Action{TestID: "home-retry-" + key, TextFunc: func() string { return locales.SessionMoveRetry(cx) }, Disabled: unavailable, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { h.RetryDispatch(key) }},
							core.Show{When: func() bool { return item().NoWorktree() }, Then: func(cx *core.Scope) core.Node {
								return motion.Action{TestID: "home-in-place-" + key, TextFunc: func() string { return locales.HomeStartInPlace(cx) }, Disabled: unavailable, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { h.DispatchInPlace(key) }}
							}},
							core.Show{When: func() bool { return item().RepairTarget() != "" }, Then: func(cx *core.Scope) core.Node {
								return motion.Action{TestID: "home-repair-" + key, TextFunc: func() string { return locales.TaskRepair(cx) }, Size: ui.SizeSmall, Variant: ui.ButtonGhost, OnPress: func() { h.Repair(key) }}
							}},
							motion.Action{TestID: "home-restore-" + key, TextFunc: func() string { return locales.ComposerRestorePrompt(cx) }, Disabled: func() bool { return unavailable() || h.Draft() != "" || h.Uploading() || len(h.Attachments()) > 0 }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { h.RestoreDispatch(key) }},
							motion.Action{TestID: "home-dismiss-" + key, TextFunc: func() string {
								if confirm.Get() {
									return locales.ActionConfirm(cx)
								}
								return locales.ShellDiscard(cx)
							}, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() {
								if confirm.GetUntracked() {
									h.DismissDispatch(key)
								} else {
									confirm.Set(true)
								}
							}},
							core.Show{When: confirm.Get, Then: func(cx *core.Scope) core.Node {
								return motion.Action{Size: ui.SizeSmall, Variant: ui.ButtonGhost, TextFunc: func() string { return locales.ActionCancel(cx) }, OnPress: func() { confirm.Set(false) }}
							}},
						}}
					}},
				}}
			}),
		}}
	}}
}
