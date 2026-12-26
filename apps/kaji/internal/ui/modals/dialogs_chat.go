package modals

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uidiff "github.com/nsgo-dev/nsgo/ui/diff"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// toolCallDetailsDialog inspects any tool call with full formatted JSON input,
// syntax-highlighted Diff for Edit tools, and scrollable output with one-click copy.
func toolCallDetailsDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return motion.Dialog{
		TestID:    "tool-details-dialog",
		Open:      func() bool { return app.InspectedToolRow.Get() != nil },
		TitleFunc: func() string { return locales.ToolInspectTitle(cx) },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(620), core.Pt(680)),
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.InspectedToolRow.Set(nil)
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return app.InspectedToolRow.Get() != nil },
				Then: func(cx *core.Scope) core.Node {
					row := app.InspectedToolRow.Get()
					d := row.Item.Detail
					var inputJSON string
					if d != nil && len(d.RawInput) > 0 {
						if b, err := json.MarshalIndent(d.RawInput, "", "  "); err == nil {
							inputJSON = string(b)
						}
					}
					hasDiff := d != nil && (d.OldString != "" || d.NewString != "")
					hasOutput := d != nil && strings.TrimSpace(d.Output) != ""
					return core.View{
						Style: core.Style{Gap: 12, Width: core.Pct(100), MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
								Children: []core.Node{
									theme.Text(row.Item.ToolName, 14, ui.Semibold, colors.Text),
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											theme.ToolStatusMark(cx, func() protocol.TimelineItem { return row.Item }),
											core.Show{
												When: func() bool { return d != nil && d.ExitCode != nil },
												Then: func(cx *core.Scope) core.Node {
													return motion.Badge{Text: fmt.Sprintf("exit %d", *d.ExitCode)}
												},
											},
										},
									},
								},
							},
							core.Show{
								When: func() bool { return d != nil && d.Command != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style:     core.Style{Padding: core.All(8), CornerRadius: 6, BorderWidth: 1},
										StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
										Children:  []core.Node{core.Text{Content: "$ " + d.Command, Style: core.Style{FontFamily: app.CodeFamily(), FontSize: 12}}},
									}
								},
							},
							core.Show{
								When: func() bool { return hasDiff },
								Then: func(cx *core.Scope) core.Node {
									lang := detectSimpleLang(d.FilePath)
									return core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											theme.Textf(func() string { return locales.ToolDiffLabel(cx) + " · " + d.FilePath }, 12, ui.Medium, colors.Muted),
											core.View{
												Style:     core.Style{Height: core.Pt(220), BorderWidth: 1, CornerRadius: 8, Overflow: core.Hidden},
												StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Border()} },
												Children: []core.Node{
													uidiff.View{
														TestID:     "tool-detail-diff",
														OldValue:   func() string { return d.OldString },
														NewValue:   func() string { return d.NewString },
														Unified:    true,
														Language:   lang,
														FontFamily: app.CodeFamily(),
														Style:      core.Style{FlexGrow: 1},
													},
												},
											},
										},
									}
								},
							},
							core.Show{
								When: func() bool { return inputJSON != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											theme.Textf(func() string { return locales.ToolInputLabel(cx) }, 12, ui.Medium, colors.Muted),
											core.Scroll{
												Style:     core.Style{MaxHeight: core.Pt(120), Padding: core.All(8), CornerRadius: 6, BorderWidth: 1},
												StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
												Children:  []core.Node{core.Text{Content: inputJSON, Style: core.Style{FontFamily: app.CodeFamily(), FontSize: 11.5}}},
											},
										},
									}
								},
							},
							core.Show{
								When: func() bool { return hasOutput },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
												Children: []core.Node{
													theme.Textf(func() string { return locales.ToolOutputLabel(cx) }, 12, ui.Medium, colors.Muted),
													motion.Action{
														TextFunc: func() string { return locales.ToolCopyOutput(cx) },
														Icon:     lucide.Copy,
														Variant:  ui.ButtonGhost,
														Size:     ui.SizeSmall,
														OnPress: func() {
															cx.SetClipboard(d.Output)
															app.NotifyInfo(locales.ToolCopyOutput(cx))
														},
													},
												},
											},
											core.Scroll{
												Style:     core.Style{MaxHeight: core.Pt(180), Padding: core.All(8), CornerRadius: 6, BorderWidth: 1},
												StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
												Children:  []core.Node{core.Text{Content: d.Output, Style: core.Style{FontFamily: app.CodeFamily(), FontSize: 11.5}}},
											},
										},
									}
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
								Children: []core.Node{
									motion.Action{
										TestID:   "tool-details-close",
										TextFunc: func() string { return locales.ActionClose(cx) },
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.InspectedToolRow.Set(nil) },
									},
								},
							},
						},
					}
				},
			},
		},
	}
}

// rewindModalDialog lets users choose between Conversation-only, Files-only (Git checkpoint), or Both rewind.
func rewindModalDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	mode := core.NewSignal(cx, "both")
	cx.Effect(func() {
		if row := app.RewindTargetRow.Get(); row != nil {
			app.Rewind.Load(*row)
		}
	})
	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.RewindSheet(cx, app, mode)
	}
	return motion.Dialog{
		TestID:    "rewind-modal-dialog",
		Open:      func() bool { return app.RewindTargetRow.Get() != nil },
		TitleFunc: func() string { return locales.RewindModalTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.RewindTargetRow.Set(nil)
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return app.RewindTargetRow.Get() != nil },
				Then: func(cx *core.Scope) core.Node {
					row := app.RewindTargetRow.Get()
					modes := []struct {
						id    string
						label func() string
					}{
						{"conversation", func() string { return locales.RewindModeConversation(cx) }},
						{"files", func() string { return locales.RewindModeFiles(cx) }},
						{"both", func() string { return locales.RewindModeBoth(cx) }},
					}
					btns := make([]core.Node, 0, len(modes))
					for _, m := range modes {
						md := m
						btns = append(btns, motion.Button{
							TestID:   "rewind-mode-" + md.id,
							Label:    md.id,
							Disabled: func() bool { return md.id != "conversation" && app.Rewind.FilesStay() },
							OnPress:  func(core.PressEvent) { mode.Set(md.id) },
							Style:    core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1},
							StyleFunc: func() core.Style {
								if md.id != "conversation" && app.Rewind.FilesStay() {
									return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Opacity: core.Alpha(0.5)}
								}
								if app.Rewind.Mode(mode.Get()) == md.id {
									return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent()}
								}
								return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
							},
							Children: []core.Node{theme.Textf(md.label, 12.5, ui.Medium, colors.Text)},
						})
					}
					return core.View{
						StyleFunc: responsiveBodyStyle(cx, 10, core.Pt(360), core.Length{}),
						Children: []core.Node{
							core.Show{
								When: func() bool { return row.Item.CheckpointRef != "" },
								Then: func(cx *core.Scope) core.Node {
									ref := row.Item.CheckpointRef
									if len(ref) > 10 {
										ref = ref[:10]
									}
									return motion.Badge{TextFunc: func() string { return locales.RewindGitCheckpoint(cx, ref) }}
								},
							},
							core.View{Style: core.Style{Gap: 6}, Children: btns},
							core.Show{When: func() bool { return mode.Get() != "conversation" || app.Rewind.FilesStay() }, Then: func(cx *core.Scope) core.Node { return workspace.RewindFiles(cx, app) }},
							core.View{
								Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
								Children: []core.Node{
									motion.Action{
										TextFunc: func() string { return locales.ActionCancel(cx) },
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.RewindTargetRow.Set(nil) },
									},
									motion.Action{
										TestID:   "rewind-confirm-btn",
										TextFunc: func() string { return locales.RewindConfirmBtn(cx) },
										Icon:     lucide.RotateCcw,
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										OnPress: func() {
											if ag := app.SelectedSession(); ag != nil {
												app.RewindSessionWithMode(ag.ID, row.Sequence, app.Rewind.Mode(mode.GetUntracked()))
											}
										},
									},
								},
							},
						},
					}
				},
			},
		},
	}
}

// attachmentLightboxDialog previews an attached image or workspace file.
func attachmentLightboxDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return motion.Dialog{
		TestID:    "attachment-lightbox-dialog",
		Open:      func() bool { return app.LightboxAttachment.Get() != nil },
		TitleFunc: func() string { return locales.LightboxTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.LightboxAttachment.Set(nil)
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return app.LightboxAttachment.Get() != nil },
				Then: func(cx *core.Scope) core.Node {
					att := app.LightboxAttachment.Get()
					isImg := workspace.IsPicture(*att)
					return core.View{
						StyleFunc: responsiveBodyStyle(cx, 10, core.Pt(380), core.Pt(640)),
						Children: []core.Node{
							theme.Text(att.Name, 13.5, ui.Semibold, colors.Text),
							core.Show{
								When: func() bool { return isImg },
								Then: func(cx *core.Scope) core.Node {
									return workspace.HostImage(cx, app, *att, core.Style{Height: core.Pt(320), Width: core.Pct(100), CornerRadius: 8}, core.Contain)
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										Style:     core.Style{Padding: core.All(12), CornerRadius: 8, BorderWidth: 1, Gap: 4},
										StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
										Children: []core.Node{
											theme.Text(att.Path, 12, ui.Regular, colors.Text),
											theme.Text(att.MimeType, 11.5, ui.Regular, colors.Muted),
										},
									}
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
								Children: []core.Node{
									core.Show{
										When: func() bool { return !isImg && att.Path != "" },
										Then: func(cx *core.Scope) core.Node {
											return motion.Action{
												TextFunc: func() string { return locales.PaneEditor(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress: func() {
													app.OpenFileLink(att.Path)
													app.LightboxAttachment.Set(nil)
												},
											}
										},
									},
									core.Show{
										When: func() bool { return isImg && !app.CompactLayout.Get() && cx.Env().CanRenderDrawings() },
										Then: func(cx *core.Scope) core.Node {
											return motion.Action{
												TestID:   "lightbox-markup",
												TextFunc: func() string { return locales.MarkupTitle(cx) },
												Icon:     lucide.Pencil,
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress: func() {
													app.LightboxAttachment.Set(nil)
													app.MarkUpComposerPicture(*att)
												},
											}
										},
									},
									motion.Action{
										TextFunc: func() string { return locales.ActionClose(cx) },
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.LightboxAttachment.Set(nil) },
									},
								},
							},
						},
					}
				},
			},
		},
	}
}

func detectSimpleLang(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".go":
		return "go"
	case ".ts", ".tsx":
		return "typescript"
	case ".js", ".jsx":
		return "javascript"
	case ".py":
		return "python"
	case ".rs":
		return "rust"
	case ".json":
		return "json"
	case ".yaml", ".yml":
		return "yaml"
	default:
		return "plaintext"
	}
}
