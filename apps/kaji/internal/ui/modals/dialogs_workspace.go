package modals

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// containsFoldASCII reports whether strings.Contains(strings.ToLower(s), lowerNeedle) for a pre-verified ASCII lowerNeedle.
func containsFoldASCII(s, lowerNeedle string) bool {
	return formdata.ContainsFoldASCIIAnchored(s, lowerNeedle, formdata.FindFoldAnchor(lowerNeedle))
}

// modelBrowserRow is one model with its star.
func modelBrowserRow(cx *core.Scope, app *state.AppState, e formdata.ModelBrowserEntry, testID string) core.Node {
	colors := ui.ColorsOf(cx)
	isSelected := func() bool {
		return app.ComposerProvider.Get() == e.ProviderID && app.ComposerModel.Get() == e.Model.ID
	}
	choice := motion.Button{
		TestID:  testID + e.Model.ID,
		Label:   e.Model.Label,
		OnPress: func(core.PressEvent) { formdata.ChooseBrowsedModel(app, e) },
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Symmetric(8, 10),
			CornerRadius:   8,
			BorderWidth:    1,
			Gap:            8,
			FlexGrow:       1,
			MinWidth:       core.Pt(0),
		},
		StyleFunc: func() core.Style {
			if isSelected() {
				return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent()}
			}
			return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
		},
		Children: []core.Node{
			theme.ProviderMark{Provider: e.ProviderID, Extends: e.ProviderExtends, Size: 18},
			core.View{
				Style: core.Style{Gap: 2, FlexGrow: 1},
				Children: []core.Node{
					theme.Text(e.Model.Label, 13, ui.Semibold, colors.Text),
					theme.Text(e.ProviderName+" · "+e.Model.ID, 11.5, ui.Regular, colors.Muted),
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 4},
				Children: []core.Node{
					core.Show{
						When: func() bool { return e.Model.ContextWindowMaxTokens > 0 },
						Then: func(cx *core.Scope) core.Node {
							return motion.Badge{Text: fmt.Sprintf("%dK", e.Model.ContextWindowMaxTokens/1000)}
						},
					},
					core.Show{
						When: func() bool { return len(e.Model.ThinkingOptions) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return motion.Badge{TextFunc: func() string { return locales.ModelBadgeReasoning(cx) }}
						},
					},
				},
			},
		},
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
		choice,
		motion.IconButton{TestID: testID + "star-" + e.Model.ID, Icon: func() *core.SVG { return formdata.FavoriteStar(app, e) }, Size: 28,
			Tint: func() core.Color {
				if app.IsFavoriteModel(e.ProviderID, e.Model.ID) {
					return colors.Accent()
				}
				return colors.Faint()
			},
			LabelFunc: func() string { return formdata.FavoriteLabel(cx, app, e) + ", " + e.Model.Label },
			Tooltip:   func() string { return formdata.FavoriteLabel(cx, app, e) },
			OnPress:   func() { app.ToggleFavoriteModel(e.ProviderID, e.Model.ID) },
		},
	}}
}

// modelBrowserDialog provides Paseo-style cross-provider searchable model selection.
func modelBrowserDialog(cx *core.Scope, app *state.AppState) core.Node {
	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.ModelBrowserSheet(cx, app)
	}
	colors := ui.ColorsOf(cx)
	query := core.NewSignal(cx, "")

	filtered := core.NewMemoFunc(cx, func() []formdata.ModelBrowserEntry { return formdata.ModelBrowserEntries(app, query.Get()) }, nil)
	favorites := core.NewMemoFunc(cx, func() []formdata.ModelBrowserEntry { return formdata.FavoriteEntries(app, filtered.Get()) }, nil)
	section := func(text func() string) core.Node {
		return core.View{Style: core.Style{Padding: core.Symmetric(4, 2)}, Children: []core.Node{theme.Textf(text, 11.5, ui.Semibold, colors.Muted)}}
	}

	return motion.Dialog{
		TestID:    "model-browser-dialog",
		Open:      app.ModelBrowserOpen.Get,
		TitleFunc: func() string { return locales.ModelBrowserTitle(cx) },
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(600, w-40))}
			}
			return core.Style{}
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			app.ModelBrowserOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				StyleFunc: responsiveBodyStyle(cx, 10, core.Pt(440), core.Pt(600)),
				Children: []core.Node{
					motion.Input{
						TestID:          "model-browser-search",
						Value:           query.Get,
						OnChange:        query.Set,
						PlaceholderFunc: func() string { return locales.ModelBrowserPlaceholder(cx) },
						LabelFunc:       func() string { return locales.ModelBrowserTitle(cx) },
					},
					core.Scroll{
						Style: core.Style{MaxHeight: core.Pt(360)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Gap: 6},
								Children: []core.Node{
									core.Show{When: func() bool { return len(favorites.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
										return core.Group{
											section(func() string { return locales.ModelFavorites(cx) }),
											core.Each(favorites.Get, func(e formdata.ModelBrowserEntry) string { return e.Key }, func(cx *core.Scope, item func() formdata.ModelBrowserEntry, _ func() int) core.Node {
												return modelBrowserRow(cx, app, item(), "model-favorite-")
											}),
											section(func() string { return locales.ModelAll(cx) }),
										}
									}},
									core.Each(filtered.Get, func(e formdata.ModelBrowserEntry) string { return e.Key }, func(cx *core.Scope, item func() formdata.ModelBrowserEntry, _ func() int) core.Node {
										return modelBrowserRow(cx, app, item(), "model-opt-")
									}),
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
						Children: []core.Node{
							motion.Action{
								TestID:   "model-browser-close",
								TextFunc: func() string { return locales.ActionClose(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ModelBrowserOpen.Set(false) },
							},
						},
					},
				},
			},
		},
	}
}

// importableSessions are the sessions of the host's providers that answer query (tracked).
func importableSessions(app *state.AppState, query string) []protocol.ProviderSessionSummary {
	return formdata.FilterSessions(app.ProviderSessions.Get(), formdata.ToLowerFast(strings.TrimSpace(query)))
}

// importSessionDialog lets users search, refresh and resume historical Claude/Codex/OpenCode/Pi sessions in the workspace; it is where the former Sessions screen went.
func importSessionDialog(cx *core.Scope, app *state.AppState) core.Node {
	cx.Effect(func() {
		if !app.ImportSessionOpen.Get() {
			app.ImportSessionInto.Set("")
		}
	})
	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.ImportSessionSheet(cx, app)
	}
	colors := ui.ColorsOf(cx)
	filter := core.NewSignal(cx, "")

	filtered := core.NewMemoFunc(cx, func() []protocol.ProviderSessionSummary { return importableSessions(app, filter.Get()) }, nil)

	return motion.Dialog{
		TestID:    "import-session-dialog",
		Open:      app.ImportSessionOpen.Get,
		TitleFunc: func() string { return locales.ImportSessionTitle(cx) },
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(620, w-40))}
			}
			return core.Style{}
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			app.ImportSessionOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				StyleFunc: responsiveBodyStyle(cx, 10, core.Pt(440), core.Pt(620)),
				Children: []core.Node{
					shellkit.MissionHeading("session-archive", lucide.ClockFading, func() string { return locales.CampusSession(cx) }, func() string {
						return fmt.Sprintf("%s  ·  %d / %d", app.ActiveHostName(), len(filtered.Get()), len(app.ProviderSessions.Get()))
					}),
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
								Children: []core.Node{
									motion.Input{
										TestID:          "import-session-filter",
										Value:           filter.Get,
										OnChange:        filter.Set,
										PlaceholderFunc: func() string { return locales.ImportSessionPlaceholder(cx) },
										LabelFunc:       func() string { return locales.ImportSessionTitle(cx) },
									},
								},
							},
							motion.IconButton{
								TestID:    "import-session-refresh",
								Icon:      lucide.RefreshCw,
								Size:      30,
								LabelFunc: func() string { return locales.ExplorerRefresh(cx) },
								OnPress:   app.RefreshAll,
							},
						},
					},
					core.Scroll{
						Style: core.Style{MaxHeight: core.Pt(340)},
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(filtered.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style:    core.Style{Padding: core.All(16), AlignItems: core.AlignCenter},
										Children: []core.Node{theme.Textf(func() string { return locales.SessionsEmpty(cx) }, 12.5, ui.Regular, colors.Muted)},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 6},
										Children: []core.Node{
											core.Each(filtered.Get, func(s protocol.ProviderSessionSummary) string { return s.Provider + ":" + s.ProviderSessionID },
												func(cx *core.Scope, item func() protocol.ProviderSessionSummary, _ func() int) core.Node {
													s := item()
													return core.View{
														Style: core.Style{
															Direction:      core.Row,
															AlignItems:     core.AlignCenter,
															JustifyContent: core.JustifySpaceBetween,
															Padding:        core.All(10),
															CornerRadius:   8,
															BorderWidth:    1,
															Gap:            8,
														},
														StyleFunc: func() core.Style {
															return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
														},
														Children: []core.Node{
															theme.ProviderMark{Provider: s.Provider, Extends: app.ProviderExtends(s.Provider), Size: 18},
															core.View{
																Style: core.Style{Gap: 2, FlexGrow: 1, FlexShrink: core.Shrink(1)},
																Children: []core.Node{
																	theme.Text(s.Title, 12.5, ui.Semibold, colors.Text),
																	theme.Text(s.Provider+" · "+s.UpdatedAt.Format("2006-01-02 15:04")+" · "+s.Cwd, 11, ui.Regular, colors.Muted),
																},
															},
															motion.Action{
																TextFunc: func() string { return locales.SessionsImport(cx) },
																Variant:  ui.ButtonPrimary,
																Size:     ui.SizeSmall,
																OnPress:  func() { formdata.ImportProviderSession(app, s, func() {}) },
															},
														},
													}
												}),
										},
									}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
						Children: []core.Node{
							motion.Action{
								TestID:   "import-session-close",
								TextFunc: func() string { return locales.ActionClose(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ImportSessionOpen.Set(false) },
							},
						},
					},
				},
			},
		},
	}
}

// realtimeVoiceOverlay renders Paseo's dedicated two-way voice session UI with animated live microphone volume bars.
func realtimeVoiceOverlay(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	barWeights := []float32{0.45, 0.72, 0.92, 1.0, 0.88, 0.65, 0.4}
	bars := make([]core.Node, 0, len(barWeights))
	for _, w := range barWeights {
		weight := w
		bars = append(bars, core.View{
			Style: core.Style{Width: core.Pt(8), CornerRadius: 4},
			StyleFunc: func() core.Style {
				lvl := app.VoiceLevel.Get()
				if app.VoiceRecording.Get() && lvl < 0.15 {
					lvl = 0.25
				}
				if app.VoiceSpeaking.Get() && lvl < 0.35 {
					lvl = 0.55
				}
				h := core.Points(10 + lvl*weight*46)
				bg := colors.Accent()
				if app.VoiceSpeaking.Get() {
					bg = theme.StatusSuccess(cx.Dark())
				} else if app.VoiceMuted.Get() {
					bg = colors.Faint()
				}
				return core.Style{Height: core.Pt(h), Background: bg}
			},
		})
	}

	statusLabel := func() string {
		if app.VoiceSpeaking.Get() {
			return locales.VoiceStateSpeaking(cx)
		}
		if app.VoiceMuted.Get() {
			return locales.VoiceStateMuted(cx)
		}
		switch app.Speech.Phase.Get() {
		case state.VoicePhasePreparing:
			return app.Speech.LocalStatus.Get()
		case state.VoicePhaseTranscribing:
			return locales.VoiceStateTranscribing(cx)
		case state.VoicePhaseWaiting:
			return locales.VoiceStateThinking(cx)
		}
		if ag := app.SelectedSession(); ag != nil && ag.Status == protocol.SessionStatusRunning {
			return locales.VoiceStateThinking(cx)
		}
		return locales.VoiceStateListening(cx)
	}

	return motion.Dialog{
		TestID:    "realtime-voice-overlay",
		Open:      app.VoiceOverlayOpen.Get,
		TitleFunc: func() string { return locales.VoiceOverlayTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			app.VoiceOverlayOpen.Set(open)
			if !open {
				app.Speech.CancelLocalDictation()
				app.StopAudioPlayback()
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{AlignItems: core.AlignCenter, Gap: 16, Padding: core.Symmetric(12, 16), MinWidth: core.Pt(340)},
				Children: []core.Node{
					motion.Badge{TextFunc: statusLabel},
					// Live animated 7-bar audio level meter
					core.View{
						TestID: "voice-volume-meter",
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Gap:            6,
							Height:         core.Pt(64),
						},
						Children: bars,
					},
					theme.Textf(func() string {
						if txt := strings.TrimSpace(app.VoiceLiveTranscript.Get()); txt != "" {
							return txt
						}
						return app.ComposerDraft.Get()
					}, 13, ui.Regular, colors.Muted),
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 8},
						Children: []core.Node{
							motion.Action{
								TestID: "voice-overlay-mic-toggle",
								TextFunc: func() string {
									if app.Speech.Phase.Get() == state.VoicePhasePreparing {
										return locales.ActionCancel(cx)
									}
									if app.VoiceRecording.Get() {
										return locales.ComposerVoiceStop(cx)
									}
									return locales.ComposerVoice(cx)
								},
								Icon:    lucide.Mic,
								Variant: ui.ButtonPrimary,
								Size:    ui.SizeSmall,
								OnPress: func() {
									app.VoiceModeEnabled.Set(true)
									app.ToggleVoiceDictation(cx)
								},
							},
							motion.Action{
								TestID: "voice-overlay-mute",
								TextFunc: func() string {
									if app.VoiceMuted.Get() {
										return locales.VoiceUnmute(cx)
									}
									return locales.VoiceMute(cx)
								},
								Variant: ui.ButtonOutline,
								Size:    ui.SizeSmall,
								OnPress: func() { app.VoiceMuted.Update(func(v bool) bool { return !v }) },
							},
							motion.Action{
								TestID:   "voice-overlay-end",
								TextFunc: func() string { return locales.VoiceEndSession(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress: func() {
									app.Speech.CancelLocalDictation()
									if app.VoiceRecording.GetUntracked() {
										app.ToggleVoiceDictation(cx)
									}
									app.StopAudioPlayback()
									app.VoiceModeEnabled.Set(false)
									app.VoiceOverlayOpen.Set(false)
								},
							},
						},
					},
				},
			},
		},
	}
}

// workspaceRenameDialog is the workspace details dialog: it renames the workspace, edits its status comment (Orca worktree checkpoints), and says where the workspace came from and what it is nested under.
func workspaceRenameDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	draft := core.NewSignal(cx, "")
	comment := core.NewSignal(cx, "")
	// opened holds the title and comment the dialog showed when it opened, so saving sends only what the user edited.
	var opened state.WorkspaceDetailsDraft
	cx.Effect(func() {
		id := app.RenameWorkspaceID.Get()
		if id == "" {
			return
		}
		for _, w := range app.Workspaces.GetUntracked() {
			if w.ID == id {
				opened = state.WorkspaceDetailsDraft{OpenedTitle: w.Title, OpenedComment: w.Comment}
				draft.Set(w.Title)
				comment.Set(w.Comment)
				return
			}
		}
	})
	current := func() protocol.Workspace {
		id := app.RenameWorkspaceID.Get()
		for _, w := range app.Workspaces.Get() {
			if w.ID == id {
				return w
			}
		}
		return protocol.Workspace{}
	}
	origin := func() string {
		w := current()
		if w.ID == "" {
			return ""
		}
		parts := []string{state.WorkspaceProvenanceText(cx, w, app.Sessions.Get())}
		if w.ParentWorkspaceID != "" {
			for _, p := range app.Workspaces.Get() {
				if p.ID == w.ParentWorkspaceID {
					parts = append(parts, locales.WorkspaceNestedUnder(cx, p.Title))
				}
			}
		}
		return strings.Join(parts, " · ")
	}
	save := func() {
		d := opened
		d.Title, d.Comment = draft.GetUntracked(), comment.GetUntracked()
		app.SaveWorkspaceDetails(app.RenameWorkspaceID.GetUntracked(), d)
	}
	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.WorkspaceRenameSheet(cx, app, draft, comment, save)
	}
	return motion.Dialog{
		TestID:    "workspace-rename-dialog",
		Open:      func() bool { return app.RenameWorkspaceID.Get() != "" },
		TitleFunc: func() string { return locales.WorkspaceDetailsTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.RenameWorkspaceID.Set("")
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, MinWidth: core.Pt(320)},
				Children: []core.Node{
					// Visible labels name both fields, as the other workspace dialogs do; without them the comment field reads as a second, unnamed title box.
					formdata.ModalField(cx, func() string { return locales.WorkspaceNameLabel(cx) }, "",
						motion.Input{
							TestID:    "workspace-rename-input",
							Value:     draft.Get,
							OnChange:  draft.Set,
							OnSubmit:  func(string) { save() },
							LabelFunc: func() string { return locales.WorkspaceNameLabel(cx) },
						}),
					formdata.ModalField(cx, func() string { return locales.WorkspaceStatusComment(cx) }, "",
						motion.Input{
							TestID:          "workspace-comment-input",
							Value:           comment.Get,
							OnChange:        comment.Set,
							Multiline:       true,
							LabelFunc:       func() string { return locales.WorkspaceStatusComment(cx) },
							PlaceholderFunc: func() string { return locales.WorkspaceStatusCommentPlaceholder(cx) },
						}),
					core.Text{
						TestID:      "workspace-details-origin",
						ContentFunc: origin,
						MaxLines:    2,
						Style:       core.Style{FontSize: 12},
						StyleFunc:   theme.Colored(colors.Muted),
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
						Children: []core.Node{
							motion.Action{
								TextFunc: func() string { return locales.ActionCancel(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.RenameWorkspaceID.Set("") },
							},
							motion.Action{
								TestID:   "workspace-rename-save",
								TextFunc: func() string { return locales.ActionSave(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  save,
							},
						},
					},
				},
			},
		},
	}
}

// projectEditDialog edits project name & worktree setup script.
func projectEditDialog(cx *core.Scope, app *state.AppState) core.Node {
	nameIn := core.NewSignal(cx, "")
	setupIn := core.NewSignal(cx, "")
	sharedIn := core.NewSignal(cx, "")
	cx.Effect(func() {
		id := app.EditingProjectID.Get()
		if id == "" {
			return
		}
		for _, p := range app.Projects.GetUntracked() {
			if p.ID == id {
				nameIn.Set(p.Name)
				setupIn.Set(p.WorktreeSetup)
				sharedIn.Set(shellkit.SharedPathsText(p.SharedPaths))
				return
			}
		}
	})
	save := func() {
		cl := app.Client()
		pid := app.EditingProjectID.GetUntracked()
		if cl == nil || pid == "" {
			return
		}
		var target protocol.Project
		found := false
		for _, p := range app.Projects.GetUntracked() {
			if p.ID == pid {
				target = p
				found = true
				break
			}
		}
		if !found {
			return
		}
		target.Name = strings.TrimSpace(nameIn.GetUntracked())
		target.WorktreeSetup = strings.TrimSpace(setupIn.GetUntracked())
		target.SharedPaths = shellkit.ParseSharedPaths(sharedIn.GetUntracked())
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if _, err := cl.UpdateProject(ctx, target); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() { app.EditingProjectID.Set("") })
			app.RefreshAll()
		}()
	}
	return motion.Dialog{
		TestID:    "project-edit-dialog",
		Open:      func() bool { return app.EditingProjectID.Get() != "" },
		TitleFunc: func() string { return locales.ProjectEditTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.EditingProjectID.Set("")
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10, MinWidth: core.Pt(360)},
				Children: []core.Node{
					motion.Input{Value: nameIn.Get, OnChange: nameIn.Set, LabelFunc: func() string { return locales.ProjectsName(cx) }},
					motion.Input{Value: setupIn.Get, OnChange: setupIn.Set, LabelFunc: func() string { return locales.ProjectsWorktreeSetup(cx) }, Placeholder: "npm ci && go mod download"},
					motion.Input{Value: sharedIn.Get, OnChange: sharedIn.Set, LabelFunc: func() string { return locales.ProjectsSharedPaths(cx) }, Placeholder: "node_modules, .venv"},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
						Children: []core.Node{
							motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { app.EditingProjectID.Set("") }},
							motion.Action{TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: save},
						},
					},
				},
			},
		},
	}
}

// shortcutsDialog presents all Kaji global & workspace keyboard shortcuts.
func shortcutsDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	query := core.NewSignal(cx, "")
	// Rows follow the live bindings, overrides included, and filter by action name or key (Paseo keyboard/shortcut-help-search.ts).
	visible := core.NewMemoFunc(cx, func() []state.ShortcutAction {
		q := strings.ToLower(strings.TrimSpace(query.Get()))
		hasSpace := strings.ContainsRune(q, ' ')
		out := make([]state.ShortcutAction, 0, len(state.ShortcutActions))
		for _, a := range state.ShortcutActions {
			combo := app.Shell.ShortcutCombo(a.ID)
			if combo == "" {
				continue
			}
			if q != "" {
				lbl := shortcuts.Label(cx, a.ID)
				disp := shortcuts.Display(cx, combo)
				if !formdata.ContainsFoldLower(lbl, q) && !formdata.ContainsFoldLower(disp, q) && !formdata.ContainsFoldLower(combo, q) {
					if !hasSpace || !formdata.ContainsFoldLower(lbl+" "+disp+" "+combo, q) {
						continue
					}
				}
			}
			out = append(out, a)
		}
		return out
	}, nil).Get
	return motion.Dialog{
		TestID:    "shortcuts-dialog",
		Open:      app.ShortcutsDialogOpen.Get,
		TitleFunc: func() string { return locales.ShortcutsModalTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			app.ShortcutsDialogOpen.Set(open)
		},
		Children: []core.Node{
			// The key that opened the dialog closes it again (shortcuts.dialog.toggle): the app-wide binding rests while the dialog covers the window, so the dialog binds the key itself.
			core.Dynamic(func(cx *core.Scope) core.Node {
				if combo := app.Shell.ShortcutCombo("shortcuts.dialog.toggle"); combo != "" {
					cx.OnKeyWith(combo, core.KeyOptions{When: core.KeyAlways}, func() { app.ShortcutsDialogOpen.Set(false) })
				}
				return core.Group{}
			}),
			core.View{
				Style: core.Style{Gap: 8, MinWidth: core.Pt(360)},
				Children: []core.Node{
					motion.Input{
						TestID:          "shortcuts-search",
						Value:           query.Get,
						OnChange:        query.Set,
						PlaceholderFunc: func() string { return locales.ShellSearchShortcuts(cx) },
						LabelFunc:       func() string { return locales.ShellSearchShortcuts(cx) },
					},
					core.Scroll{
						Style: core.Style{MaxHeight: core.Pt(380)},
						Children: []core.Node{
							core.Each(visible, func(a state.ShortcutAction) string { return a.ID },
								func(cx *core.Scope, item func() state.ShortcutAction, _ func() int) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 4), Borders: core.Edges{Bottom: 1}},
										StyleFunc: func() core.Style {
											return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
										},
										Children: []core.Node{
											theme.Textf(func() string { return shortcuts.Label(cx, item().ID) }, 12.5, ui.Regular, colors.Text),
											motion.Badge{TextFunc: func() string { return shortcuts.Display(cx, app.Shell.ShortcutCombo(item().ID)) }},
										},
									}
								}),
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween},
						Children: []core.Node{
							motion.Action{
								TestID:   "shortcuts-customize",
								TextFunc: func() string { return locales.ShellCustomize(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress: func() {
									app.ShortcutsDialogOpen.Set(false)
									app.SettingsSection.Set("shortcuts")
									app.ActiveNav.Set(state.NavSettings)
								},
							},
							motion.Action{
								TestID:   "shortcuts-close",
								TextFunc: func() string { return locales.ActionClose(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ShortcutsDialogOpen.Set(false) },
							},
						},
					},
				},
			},
		},
	}
}

// contextWindowDetailsDialog displays detailed token usage, cached tokens, context fill progress,
// and a one-click Compact Context trigger for the active session.
func contextWindowDetailsDialog(cx *core.Scope, app *state.AppState) core.Node {
	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.ContextWindowSheet(cx, app)
	}
	colors := ui.ColorsOf(cx)
	metricRow := func(label func() string, value func() string) core.Node {
		return core.View{
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(6, 4),
				Borders:        core.Edges{Bottom: 1},
			},
			StyleFunc: func() core.Style {
				return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
			},
			Children: []core.Node{
				theme.Textf(label, 12.5, ui.Regular, colors.Muted),
				theme.Textf(value, 12.5, ui.Semibold, colors.Text),
			},
		}
	}

	usageOf := func() protocol.SessionUsage { return formdata.SelectedUsage(app) }

	return motion.Dialog{
		TestID:    "context-window-dialog",
		Open:      app.ContextWindowOpen.Get,
		TitleFunc: func() string { return locales.ContextWindowTitle(cx) },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(440), core.Pt(480)),
		OnOpenChange: func(open bool, _ base.Reason) {
			app.ContextWindowOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10, Width: core.Pct(100)},
				Children: []core.Node{
					// Progress bar
					core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween},
								Children: []core.Node{
									theme.Textf(func() string {
										u := usageOf()
										if u.ContextWindowMaxTokens <= 0 {
											return "0 / —"
										}
										return usageview.CompactTokens(int64(u.ContextWindowUsed)) + " / " + usageview.CompactTokens(int64(u.ContextWindowMaxTokens)) + " tokens"
									}, 12, ui.Medium, colors.Text),
									theme.Textf(func() string {
										u := usageOf()
										if u.ContextWindowMaxTokens <= 0 {
											return "0%"
										}
										return fmt.Sprintf("%d%%", int(100*float64(u.ContextWindowUsed)/float64(u.ContextWindowMaxTokens)))
									}, 12, ui.Semibold, colors.Accent),
								},
							},
							core.View{
								Style:     core.Style{Height: core.Pt(8), Width: core.Pct(100), CornerRadius: 4},
								StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} },
								Children: []core.Node{
									core.View{
										Style: core.Style{Height: core.Pct(100), CornerRadius: 4},
										StyleFunc: func() core.Style {
											u := usageOf()
											pct := float32(0)
											if u.ContextWindowMaxTokens > 0 {
												pct = float32(100 * float64(u.ContextWindowUsed) / float64(u.ContextWindowMaxTokens))
												if pct > 100 {
													pct = 100
												}
											}
											fill := colors.Accent()
											if pct >= 85 {
												fill = core.RGB(0xdc2626)
											} else if pct >= 65 {
												fill = core.RGB(0xd97706)
											}
											return core.Style{Width: core.Pct(pct), Background: fill}
										},
									},
								},
							},
						},
					},
					core.View{
						Children: []core.Node{
							metricRow(func() string { return locales.ContextInputTokens(cx) }, func() string { return usageview.CompactTokens(int64(usageOf().InputTokens)) }),
							metricRow(func() string { return locales.ContextCachedTokens(cx) }, func() string { return usageview.CompactTokens(int64(usageOf().CachedInputTokens)) }),
							metricRow(func() string { return locales.ContextOutputTokens(cx) }, func() string { return usageview.CompactTokens(int64(usageOf().OutputTokens)) }),
							metricRow(func() string { return locales.ContextEstCost(cx) }, func() string { return usageview.Spend(usageOf().TotalCostUSD) }),
						},
					},
					usageview.AgentAccountUsage(cx, app, func() string {
						if ag := app.SelectedSession(); ag != nil {
							return ag.Provider
						}
						return ""
					}),
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter},
						Children: []core.Node{
							motion.Action{
								TestID:   "btn-compact-context",
								TextFunc: func() string { return locales.ContextCompactNow(cx) },
								Icon:     lucide.Sparkles,
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  func() { formdata.CompactContext(app) },
							},
							motion.Action{
								TestID:   "context-window-close",
								TextFunc: func() string { return locales.ActionClose(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ContextWindowOpen.Set(false) },
							},
						},
					},
				},
			},
		},
	}
}

// diagnosticsDialog shows live Kaji daemon, transport, provider, and Go runtime diagnostics
// with one-click JSON export to clipboard.
func diagnosticsDialog(cx *core.Scope, app *state.AppState) core.Node {
	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.DiagnosticsSheet(cx, app)
	}
	colors := ui.ColorsOf(cx)

	diagRow := func(label string, val func() string) core.Node {
		return core.View{
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Padding:        core.Symmetric(5, 4),
				Borders:        core.Edges{Bottom: 1},
			},
			StyleFunc: func() core.Style {
				return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
			},
			Children: []core.Node{
				theme.Text(label, 12, ui.Regular, colors.Muted),
				theme.Textf(val, 12, ui.Medium, colors.Text),
			},
		}
	}

	return motion.Dialog{
		TestID:    "diagnostics-dialog",
		Open:      app.DiagnosticsOpen.Get,
		TitleFunc: func() string { return locales.DiagnosticsTitle(cx) },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(460), core.Pt(520)),
		OnOpenChange: func(open bool, _ base.Reason) {
			app.DiagnosticsOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10, Width: core.Pct(100)},
				Children: []core.Node{
					core.View{
						Children: []core.Node{
							diagRow("Connection", app.ConnStatus.Get),
							diagRow("Server ID", func() string {
								if id := app.ServerInfo.Get().ServerID; id != "" {
									return id
								}
								return "—"
							}),
							diagRow("Platform", func() string { return runtime.GOOS + "/" + runtime.GOARCH + " · " + runtime.Version() }),
							diagRow("Goroutines", func() string { return fmt.Sprintf("%d", runtime.NumGoroutine()) }),
							diagRow("Providers", func() string {
								ready, all := formdata.ReadyProviders(app)
								return fmt.Sprintf("%d ready / %d total", ready, all)
							}),
							diagRow("Workspaces / Sessions", func() string {
								return fmt.Sprintf("%d workspaces · %d sessions", len(app.Workspaces.Get()), len(app.Sessions.Get()))
							}),
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, Gap: 6},
								Children: []core.Node{
									motion.Action{
										TestID:   "btn-copy-diagnostics",
										TextFunc: func() string { return locales.DiagnosticsCopy(cx) },
										Icon:     lucide.Copy,
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress:  func() { formdata.CopyDiagnostics(cx, app) },
									},
									motion.Action{
										TestID:   "btn-copy-daemon-diagnostics",
										TextFunc: func() string { return locales.DiagnosticsCopyDaemon(cx) },
										Icon:     lucide.FileText,
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										Disabled: func() bool { return app.ConnStatus.Get() != "connected" },
										OnPress:  func() { formdata.CopyDaemonDiagnostics(cx, app) },
									},
								},
							},
							motion.Action{
								TestID:   "diagnostics-close",
								TextFunc: func() string { return locales.ActionClose(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.DiagnosticsOpen.Set(false) },
							},
						},
					},
				},
			},
		},
	}
}
