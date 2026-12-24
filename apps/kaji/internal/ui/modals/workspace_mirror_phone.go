package modals

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// workspaceMirrorSheet is workspaceMirrorDialog on a phone, whose browser can show a computer that mirrors another one's workspaces. The checkout is on that computer, so there is no folder to choose on the phone.
func workspaceMirrorSheet(cx *core.Scope, app *state.AppState, source func() state.MirrorSource) core.Node {
	mr, colors := app.Mirror, phone.ColorsOf(cx)
	open := func() bool { return mr.Source.Get() != nil }
	from := whileOpen(cx, open, source)
	branch := func() string {
		if p := mr.Plan.Get(); p != nil && p.MirrorBranch != "" {
			return locales.WorkspaceMirrorBranch(cx, p.MirrorBranch)
		}
		return ""
	}
	checkout := func() string { return locales.WorkspaceMirrorCheckout(cx) }
	return phone.Sheet{TestID: "workspace-mirror-dialog", Open: open, OnClose: mr.Close, Title: func() string { return locales.WorkspaceMirrorTitle(cx) }, Children: []core.Node{phone.Pad(12,
		core.Text{TestID: "workspace-mirror-source", ContentFunc: func() string { return locales.WorkspaceMirrorSource(cx, from().Workspace.Title, from().HostName) }, MaxLines: 2, Style: phone.TypeBody, StyleFunc: theme.Colored(colors.Muted)},
		core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
			phone.Label(checkout, phone.TypeMeta, colors.Muted, 1),
			// Leaving the field checks the folder, which phone.Field does not tell.
			ui.Input{TestID: "workspace-mirror-target", Value: mr.Target.Get, OnChange: mr.Target.Set, OnSubmit: func(string) { mr.CheckIfChanged() }, OnBlur: mr.CheckIfChanged, LabelFunc: checkout, NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone,
				Style: core.Style{MinHeight: core.Pt(phone.Target), FontFamily: ui.Mono, FontSize: 14}.Merge(phone.Rounded(phone.RadiusButton))},
		}},
		phone.Segments(cx, "workspace-mirror-mode-", []string{protocol.MirrorModeLive, protocol.MirrorModeOnce}, func(mode string) string {
			if mode == protocol.MirrorModeOnce {
				return locales.WorkspaceMirrorModeOnce(cx)
			}
			return locales.WorkspaceMirrorModeLive(cx)
		}, func(mode string) string { return mode }, mr.Mode.Get, mr.Mode.Set),
		core.Show{When: func() bool { return branch() != "" }, Then: func(*core.Scope) core.Node {
			return core.View{TestID: "workspace-mirror-plan", Children: []core.Node{phone.Label(branch, phone.TypeBody, colors.Muted, 2)}}
		}},
		core.Show{When: func() bool { return mr.Err.Get() != "" }, Then: func(*core.Scope) core.Node {
			return core.Text{TestID: "workspace-mirror-error", ContentFunc: mr.Err.Get, Style: phone.TypeBody, StyleFunc: theme.Colored(colors.Danger)}
		}},
		phone.Button{TestID: "workspace-mirror-start", Kind: phone.Primary, Text: func() string { return locales.WorkspaceMirrorStart(cx) }, Disabled: func() bool { return !mr.CanStart() }, Busy: mr.Checking.Get, OnPress: mr.Start},
	)}}
}
