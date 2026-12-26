package modals

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// workspaceMirrorDialog is the Mirror to local checkout sheet (Amp `amp sync`): it names the connected host's workspace, picks the clean local checkout (by default the local project with the same remote) and whether to follow the session live or copy once.
func workspaceMirrorDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	mr := app.Mirror
	source := func() state.MirrorSource {
		if s := mr.Source.Get(); s != nil {
			return *s
		}
		return state.MirrorSource{}
	}
	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.WorkspaceMirrorSheet(cx, app, source)
	}
	return motion.Dialog{
		TestID:    "workspace-mirror-dialog",
		Open:      func() bool { return mr.Source.Get() != nil },
		TitleFunc: func() string { return locales.WorkspaceMirrorTitle(cx) },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(460), core.Pt(520)),
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				mr.Close()
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 14, Width: core.Pct(100)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							theme.Icon(lucide.Server, 14, colors.Muted),
							core.Text{
								TestID:      "workspace-mirror-source",
								ContentFunc: func() string { return locales.WorkspaceMirrorSource(cx, source().Workspace.Title, source().HostName) },
								MaxLines:    1,
								Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
							},
						},
					},
					formdata.ModalField(cx, func() string { return locales.WorkspaceMirrorCheckout(cx) }, "",
						core.View{
							Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignStart},
							Children: []core.Node{
								core.View{
									Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
									Children: []core.Node{
										motion.Input{
											TestID:          "workspace-mirror-target",
											Value:           mr.Target.Get,
											OnChange:        mr.Target.Set,
											OnSubmit:        func(string) { mr.CheckIfChanged() },
											OnBlur:          mr.CheckIfChanged,
											PlaceholderFunc: func() string { return locales.WorkspaceMirrorCheckoutPlaceholder(cx) },
											LabelFunc:       func() string { return locales.WorkspaceMirrorCheckout(cx) },
										},
									},
								},
								motion.Action{
									TestID:   "workspace-mirror-browse",
									TextFunc: func() string { return locales.WorkspaceMirrorBrowse(cx) },
									Variant:  ui.ButtonOutline,
									OnPress: func() {
										cx.PickDirectories(core.PickDirectoriesOptions{}, func(dirs []core.Directory, err error) {
											if err == nil && len(dirs) > 0 && dirs[0].Path != "" {
												mr.SetTarget(dirs[0].Path)
											}
										})
									},
								},
							},
						}),
					core.View{
						Style: core.Style{Gap: 6},
						Children: []core.Node{
							motion.Tabs[string]{
								TestID:    "workspace-mirror-mode",
								LabelFunc: func() string { return locales.WorkspaceMirrorTitle(cx) },
								Equal:     true,
								Value:     mr.Mode.Get,
								OnChange:  mr.Mode.Set,
								Options: []ui.Option[string]{
									{Value: protocol.MirrorModeLive, LabelFunc: func() string { return locales.WorkspaceMirrorModeLive(cx) }, TestID: "workspace-mirror-mode-live"},
									{Value: protocol.MirrorModeOnce, LabelFunc: func() string { return locales.WorkspaceMirrorModeOnce(cx) }, TestID: "workspace-mirror-mode-once"},
								},
							},
							theme.Textf(func() string {
								if mr.Mode.Get() == protocol.MirrorModeOnce {
									return locales.WorkspaceMirrorModeOnceHint(cx)
								}
								return locales.WorkspaceMirrorModeLiveHint(cx)
							}, 12, ui.Regular, colors.Muted),
						},
					},
					core.Show{
						When: mr.Checking.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									ui.Spinner{Size: 12},
									theme.Textf(func() string { return locales.WorkspaceMirrorChecking(cx) }, 12.5, ui.Regular, colors.Muted),
								},
							}
						},
					},
					core.Show{
						When: func() bool { return mr.Plan.Get() != nil && mr.Plan.Get().MirrorBranch != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "workspace-mirror-plan",
								Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									theme.Icon(lucide.GitBranch, 13, colors.Muted),
									core.Text{
										ContentFunc: func() string {
											if p := mr.Plan.Get(); p != nil {
												return locales.WorkspaceMirrorBranch(cx, p.MirrorBranch)
											}
											return ""
										},
										MaxLines:  1,
										Style:     core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)},
										StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
									},
								},
							}
						},
					},
					core.Show{
						When: func() bool { return mr.Err.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "workspace-mirror-error",
								ContentFunc: mr.Err.Get,
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Danger()} },
							}
						},
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Variant:  ui.ButtonSecondary,
				OnPress:  mr.Close,
			},
			motion.Action{
				TestID:   "workspace-mirror-start",
				TextFunc: func() string { return locales.WorkspaceMirrorStart(cx) },
				Icon:     lucide.FolderSync,
				Variant:  ui.ButtonPrimary,
				Disabled: func() bool { return !mr.CanStart() },
				OnPress:  mr.Start,
			},
		},
	}
}
