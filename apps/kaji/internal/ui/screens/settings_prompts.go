package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsPrompts lists the saved prompts of the selected workspace: the built-in ones, this host's library and the repository's. This host's prompts and the built-in ones open in the editor, an edited built-in prompt can be reset, and a repository prompt names the file to change.
func settingsPrompts(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	cx.Post(app.Prompts.Refresh)
	return core.Group{motion.FormSection{
		TitleFunc: func() string { return locales.SavedPromptsSection(cx) },
		TestID:    "settings-prompts",
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Padding: core.Symmetric(10, 12)},
				Children: []core.Node{
					motion.Action{
						TestID:   "settings-prompt-new",
						TextFunc: func() string { return locales.SavedPromptNew(cx) },
						Icon:     lucide.Plus,
						Variant:  ui.ButtonOutline,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.Prompts.OpenEditor(protocol.SavedPrompt{}) },
					},
				},
			},
			core.Show{
				When: func() bool { return app.Prompts.RepoError.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.Symmetric(6, 12)},
						Children: []core.Node{theme.Textf(func() string {
							return locales.SavedPromptRepoError(cx, app.Prompts.RepoError.Get())
						}, 12, ui.Regular, colors.Danger)},
					}
				},
			},
			core.Each(app.Prompts.List.Get, func(sp protocol.SavedPrompt) string { return sp.Name },
				func(cx *core.Scope, item func() protocol.SavedPrompt, _ func() int) core.Node {
					name := item().Name
					return motion.FormRow{
						TestID:    "settings-prompt-" + name,
						Icon:      lucide.ScrollText,
						TitleFunc: func() string { return item().DisplayTitle() },
						DetailFunc: func() string {
							sp := item()
							detail := "/" + sp.Name + " · " + state.SavedPromptScopeLabel(cx, sp)
							if sp.Scope == protocol.PromptScopeRepo {
								return detail + " · " + locales.SavedPromptRepoSource(cx, sp.Source)
							}
							if sp.Description != "" {
								detail += " · " + sp.Description
							}
							return detail
						},
						Control: core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
							Children: []core.Node{
								core.Show{
									When: func() bool { return item().Scope == protocol.PromptScopeRepo },
									Then: func(cx *core.Scope) core.Node {
										return theme.Icon(lucide.Lock, 14, colors.Faint)
									},
								},
								core.Show{
									When: func() bool { return item().Scope == protocol.PromptScopeDaemon },
									Then: func(cx *core.Scope) core.Node {
										return motion.IconButton{
											TestID: "settings-prompt-delete-" + name,
											Icon: func() *core.SVG {
												if item().ShadowsBuiltin() {
													return lucide.RotateCcw()
												}
												return lucide.Trash()
											},
											Size: 28,
											LabelFunc: func() string {
												if item().ShadowsBuiltin() {
													return locales.SavedPromptReset(cx)
												}
												return locales.ActionDelete(cx)
											},
											OnPress: func() {
												sp := item()
												app.Prompts.PendingDelete.Set(&sp)
											},
										}
									},
								},
								core.Show{
									When: func() bool { return item().Editable() },
									Then: func(cx *core.Scope) core.Node {
										return motion.Action{
											TestID:   "settings-prompt-edit-" + name,
											TextFunc: func() string { return locales.SavedPromptEdit(cx) },
											Icon:     lucide.Pencil,
											Variant:  ui.ButtonOutline,
											Size:     ui.SizeSmall,
											OnPress:  func() { app.Prompts.OpenEditor(item()) },
										}
									},
								},
							},
						},
					}
				}),
		},
	}, core.Show{When: app.CanEditQuickReplies, Then: func(cx *core.Scope) core.Node { return settingsQuickReplies(cx, app) }}}
}

// settingsQuickReplies edits the quick replies of the message box as a text with one on each line. The active host keeps them, so that they are the same on every device.
func settingsQuickReplies(cx *core.Scope, app *state.AppState) core.Node {
	replies := newHostField(cx, app, func() string { return strings.Join(app.QuickReplies(locales.For(cx)), "\n") })
	return hostSettings(cx, app, motion.FormSection{
		TestID:     "settings-quick-replies",
		TitleFunc:  func() string { return locales.QuickReplies(cx) },
		FooterFunc: func() string { return locales.QuickRepliesHint(cx) },
		Children: []core.Node{
			settingItem(cx, app, "prompts.quick-replies", core.View{
				Style: core.Style{Gap: 8, Padding: core.Symmetric(10, 12)},
				Children: []core.Node{
					motion.Input{
						TestID:    "settings-quick-replies-input",
						Value:     replies.Get,
						OnChange:  replies.Set,
						Multiline: true,
						LabelFunc: func() string { return locales.QuickReplies(cx) },
						StyleFunc: func() core.Style { return core.Style{MinHeight: core.Pt(140)} },
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
						Children: []core.Node{
							motion.Action{
								TestID:   "settings-quick-replies-save",
								TextFunc: func() string { return locales.ActionSave(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								Disabled: func() bool { _, changed := replies.Edit(); return !changed },
								OnPress: func() {
									text, _ := replies.Edit()
									app.SetQuickReplies(locales.For(cx), state.QuickReplyLines(text), func() { replies.Saved(text) })
								},
							},
						},
					},
				},
			}),
		},
	})
}
