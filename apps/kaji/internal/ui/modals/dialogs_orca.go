package modals

import (
	"fmt"
	"slices"
	"strings"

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

func responsiveDialogStyle(cx *core.Scope, desktopWidth, maxWidth core.Length) func() core.Style {
	return func() core.Style {
		w := cx.Env().Window().Width
		if w > 0 && w < theme.CompactBreakpoint {
			return core.Style{Width: core.Pct(100), MinWidth: core.Pt(0), MaxWidth: core.Pct(100)}
		}
		return core.Style{Width: desktopWidth, MaxWidth: maxWidth}
	}
}

func responsiveBodyStyle(cx *core.Scope, gap core.Points, desktopMin, desktopMax core.Length) func() core.Style {
	return func() core.Style {
		w := cx.Env().Window().Width
		if w > 0 && w < theme.CompactBreakpoint {
			return core.Style{Gap: gap, Width: core.Pct(100), MinWidth: core.Pt(0), MaxWidth: core.Pct(100)}
		}
		st := core.Style{Gap: gap, Width: core.Pct(100), MinWidth: core.Pt(0)}
		if desktopMax != (core.Length{}) {
			st.MaxWidth = desktopMax
		}
		return st
	}
}

// arenaLauncherDialog implements Orca's Parallel Multi-Agent Git Worktree Arena modal:
// pick a base workspace, enter one prompt, configure 2-4 competing session lanes, and launch simultaneously.
func arenaLauncherDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	selectedWSID := core.NewSignal(cx, "")
	prompt := core.NewSignal(cx, "")
	check := core.NewSignal(cx, "")
	slots := core.NewSignalFunc(cx, []formdata.ArenaSlotDraft{
		{ID: "slot-1", Provider: "demo", Model: "kaji-fast", Label: "Lane A · Fast"},
		{ID: "slot-2", Provider: "demo", Model: "kaji-pro", Label: "Lane B · Pro"},
	}, nil)
	slotSeq := 2
	var session uint64
	host := app.ActiveHostID.GetUntracked()
	cx.Cleanup(func() { session++ })

	// Sync default base workspace whenever the dialog opens.
	cx.Effect(func() {
		session++
		if current := app.ActiveHostID.Get(); current != host {
			host = current
			selectedWSID.Set("")
			prompt.Set("")
			check.Set("")
		}
		if app.ArenaLauncherOpen.Get() {
			cx.Untrack(func() {
				if selectedWSID.GetUntracked() == "" {
					if cur := app.SelectedWorkspaceID.GetUntracked(); cur != "" {
						selectedWSID.Set(cur)
					} else {
						for _, w := range app.Workspaces.GetUntracked() {
							if !w.Archived {
								selectedWSID.Set(w.ID)
								break
							}
						}
					}
				}
				app.LoadArenaStandings()
				if check.GetUntracked() == "" {
					check.Set(app.LastArenaCheck(selectedWSID.GetUntracked()))
				}
				if req, ok := app.PendingArena(selectedWSID.GetUntracked()); ok && prompt.GetUntracked() == "" {
					prompt.Set(req.Prompt)
					check.Set(req.Check)
					var restore []formdata.ArenaSlotDraft
					for _, slot := range req.Slots {
						slotSeq++
						restore = append(restore, formdata.ArenaSlotDraft{ID: fmt.Sprintf("slot-%d", slotSeq), Label: slot.Label, Model: slot.Model, Provider: slot.Provider})
					}
					slots.Set(restore)
				}
			})
		}
	})

	availableProviders := func() []protocol.ProviderSnapshotEntry {
		all := app.Providers.GetUntracked()
		var out []protocol.ProviderSnapshotEntry
		for _, p := range all {
			if p.Status == protocol.ProviderStatusReady || p.Provider == "demo" {
				out = append(out, p)
			}
		}
		if len(out) == 0 {
			out = append(out, protocol.ProviderSnapshotEntry{
				Provider: "demo",
				Label:    "Kaji Demo Agent",
				Models: []protocol.AgentModelDefinition{
					{ID: "kaji-fast", Label: "Kaji Demo Fast"},
					{ID: "kaji-pro", Label: "Kaji Demo Pro"},
				},
			})
		}
		return out
	}

	// switchSlotProvider gives the slot the provider next names from the current one.
	switchSlotProvider := func(slotID string, next func(current string) protocol.ProviderSnapshotEntry) {
		slots.Update(func(list []formdata.ArenaSlotDraft) []formdata.ArenaSlotDraft {
			out := append([]formdata.ArenaSlotDraft(nil), list...)
			for i := range out {
				if out[i].ID == slotID {
					nextP := next(out[i].Provider)
					out[i].Provider = nextP.Provider
					if len(nextP.Models) > 0 {
						out[i].Model = nextP.Models[0].ID
					} else {
						out[i].Model = ""
					}
					out[i].Label = fmt.Sprintf("Lane %c · %s", 'A'+i, nextP.Provider)
					break
				}
			}
			return out
		})
	}
	cycleSlotProvider := func(slotID string) {
		provs := availableProviders()
		switchSlotProvider(slotID, func(current string) protocol.ProviderSnapshotEntry {
			for j, p := range provs {
				if p.Provider == current {
					return provs[(j+1)%len(provs)]
				}
			}
			return provs[0]
		})
	}

	addSlot := func() {
		if len(slots.GetUntracked()) >= 4 {
			return
		}
		slotSeq++
		provs := availableProviders()
		p := provs[slotSeq%len(provs)]
		model := ""
		if len(p.Models) > 0 {
			model = p.Models[slotSeq%len(p.Models)].ID
		}
		slots.Update(func(list []formdata.ArenaSlotDraft) []formdata.ArenaSlotDraft {
			return append(append([]formdata.ArenaSlotDraft(nil), list...), formdata.ArenaSlotDraft{
				ID:       fmt.Sprintf("slot-%d", slotSeq),
				Provider: p.Provider,
				Model:    model,
				Label:    fmt.Sprintf("Lane %c · %s", 'A'+len(list), p.Provider),
			})
		})
	}

	removeSlot := func(id string) {
		if len(slots.GetUntracked()) <= 1 {
			return
		}
		slots.Update(func(list []formdata.ArenaSlotDraft) []formdata.ArenaSlotDraft {
			out := make([]formdata.ArenaSlotDraft, 0, len(list))
			for _, s := range list {
				if s.ID != id {
					out = append(out, s)
				}
			}
			return out
		})
	}

	checks := func() bool { return app.ServerInfo.Get().Features.ArenaChecks }
	launch := func() {
		txt := strings.TrimSpace(prompt.GetUntracked())
		if txt == "" {
			app.NotifyError(locales.ArenaPromptRequired(cx))
			return
		}
		wsID := selectedWSID.GetUntracked()
		if wsID == "" {
			wsID = app.SelectedWorkspaceID.GetUntracked()
		}
		if wsID == "" {
			app.NotifyError(locales.ArenaWorkspaceRequired(cx))
			return
		}
		var reqSlots []protocol.ArenaSlot
		for _, s := range slots.GetUntracked() {
			reqSlots = append(reqSlots, protocol.ArenaSlot{
				Provider: s.Provider,
				Model:    s.Model,
				Label:    s.Label,
			})
		}
		checkCommand := ""
		if checks() {
			checkCommand = strings.TrimSpace(check.GetUntracked())
		}
		generation := session
		sentSlots := slices.Clone(slots.GetUntracked())
		app.LaunchArena(protocol.ArenaLaunchRequest{
			BaseWorkspaceID: wsID,
			Prompt:          txt,
			Slots:           reqSlots,
			Check:           checkCommand,
		}, func() bool {
			if generation != session || !app.ArenaLauncherOpen.GetUntracked() || selectedWSID.GetUntracked() != wsID || strings.TrimSpace(prompt.GetUntracked()) != txt || !slices.Equal(slots.GetUntracked(), sentSlots) {
				return false
			}
			prompt.Set("")
			app.ArenaLauncherOpen.Set(false)
			return true
		})
	}

	activeWorkspaces := func() []protocol.Workspace {
		var out []protocol.Workspace
		for _, w := range app.Workspaces.Get() {
			if !w.Archived && w.ArenaGroupID == "" {
				out = append(out, w)
			}
		}
		if len(out) == 0 {
			for _, w := range app.Workspaces.Get() {
				if !w.Archived {
					out = append(out, w)
				}
			}
		}
		return out
	}

	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.ArenaSheet(cx, app, sheetui.ArenaForm{
			Base: selectedWSID, Prompt: prompt, Check: check, Checks: checks, Slots: slots.Get, Workspaces: activeWorkspaces, Providers: availableProviders,
			SetProvider: func(slotID string, p protocol.ProviderSnapshotEntry) {
				switchSlotProvider(slotID, func(string) protocol.ProviderSnapshotEntry { return p })
			},
			Add: addSlot, Remove: removeSlot, Launch: launch,
		})
	}
	return motion.Dialog{
		TestID:    "arena-launcher-dialog",
		Open:      app.ArenaLauncherOpen.Get,
		TitleFunc: func() string { return locales.ArenaTitle(cx) },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(560), core.Pt(620)),
		OnOpenChange: func(open bool, _ base.Reason) {
			app.ArenaLauncherOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, Width: core.Pct(100)},
				Children: []core.Node{
					theme.Textf(func() string { return locales.ArenaSubtitle(cx) }, 12.5, ui.Regular, colors.Muted),

					// Base workspace selector pills
					core.View{
						Style: core.Style{Gap: 6},
						Children: []core.Node{
							theme.Textf(func() string { return locales.ArenaBaseRepo(cx) }, 12, ui.Medium, colors.Text),
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
								Children: []core.Node{
									core.Each(activeWorkspaces, func(w protocol.Workspace) string { return w.ID },
										func(cx *core.Scope, item func() protocol.Workspace, _ func() int) core.Node {
											w := item()
											selected := func() bool { return selectedWSID.Get() == w.ID }
											return motion.Button{
												TestID:  "arena-base-" + w.ID,
												Label:   w.Title,
												OnPress: func(core.PressEvent) { selectedWSID.Set(w.ID) },
												Style: core.Style{
													Direction:    core.Row,
													AlignItems:   core.AlignCenter,
													Gap:          5,
													Padding:      core.Symmetric(4, 10),
													CornerRadius: 999,
													BorderWidth:  1,
												},
												StyleFunc: func() core.Style {
													if selected() {
														return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
													}
													return core.Style{BorderColor: colors.Line(), Color: colors.Muted()}
												},
												Children: []core.Node{
													theme.Icon(lucide.FolderGit2, 12, theme.Inherited),
													core.Text{Content: w.Title, MaxLines: 1, Style: core.Style{FontSize: 12}},
												},
											}
										}),
								},
							},
						},
					},

					// Shared broadcast prompt
					motion.Input{
						TestID:          "arena-prompt-input",
						Value:           prompt.Get,
						OnChange:        prompt.Set,
						Multiline:       true,
						PlaceholderFunc: func() string { return locales.ArenaPromptPlaceholder(cx) },
						LabelFunc:       func() string { return locales.ArenaTitle(cx) },
						Style:           core.Style{MinHeight: core.Pt(78)},
					},

					core.Show{When: checks, Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Gap: 6},
							Children: []core.Node{
								theme.Textf(func() string { return locales.ArenaCheck(cx) }, 12, ui.Medium, colors.Text),
								motion.Input{
									TestID:          "arena-check-input",
									Value:           check.Get,
									OnChange:        check.Set,
									NoAutoCorrect:   true,
									PlaceholderFunc: func() string { return locales.ArenaCheckPlaceholder(cx) },
									LabelFunc:       func() string { return locales.ArenaCheck(cx) },
								},
							},
						}
					}},

					// Competing worktree lane slots
					core.View{
						Style: core.Style{Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
								Children: []core.Node{
									theme.Textf(func() string { return locales.ArenaLanesHeading(cx, fmt.Sprint(len(slots.Get())), "4") }, 12, ui.Medium, colors.Text),
									motion.Action{
										TestID:   "btn-arena-add-slot",
										TextFunc: func() string { return locales.ArenaAddSlot(cx) },
										Icon:     lucide.Plus,
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress:  addSlot,
									},
								},
							},
							core.Each(slots.Get, func(s formdata.ArenaSlotDraft) string { return s.ID },
								func(cx *core.Scope, item func() formdata.ArenaSlotDraft, _ func() int) core.Node {
									s := item()
									return core.View{
										TestID: "arena-slot-" + s.ID,
										Style: core.Style{
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifySpaceBetween,
											Wrap:           core.Wrap,
											Padding:        core.Symmetric(7, 10),
											CornerRadius:   8,
											BorderWidth:    1,
											Gap:            8,
										},
										StyleFunc: func() core.Style {
											return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
												Children: []core.Node{
													theme.Icon(lucide.GitBranch, 13, colors.Accent),
													theme.Textf(func() string { return item().Label }, 12.5, ui.Medium, colors.Text),
													theme.ProviderMark{Provider: item().Provider, Extends: app.ProviderExtends(item().Provider), Size: 14},
													motion.Badge{Text: item().Provider + " · " + item().Model},
													core.Show{
														When: func() bool { _, ok := app.ArenaStanding(item().Provider, item().Model); return ok },
														Then: func(cx *core.Scope) core.Node {
															return theme.Textf(func() string {
																st, _ := app.ArenaStanding(item().Provider, item().Model)
																return locales.ArenaKept(cx, fmt.Sprint(st.Kept), fmt.Sprint(st.Entered))
															}, 11.5, ui.Regular, colors.Muted)
														},
													},
												},
											},
											core.View{
												Style: core.Style{Direction: core.Row, Gap: 4, FlexShrink: core.NoShrink},
												Children: []core.Node{
													motion.Action{
														TextFunc: func() string { return locales.ArenaSwitchProvider(cx) },
														Variant:  ui.ButtonOutline,
														Size:     ui.SizeSmall,
														OnPress:  func() { cycleSlotProvider(s.ID) },
													},
													motion.IconButton{
														Icon:      lucide.X,
														Size:      24,
														LabelFunc: func() string { return locales.ArenaRemoveLane(cx) },
														OnPress:   func() { removeSlot(s.ID) },
													},
												},
											},
										},
									}
								}),
						},
					},

					// Footer actions
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8, Margin: core.Edges{Top: 4}},
						Children: []core.Node{
							motion.Action{
								TestID:   "arena-launch-cancel",
								TextFunc: func() string { return locales.ActionCancel(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ArenaLauncherOpen.Set(false) },
							},
							motion.Action{
								TestID:   "arena-launch-submit",
								TextFunc: func() string { return locales.ArenaLaunchBtn(cx) },
								Icon:     lucide.GitFork,
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  launch,
							},
						},
					},
				},
			},
		},
	}
}
