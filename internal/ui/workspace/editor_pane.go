package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uieditor "github.com/nsgo-dev/nsgo/ui/editor"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
)

// editorPane renders NSGo's native syntax-highlighted code editor for workspace files.
func editorPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	isDirty := func() bool {
		return app.OpenFilePath.Get() != "" && app.OpenFileContent.Get() != app.OpenFileOriginal.Get()
	}

	return core.View{
		TestID: "pane-editor",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// File header bar
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(6, 12),
					Borders:        core.Edges{Bottom: 1},
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							ui.Icon(lucide.FileCode, 14, colors.Muted),
							core.Text{
								ContentFunc: func() string {
									if p := app.OpenFilePath.Get(); p != "" {
										return p
									}
									return locales.PaneEditor(cx)
								},
								Style:     core.Style{FontSize: 12.5, FontFamily: ui.Mono},
								StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
							},
							core.Show{
								When: isDirty,
								Then: func(cx *core.Scope) core.Node {
									return ui.Badge{TextFunc: func() string { return locales.EditorUnsaved(cx) }}
								},
							},
						},
					},
					core.Show{
						When: func() bool { return app.OpenFilePath.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, Gap: 6},
								Children: []core.Node{
									ui.Button{
										TestID:   "editor-revert",
										TextFunc: func() string { return locales.EditorRevert(cx) },
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										Disabled: func() bool { return !isDirty() },
										OnPress:  func() { app.OpenFileContent.Set(app.OpenFileOriginal.GetUntracked()) },
									},
									ui.Button{
										TestID:   "editor-save",
										TextFunc: func() string { return locales.EditorSave(cx) },
										Icon:     lucide.Save,
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										Disabled: func() bool { return !isDirty() },
										OnPress:  func() { app.SaveOpenFile() },
									},
								},
							}
						},
					},
				},
			},

			// Editor surface
			core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return app.OpenFilePath.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return uieditor.Editor{
								TestID:       "code-editor",
								Value:        app.OpenFileContent.Get,
								OnChange:     app.OpenFileContent.Set,
								LanguageFunc: app.OpenFileLang.Get,
								Label:        app.OpenFilePath.Get(),
								Style:        core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8},
								Children: []core.Node{
									ui.Icon(lucide.FileCode, 24, colors.Muted),
									ui.Textf(func() string { return locales.EditorNoFile(cx) }, 13, ui.Regular, colors.Muted),
								},
							}
						},
					},
				},
			},
		},
	}
}
