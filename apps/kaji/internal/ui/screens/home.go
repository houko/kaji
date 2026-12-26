package screens

import (
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Desktop task details open below the list in the same journal.
const homeDetailMinWidth = 1100

// homeMaxSessions is the largest ×N the dispatch bar offers: more than one session runs the task in an arena of that many lanes.
const homeMaxSessions = 4

// HomeScreen offers the first project or the host's task journal.
func HomeScreen(cx *core.Scope, app *state.AppState, dispatchOpen bool) core.Node {
	return core.View{
		TestID: "home-surface",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			screenHeader(cx, app, lucide.Compass, func() string { return locales.NavHome(cx) }, homePaneActions(cx, app)),
			core.Show{
				// A host with workspaces but no projects still triages them.
				When: func() bool { return len(app.Projects.Get()) > 0 || len(app.Workspaces.Get()) > 0 },
				Then: func(cx *core.Scope) core.Node { return homeBody(cx, app, dispatchOpen) },
				Else: func(cx *core.Scope) core.Node { return homeEmpty(cx, app) },
			},
		},
	}
}

func homePaneActions(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	items := []core.Node{}
	for _, k := range shellkit.WorkspacePanes {
		if k == state.PaneDesign {
			continue
		}
		if k == state.PaneTerminal {
			items = append(items, ui.MenuSeparator{})
		}
		icon, label := shellkit.PaneMeta(cx, k)
		items = append(items, motion.MenuItem{
			TestID: "home-pane-" + string(k), TextFunc: label, Icon: icon,
			Shortcut: app.Shell.ShortcutCombo("pane." + string(k)),
			OnSelect: func() { open.Set(false); app.OpenPane(k) },
		})
	}
	icon, label := shellkit.PaneMeta(cx, state.PaneDesign)
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			motion.Action{
				TestID: "home-design", Icon: icon, TextFunc: label, Variant: ui.ButtonOutline, Size: ui.SizeSmall,
				OnPress: func() { app.OpenPane(state.PaneDesign) },
			},
			motion.Menu{
				TestID: "home-tools",
				Open:   open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
				LabelFunc: func() string { return locales.WorkspaceTools(cx) },
				Trigger: ui.Button{Variant: ui.ButtonGhost, Icon: lucide.LayoutGrid, Size: ui.SizeSmall,
					TextFunc: func() string {
						if app.CompactLayout.Get() {
							return ""
						}
						return locales.WorkspaceTools(cx)
					}, LabelFunc: func() string { return locales.WorkspaceTools(cx) }},
				Children: items,
			},
		},
	}
}

// homeEmpty is Home before the first project: the Kaji mark, what Kaji is, and the two ways to start.
func homeEmpty(cx *core.Scope, app *state.AppState) core.Node {
	return core.View{
		TestID: "home-empty",
		Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(32), Gap: 14},
		Children: []core.Node{
			motion.Backdrop("harbor", core.RGBA(0x0c1831, .18), core.RGBA(0x0c1831, .77), core.RGBA(0x0c1831, .82), core.RGBA(0x0c1831, .28)),
			core.View{Style: core.Style{Padding: core.All(17), CornerRadius: 52, BorderWidth: 2, BorderColor: motion.Gilt(), Background: motion.Deep()}, Children: []core.Node{theme.KajiMark{Size: 52, TestID: "home-brand-mark"}}},
			theme.Textf(func() string { return locales.WelcomeTitle(cx) }, 28, ui.Semibold, func() core.Color { return core.RGB(0xfff6df) }),
			core.View{
				Style: core.Style{MaxWidth: core.Pt(460)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.WelcomeSubtitle(cx) },
						Style:       core.Style{FontSize: 15, TextAlign: core.TextAlignCenter, Color: core.RGB(0xe4edff)},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Gap: 10, Margin: core.Edges{Top: 8}},
				Children: []core.Node{
					motion.Action{
						TestID:   "welcome-open-project",
						TextFunc: func() string { return locales.ShellAddProject(cx) },
						Icon:     lucide.FolderPlus,
						Variant:  ui.ButtonPrimary,
						OnPress:  func() { app.NewWorkspaceOpen.Set(true) },
					},
					motion.Action{
						TestID:   "welcome-start-demo",
						TextFunc: func() string { return locales.HomeTryDemo(cx) },
						Icon:     lucide.Sparkles,
						Variant:  ui.ButtonSecondary,
						OnPress:  func() { app.CreateDemoWorkspace() },
					},
				},
			},
		},
	}
}

// A default keyboard cursor keeps shortcuts available without opening a task until the player selects one.
func homeBody(cx *core.Scope, app *state.AppState, dispatchOpen bool) core.Node {
	writing := core.NewSignal(cx, dispatchOpen || core.Untracked(cx, app.Home.Draft) != "")
	cx.Effect(func() {
		if app.Home.FocusDispatch.Get() {
			writing.Set(true)
		}
	})
	colors := ui.ColorsOf(cx)
	motion.Reflow(cx, func() { app.Home.HostFilter.Get() })
	showDetail := core.NewMemo(cx, func() bool {
		if cx.Env().Window().Width < homeDetailMinWidth {
			return false
		}
		_, ok := app.Home.Selected()
		return ok
	})
	cx.Effect(func() {
		on := showDetail.Get()
		reply := app.Home.FocusReply.Get()
		cx.Untrack(func() {
			app.Home.DetailShown.Set(on)
			if on && reply {
				if r, ok := app.Home.Selected(); ok {
					app.Home.Select(r.Key)
				}
			}
		})
	})
	cx.Cleanup(func() { app.Home.DetailShown.Set(false) })
	tallWindow := core.NewMemo(cx, func() bool { return cx.Env().Window().Height > 740 })
	return core.View{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
				Children: []core.Node{
					// On a phone the bar does not take the focus as Home shows, so the keyboard does not cover Home on every visit.
					core.Show{When: writing.Get, Then: func(cx *core.Scope) core.Node {
						return DispatchBar(cx, app, !app.CompactLayout.GetUntracked())
					}, Else: func(cx *core.Scope) core.Node {
						return motion.Button{TestID: "plaza-letter", LabelFunc: func() string { return locales.HomeDispatch(cx) }, OnPress: func(core.PressEvent) { app.Home.Show(true) }, Style: core.Style{AlignSelf: core.AlignCenter, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(10, 36), CornerRadius: 28, Hover: &core.Style{Background: core.RGBA(0x52decc, .1)}}, Children: []core.Node{
							core.Show{
								When: tallWindow.Get,
								Then: func(cx *core.Scope) core.Node { return motion.Dial(cx, "commission") },
								Else: func(*core.Scope) core.Node { return motion.Miniature("commission", 144, 112) },
							},
							core.View{Style: core.Style{Direction: core.Row, Gap: 10, AlignItems: core.AlignCenter, Background: motion.Gilt(), CornerRadius: 24, Padding: core.Symmetric(10, 28)}, Children: []core.Node{theme.Icon(lucide.Send, 18, motion.Deep), theme.Textf(func() string { return locales.HomeDispatch(cx) }, 16, ui.Semibold, motion.Deep)}},
						}}
					}},
					homeList(cx, app),
				},
			},
			core.Show{
				When: func() bool { return showDetail.Get() && app.Home.Inspecting() },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Width: core.Pct(96), MaxWidth: core.Pt(760), Height: core.Pct(40), AlignSelf: core.AlignCenter, MinHeight: core.Pt(0), CornerRadius: 20, Margin: core.Edges{Bottom: 12}, Overflow: core.Hidden, BorderWidth: 1},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColor: ui.Alpha(colors.Accent(), .55)}
						},
						Children: []core.Node{homeDetail(cx, app)},
					}
				},
			},
		},
	}
}

// --- Dispatch bar ---

// DispatchBar is Home's dispatch bar, which the phone's ＋ also opens in a sheet: the host, project and optional base branch over a composer whose bottom row picks the session, the worktree and how many sessions run the task. Return dispatches and opens the workspace, dispatch.send.stay dispatches and stays for the next task. autoFocus gives its composer the keyboard focus as it shows.
func DispatchBar(cx *core.Scope, app *state.AppState, autoFocus bool) core.Node {
	ref := &core.Ref{}
	h := app.Home
	cx.Effect(func() {
		if !h.FocusDispatch.Get() {
			return
		}
		cx.Untrack(func() {
			h.FocusDispatch.Set(false)
			cx.Post(ref.Focus)
		})
	})
	return dispatchBar(cx, app, ref, autoFocus, true, func(stay bool) { h.Dispatch(stay) })
}

// dispatchBar is the bar itself, whose composer ref names and opens into a page where opens says there is room for one; dispatch starts its task.
func dispatchBar(cx *core.Scope, app *state.AppState, ref *core.Ref, autoFocus, opens bool, dispatch func(stay bool)) core.Node {
	h := app.Home
	colors := ui.ColorsOf(cx)
	focused := core.NewSignal(cx, false)
	sendDisabled := core.NewMemo(cx, func() bool { return h.Project() == nil || h.Uploading() || strings.TrimSpace(h.Draft()) == "" })
	hasAttachments := core.NewMemo(cx, func() bool { return len(h.Attachments()) > 0 || h.Uploading() })
	// The task is what a user types while nothing has the keyboard.
	cx.FocusOnTyping(ref)
	large := workspace.NewLargeEditor(cx, h.Draft, func() string { return "" })
	suggest, triggers := workspace.DispatchCompletions(cx, app)
	return core.View{
		TestID: "home-dispatch-bar",
		Style:  core.Style{Padding: core.Edges{Top: 18, Right: 20, Bottom: 10, Left: 20}, Gap: 8, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink},
		Children: []core.Node{
			core.View{
				Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(760), Gap: 8, BorderWidth: 1, CornerRadius: 17},
				StyleFunc: func() core.Style {
					rim := colors.Border()
					if focused.Get() {
						rim = colors.Accent()
					}
					return core.Style{Background: colors.Inset(), BorderColor: rim, Gradients: []core.Gradient{core.LinearGradient(124, ui.Alpha(colors.Accent(), .12), core.Transparent)}, Padding: core.Symmetric(10, 12)}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.Show{When: func() bool { return !app.CompactLayout.Get() }, Then: func(*core.Scope) core.Node { return motion.Miniature("commission", 54, 38) }},
							homeHostMenu(cx, app),
							theme.Text("◆", 11, ui.Medium, colors.Accent),
							homeProjectMenu(cx, app),
							homeBranchPicker(cx, app),
							core.View{Style: core.Style{FlexGrow: 1}},
							homeProjectTools(cx, app),
						},
					},
					core.Show{
						When: focused.Get,
						Then: func(cx *core.Scope) core.Node {
							return shortcuts.ScopedBindings(app, state.ScopeDispatch, func(id string) {
								switch id {
								case "dispatch.send":
									dispatch(false)
								case "dispatch.send.stay":
									dispatch(true)
								default:
									if a, ok := state.ShortcutActionByID(id); ok && a.Run != nil {
										a.Run(app)
									}
								}
							})
						},
					},
					large.Escape(focused.Get),
					chat.Composer{
						TestID:             "home-dispatch",
						Ref:                ref,
						AutoFocus:          autoFocus,
						Draft:              h.Draft,
						OnDraftChange:      large.Typed(h.SetDraft),
						EditorHeight:       large.Height(cx),
						SubmitBehaviorFunc: large.ReturnKey(cx, app),
						LabelFunc:          func() string { return locales.HomeDispatchPlaceholder(cx) },
						PlaceholderFunc:    func() string { return locales.HomeDispatchPlaceholder(cx) },
						SendLabelFunc:      func() string { return locales.HomeDispatch(cx) },
						OnSend:             func() { dispatch(false) },
						SendDisabled:       sendDisabled.Get,
						OnPaste:            h.Paste, OnDropFiles: h.DropFiles,
						HasAttachments: hasAttachments.Get,
						Attachments: func(cx *core.Scope) core.Node {
							return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: []core.Node{
								core.Each(h.Attachments, state.AttachmentKey, func(cx *core.Scope, item func() protocol.SessionAttachment, _ func() int) core.Node {
									cwd := ""
									if p := core.Untracked(cx, h.Project); p != nil {
										cwd = p.Path
									}
									return workspace.ComposerAttachmentChip(cx, app, cwd, item(), func() { h.MarkUp(item()) }, func() { h.RemoveAttachment(item()) })
								}),
								core.Show{When: h.Uploading, Then: func(cx *core.Scope) core.Node { return theme.Text("…", 13, ui.Regular, colors.Muted) }},
							}}
						},
						Suggest:  suggest,
						Triggers: triggers,
						OnFocus:  func() { focused.Set(true); h.Freeze(state.FreezeFocus|state.FreezePointer, false) },
						OnBlur:   func() { focused.Set(false) },
						Accessory: func(cx *core.Scope) core.Node {
							return core.View{
								// The chips wrap rather than run under Send in a narrow window.
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 4, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
								Children: []core.Node{
									homeConfigMenu(cx, app),
									homeWorktreeSwitch(cx, app),
									homeCountMenu(cx, app),
								},
							}
						},
						Trailing: func(cx *core.Scope) core.Node {
							if !opens {
								return nil
							}
							return large.Button(cx, "home-dispatch-large", ref)
						},
					},
					core.Show{When: h.HasUnassigned, Then: func(cx *core.Scope) core.Node {
						return motion.Action{TestID: "home-carry", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TextFunc: func() string { return locales.ComposerRestorePrompt(cx) }, OnPress: h.CarryUnassigned}
					}},
					homeDispatchRecords(cx, h),
				},
			},
		},
	}
}

// homeChip is the face of a dispatch bar picker: an icon, the current choice and a chevron.
func homeChip(cx *core.Scope, testID string, icon func() *core.SVG, text func() string) core.Node {
	colors := ui.ColorsOf(cx)
	return motion.MenuFace{
		TestID: testID,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(4, 7), CornerRadius: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pct(100), Overflow: core.Hidden},
		StyleFunc: func() core.Style {
			return core.Style{Hover: &core.Style{Background: colors.Now().Selection}}
		},
		Children: []core.Node{
			core.Icon{
				SVGFunc:   icon,
				Style:     core.Style{Width: core.Pt(13), Height: core.Pt(13), FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			},
			core.Text{
				ContentFunc: text,
				MaxLines:    1,
				Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
			},
			theme.Icon(lucide.ChevronDown, 11, colors.Muted),
		},
	}
}

// homeHostMenu switches the host whose projects and workspaces Home shows.
func homeHostMenu(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	return motion.Menu{
		TestID:       "home-host",
		LabelFunc:    func() string { return locales.HomeHost(cx) },
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Trigger:      ui.Button{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pct(100)}},
		Face: homeChip(cx, "home-host-face", lucide.Server, func() string {
			if app.Home.Placed() {
				return locales.HomeAutomatic(cx)
			}
			id := app.ActiveHostID.Get()
			for _, host := range app.Hosts.Get() {
				if host.ID == id {
					return nonEmptyStr(host.Name, host.ID)
				}
			}
			return id
		}),
		Children: []core.Node{
			// The least loaded of the active host and the ones it is connected to.
			core.Show{When: app.Home.CanPlace, Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{
					TestID:   "home-host-automatic",
					TextFunc: func() string { return locales.HomeAutomatic(cx) },
					Checked:  app.Home.Placed,
					OnSelect: func() { app.Home.SetAutomatic(true) },
				}
			}},
			core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID }, func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
				return motion.MenuItem{
					TestID:   "home-host-" + item().ID,
					TextFunc: func() string { return nonEmptyStr(item().Name, item().ID) },
					Checked:  func() bool { return app.ActiveHostID.Get() == item().ID && !app.Home.Placed() },
					OnSelect: func() {
						if core.Untracked(cx, app.Home.CanPlace) {
							app.Home.SetAutomatic(false)
						}
						if host := item(); host.ID != app.ActiveHostID.GetUntracked() {
							go app.ConnectHost(host)
						}
					},
				}
			}),
		},
	}
}

// FirstTask uses the project draft and the same durable dispatch as Home. Only Home shows the full attachment and multi-session controls.
func FirstTask(cx *core.Scope, app *state.AppState, busy func() bool, runDemo, finish func()) core.Node {
	h := app.Home
	colors := ui.ColorsOf(cx)
	ready := func() bool {
		p := app.ProviderByID(h.Config.Get().Provider)
		return p != nil && p.Enabled && p.Status == protocol.ProviderStatusReady
	}
	single := func() bool {
		return h.Count.Get() == 1 && !h.Uploading() && len(h.Attachments()) == 0
	}
	canRun := func() bool {
		return h.Project() != nil && ready() && single() && !busy() && app.ConnStatus.Get() == "connected" && strings.TrimSpace(h.Draft()) != ""
	}
	demo := func(primary bool) core.Node {
		variant := ui.ButtonGhost
		if primary {
			variant = ui.ButtonPrimary
		}
		return motion.Action{TestID: "onboarding-run-demo", Icon: lucide.Sparkles, Variant: variant, Busy: busy,
			TextFunc: func() string { return locales.ShellOnboardRunDemo(cx) },
			Disabled: func() bool { return busy() || app.ConnStatus.Get() != "connected" }, OnPress: runDemo}
	}
	return core.Show{
		When: func() bool { return h.Project() != nil && ready() },
		Else: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				theme.Textf(func() string { return locales.ShellOnboardDemoHint(cx) }, 13, ui.Regular, colors.Text),
				demo(true),
			}}
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Show{When: single, Else: func(cx *core.Scope) core.Node {
				return theme.Textf(func() string { return locales.ShellOnboardReviewDraft(cx) }, 13, ui.Regular, colors.Muted)
			}, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 8, MinWidth: core.Pt(0)}, Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
						theme.Textf(func() string { return locales.ShellOnboardFirstTask(cx) }, 13, ui.Semibold, colors.Text),
						motion.Action{TestID: "onboarding-example", Icon: lucide.Lightbulb, Variant: ui.ButtonGhost, Size: ui.SizeSmall,
							TextFunc: func() string { return locales.ShellOnboardUseExample(cx) },
							Disabled: func() bool { return busy() || h.Draft() != "" },
							OnPress:  func() { h.SetDraft(locales.ShellOnboardExample(cx)) }},
					}},
					motion.Input{TestID: "onboarding-task", Multiline: true, Value: h.Draft, OnChange: h.SetDraft,
						LabelFunc:       func() string { return locales.ShellOnboardFirstTask(cx) },
						PlaceholderFunc: func() string { return locales.HomeDispatchPlaceholder(cx) }},
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 6}, Children: []core.Node{
						homeConfigMenu(cx, app),
						core.Show{When: func() bool { p := h.Project(); return p != nil && p.IsGitRepo }, Then: func(cx *core.Scope) core.Node { return homeWorktreeSwitch(cx, app) }},
					}},
					core.Show{When: func() bool { return h.Config.Get().Provider != "demo" }, Then: func(cx *core.Scope) core.Node {
						return theme.Textf(func() string { return locales.ShellOnboardCharges(cx) }, 12, ui.Regular, colors.Muted)
					}},
					core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8, JustifyContent: core.JustifyEnd}, Children: []core.Node{
						demo(false),
						motion.Action{TestID: "onboarding-run-task", Icon: lucide.Send, Variant: ui.ButtonPrimary,
							TextFunc: func() string { return locales.ShellOnboardRunTask(cx) },
							Disabled: func() bool { return !canRun() },
							OnPress: func() {
								if core.Untracked(cx, canRun) && h.Dispatch(false) {
									finish()
								}
							}},
					}},
				}}
			}}
		},
	}
}

// homeConfigMenu picks the new session's provider, and in submenus its model and mode.
func homeConfigMenu(cx *core.Scope, app *state.AppState) core.Node {
	return homeConfigPicker(cx, app, func(icon func() *core.SVG, session, model func() string) core.Node {
		return homeChip(cx, "home-config-face", icon, func() string { return session() + " · " + model() })
	})
}

// homeConfigPicker is homeConfigMenu behind the face its layout draws from the session's mark, name and model.
func homeConfigPicker(cx *core.Scope, app *state.AppState, face func(icon func() *core.SVG, session, model func() string) core.Node) core.Node {
	h := app.Home
	open := core.NewSignal(cx, false)
	provider := func() *protocol.ProviderSnapshotEntry {
		cur := h.Config.Get().Provider
		for _, p := range app.Providers.Get() {
			if p.Provider == cur {
				return &p
			}
		}
		return nil
	}
	modelLabel := func() string {
		cur := h.Config.Get().Model
		if p := provider(); p != nil {
			for _, m := range p.Models {
				if m.ID == cur {
					return nonEmptyStr(m.Label, m.ID)
				}
			}
		}
		if cur == "" {
			return locales.ComposerModelDefault(cx)
		}
		return cur
	}
	return motion.Menu{
		TestID:       "home-config",
		LabelFunc:    func() string { return locales.HomeSessionConfig(cx) },
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Trigger:      ui.Button{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pct(100)}},
		Face: face(func() *core.SVG {
			if p := provider(); p != nil {
				return theme.ProviderIconSVG(p.Provider, p.Extends, cx.Dark())
			}
			return theme.ProviderIconSVG(h.Config.Get().Provider, "", cx.Dark())
		}, func() string {
			name := h.Config.Get().Provider
			if p := provider(); p != nil {
				name = nonEmptyStr(p.Label, p.Provider)
			}
			return name
		}, modelLabel),
		Children: []core.Node{
			core.Each(func() []protocol.ProviderSnapshotEntry {
				var out []protocol.ProviderSnapshotEntry
				for _, p := range app.Providers.Get() {
					if p.Enabled {
						out = append(out, p)
					}
				}
				return out
			}, func(p protocol.ProviderSnapshotEntry) string { return p.Provider }, func(cx *core.Scope, item func() protocol.ProviderSnapshotEntry, _ func() int) core.Node {
				return motion.MenuItem{
					TestID:   "home-provider-" + item().Provider,
					Icon:     theme.ProviderIcon(cx, item().Provider, item().Extends),
					TextFunc: func() string { return nonEmptyStr(item().Label, item().Provider) },
					Checked:  func() bool { return h.Config.Get().Provider == item().Provider },
					Disabled: func() bool { return item().Status == protocol.ProviderStatusUnavailable },
					OnSelect: func() { h.SetProvider(item().Provider) },
				}
			}),
			ui.MenuSeparator{},
			core.Dynamic(func(cx *core.Scope) core.Node {
				p := provider()
				if p == nil {
					return core.Group{}
				}
				var models, modes []core.Node
				for _, f := range app.FavoriteModels() {
					provider, id := f.Provider.Provider, f.Model.ID
					models = append(models, motion.MenuItem{
						TestID:   "home-favorite-" + id,
						Icon:     theme.ProviderIcon(cx, provider, f.Provider.Extends),
						Text:     nonEmptyStr(f.Model.Label, id),
						Checked:  func() bool { return h.Config.Get().Provider == provider && h.Config.Get().Model == id },
						OnSelect: func() { h.SetProviderModel(provider, id) },
					})
				}
				if len(models) > 0 {
					models = append([]core.Node{ui.MenuLabel{Text: locales.ModelFavorites(cx)}}, append(models, ui.MenuSeparator{})...)
				}
				for _, m := range p.Models {
					id := m.ID
					models = append(models, motion.MenuItem{
						TestID:   "home-model-" + id,
						Text:     nonEmptyStr(m.Label, id),
						Checked:  func() bool { return h.Config.Get().Model == id },
						OnSelect: func() { h.SetModel(id) },
					})
				}
				for _, m := range p.Modes {
					id := m.ID
					modes = append(modes, motion.MenuItem{
						TestID:   "home-mode-" + id,
						Text:     nonEmptyStr(m.Label, id),
						Checked:  func() bool { return h.Config.Get().Mode == id },
						OnSelect: func() { h.SetMode(id) },
					})
				}
				var out core.Group
				if len(p.Models) > 0 {
					out = append(out, motion.Submenu{TestID: "home-model", Text: locales.BoardModel(cx), Icon: lucide.Sparkles, Back: locales.ShellBack(cx), Children: models})
				}
				if len(modes) > 0 {
					out = append(out, motion.Submenu{TestID: "home-mode", Text: locales.ComposerMode(cx), Back: locales.ShellBack(cx), Children: modes})
				}
				return out
			}),
		},
	}
}

// homeWorktreeSwitch gives the task its own worktree.
func homeWorktreeSwitch(cx *core.Scope, app *state.AppState) core.Node {
	h := app.Home
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(0, 6), FlexShrink: core.NoShrink},
		Children: []core.Node{
			theme.Icon(lucide.GitBranch, 13, colors.Muted),
			motion.Switch{
				TestID:    "home-worktree",
				Size:      ui.SizeSmall,
				Checked:   h.Worktree.Get,
				OnChange:  h.SetWorktree,
				LabelFunc: func() string { return locales.HomeWorktree(cx) },
			},
		},
	}
}

// homeCountMenu picks how many sessions run the task; more than one starts an arena of that many lanes.
func homeCountMenu(cx *core.Scope, app *state.AppState) core.Node {
	return homeCountPicker(cx, app, homeChip(cx, "home-count-face", lucide.Users, func() string { return "×" + strconv.Itoa(app.Home.Count.Get()) }))
}

// homeCountPicker is homeCountMenu behind face.
func homeCountPicker(cx *core.Scope, app *state.AppState, face core.Node) core.Node {
	h := app.Home
	open := core.NewSignal(cx, false)
	items := make([]core.Node, 0, homeMaxSessions)
	for n := 1; n <= homeMaxSessions; n++ {
		items = append(items, motion.MenuItem{
			TestID:   "home-count-" + strconv.Itoa(n),
			TextFunc: func() string { return locales.HomeSessionCount(cx, n) },
			Checked:  func() bool { return h.Count.Get() == n },
			OnSelect: func() { h.Count.Set(n) },
		})
	}
	return motion.Menu{
		TestID:       "home-count",
		LabelFunc:    func() string { return locales.HomeSessionCount(cx, h.Count.Get()) },
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Face:         face,
		Children:     items,
	}
}

// --- Triage list ---

// homeList is the triage list. While it has the keyboard focus its keys walk and decide the rows (state.ScopeList); the pointer on it or the focus in it holds its layout, so rows do not move under either.
func homeList(cx *core.Scope, app *state.AppState) core.Node {
	h := app.Home
	ref := &core.Ref{}
	focused := core.NewSignal(cx, false)
	cx.Cleanup(func() { h.Freeze(state.FreezePointer|state.FreezeFocus, false) })
	cx.Effect(func() {
		if !h.FocusList.Get() {
			return
		}
		cx.Untrack(func() {
			h.FocusList.Set(false)
			cx.Post(ref.Focus)
		})
	})
	projectNames := core.NewMemoFunc(cx, func() map[string]string {
		ps := app.Projects.Get()
		m := make(map[string]string, len(ps))
		for _, p := range ps {
			m[p.ID] = p.Name
		}
		return m
	}, maps.Equal)
	isSelected := core.NewSelector(cx, func() string {
		if r, ok := h.Selected(); ok {
			return r.Key
		}
		return ""
	})
	snoozeOpen := core.NewSelector(cx, h.SnoozeMenu.Get)
	return core.Scroll{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.View{
				TestID:       "home-list",
				Ref:          ref,
				Focusable:    func() bool { return true },
				LabelFunc:    func() string { return locales.NavHome(cx) },
				OnFocusIn:    func() { focused.Set(true); h.Freeze(state.FreezeFocus, true) },
				OnFocusOut:   func() { focused.Set(false); h.Freeze(state.FreezeFocus, false) },
				OnMouseEnter: func(core.MouseEvent) { h.Freeze(state.FreezePointer, true) },
				OnMouseLeave: func(core.MouseEvent) { h.Freeze(state.FreezePointer, false) },
				Style:        core.Style{Padding: core.Edges{Right: 20, Bottom: 20, Left: 20}, AlignItems: core.AlignCenter, CornerRadius: 8},
				StyleFunc:    func() core.Style { return core.Style{FocusVisible: ui.FocusRing(2)} },
				Children: []core.Node{
					core.Show{
						When: focused.Get,
						Then: func(cx *core.Scope) core.Node {
							return shortcuts.ListBindings(app, state.ListHome, func(id string) {
								if a, ok := state.ShortcutActionByID(id); ok && a.Run != nil {
									a.Run(app)
								}
							})
						},
					},
					core.View{
						Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(760), Gap: 2},
						Children: []core.Node{
							core.Show{
								When: func() bool { return h.Filter.Get() != "" || homeMultiHost(app) },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8, Margin: core.Edges{Top: 8}},
										Children: []core.Node{
											core.Show{When: func() bool { return homeMultiHost(app) }, Then: func(cx *core.Scope) core.Node { return homeHostFilter(cx, app) }},
											motion.Reveal{When: func() bool { return h.Filter.Get() != "" }, Then: func(cx *core.Scope) core.Node { return homeFilterChip(cx, app) }},
										},
									}
								},
							},
							core.Show{When: func() bool { return h.PendingWhileFrozen() > 0 }, Then: func(cx *core.Scope) core.Node {
								return motion.Action{TestID: "home-show-new", Variant: ui.ButtonGhost, Size: ui.SizeSmall, TextFunc: func() string { return locales.HomeNewWhileFrozen(cx, h.PendingWhileFrozen()) }, OnPress: func() { h.Freeze(state.FreezePointer|state.FreezeFocus, false); h.FocusDispatch.Set(true) }}
							}},
							core.EachFunc(h.Sections.Get, func(s state.HomeSectionView) string { return s.Key }, equalHomeSectionView, func(cx *core.Scope, sec func() state.HomeSectionView, _ func() int) core.Node {
								return homeSection(cx, app, sec, projectNames.Get, isSelected, snoozeOpen)
							}),
						},
					},
				},
			},
		},
	}
}

// homeFilterChip names the one section the list narrows to (HomeState.Filter) and clears it.
func homeFilterChip(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	h := app.Home
	return core.View{
		TestID: "home-filter",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, AlignSelf: core.AlignStart, Gap: 2, Padding: core.Edges{Left: 10, Right: 2}, CornerRadius: 999, BorderWidth: 1},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent()}
		},
		Children: []core.Node{
			theme.Textf(func() string { return homeSectionTitle(cx, h.Filter.Get()) }, 12, ui.Medium, colors.Text),
			motion.IconButton{
				TestID:    "home-filter-clear",
				Icon:      lucide.X,
				Size:      22,
				IconSize:  12,
				LabelFunc: func() string { return locales.HomeFilterClear(cx) },
				OnPress:   func() { h.Filter.Set("") },
			},
		},
	}
}

// homeMultiHost reports whether Home ranks other hosts' workspaces beside the active host's (tracked): then its rows carry host badges and the list a host filter.
func homeMultiHost(app *state.AppState) bool { return len(app.RemoteHosts()) > 0 }

// homeHostOption is one host the host filter offers.
type homeHostOption struct{ id, name string }

// homeHostFilter picks the one host whose workspaces Home's list shows, or all of them (state.HomeState.HostFilter).
func homeHostFilter(cx *core.Scope, app *state.AppState) core.Node {
	h := app.Home
	open := core.NewSignal(cx, false)
	hostName := func(id string) string {
		if id == app.ActiveHostID.Get() {
			return app.ActiveHostName()
		}
		if rh, ok := app.RemoteHost(id); ok {
			return rh.Name
		}
		return locales.HomeAllHosts(cx)
	}
	return motion.Menu{
		TestID:       "home-hosts",
		LabelFunc:    func() string { return locales.HomeHostFilter(cx) },
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Face: homeChip(cx, "home-hosts-face", lucide.Server, func() string {
			if id := h.HostScope(); id != "" {
				return hostName(id)
			}
			return locales.HomeAllHosts(cx)
		}),
		Children: []core.Node{
			motion.MenuItem{
				TestID:   "home-hosts-all",
				TextFunc: func() string { return locales.HomeAllHosts(cx) },
				Checked:  func() bool { return h.HostScope() == "" },
				OnSelect: func() { _ = h.HostFilter.Set("") },
			},
			ui.MenuSeparator{},
			core.Each(func() []homeHostOption {
				out := []homeHostOption{{id: app.ActiveHostID.Get(), name: app.ActiveHostName()}}
				for _, rh := range app.RemoteHosts() {
					out = append(out, homeHostOption{id: rh.ID, name: rh.Name})
				}
				return out
			}, func(o homeHostOption) string { return o.id }, func(cx *core.Scope, item func() homeHostOption, _ func() int) core.Node {
				return motion.MenuItem{
					TestID:   "home-hosts-" + item().id,
					TextFunc: func() string { return item().name },
					Checked:  func() bool { return h.HostScope() == item().id },
					OnSelect: func() { _ = h.HostFilter.Set(item().id) },
				}
			}),
		},
	}
}

// homeRowHost names the host of a row and its identity color (tracked): the remote host's, or the active host's.
func homeRowHost(app *state.AppState, r state.HomeRow) (name, color string) {
	if r.HostID != "" {
		rh, _ := app.RemoteHost(r.HostID)
		return nonEmptyStr(rh.Name, r.HostID), rh.Color
	}
	id := app.ActiveHostID.Get()
	for _, e := range app.Hosts.Get() {
		if e.ID == id {
			color = e.Color
		}
	}
	return app.ActiveHostName(), color
}

// homeSectionSuffix is the part of a section key after its prefix, for test IDs.
func homeSectionSuffix(key string) string {
	if _, s, ok := strings.Cut(key, ":"); ok {
		return s
	}
	return key
}

// homeSectionTitle names a section of Home's list.
func homeSectionTitle(cx *core.Scope, key string) string {
	switch key {
	case state.HomeNeedsYou:
		return locales.InboxNeedsYou(cx)
	case state.HomeFailed:
		return locales.AttentionFailed(cx)
	case state.HomeReady:
		return locales.HomeReady(cx)
	case state.HomeWorking:
		return locales.InboxWorking(cx)
	}
	return locales.InboxSnoozed(cx)
}

// homeSection is a section's header, which opens and collapses it, and its rows; an empty Needs you says all is clear.
func homeSection(cx *core.Scope, app *state.AppState, sec func() state.HomeSectionView, projectNames func() map[string]string, isSelected, snoozeOpen func(string) bool) core.Node {
	h := app.Home
	colors := ui.ColorsOf(cx)
	key := sec().Key
	suffix := homeSectionSuffix(key)
	emblem := lucide.Clock
	switch key {
	case state.HomeNeedsYou:
		emblem = lucide.Bell
	case state.HomeReady:
		emblem = lucide.Sparkles
	case state.HomeWorking:
		emblem = lucide.Hammer
	case state.HomeFailed:
		emblem = lucide.TriangleAlert
	}
	return core.View{
		TestID: "home-section-" + suffix,
		Style:  core.Style{Gap: 2, Margin: core.Edges{Top: 8}},
		Children: []core.Node{
			motion.Button{
				TestID:    "home-section-toggle-" + suffix,
				LabelFunc: func() string { return homeSectionTitle(cx, key) },
				Expanded:  func() bool { return !sec().Collapsed },
				OnPress:   func(core.PressEvent) { h.Toggle(key) },
				Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(6, 10), CornerRadius: 14},
				StyleFunc: func() core.Style {
					return core.Style{Gradients: []core.Gradient{core.LinearGradient(90, ui.Alpha(colors.Accent(), .14), core.Transparent)}, Hover: &core.Style{Background: colors.Now().Selection}}
				},
				Children: []core.Node{
					core.Icon{
						SVGFunc: func() *core.SVG {
							if sec().Collapsed {
								return lucide.ChevronRight()
							}
							return lucide.ChevronDown()
						},
						Style:     core.Style{Width: core.Pt(12), Height: core.Pt(12)},
						StyleFunc: func() core.Style { return core.Style{Color: colors.Faint()} },
					},
					motion.Crest(emblem, 32, func() bool { return !sec().Collapsed }), theme.Textf(func() string { return homeSectionTitle(cx, key) }, 15, ui.Semibold, colors.Text),
					core.Text{
						TestID:      "home-section-count-" + suffix,
						ContentFunc: func() string { return strconv.Itoa(sec().Count) },
						Style:       core.Style{FontSize: 12},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Faint()} },
					},
					core.Show{
						When: func() bool { return sec().NextWake != nil },
						Then: func(cx *core.Scope) core.Node {
							return theme.Textf(func() string {
								if t := sec().NextWake; t != nil {
									if protocol.IsSnoozeIndefinite(t) {
										return ""
									}
									return locales.HomeWakes(cx, shellkit.WakeLabel(cx, *t, time.Now()))
								}
								return ""
							}, 12, ui.Regular, colors.Faint)
						},
					},
				},
			},
			core.Show{
				When: func() bool { return key == state.HomeNeedsYou && sec().Count == 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "home-all-clear",
						Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(10, 8)},
						Children: []core.Node{
							motion.Miniature("spirit", 46, 46),
							theme.Textf(func() string { return locales.InboxAllClearDetail(cx) }, 13, ui.Regular, colors.Faint),
						},
					}
				},
			},
			core.EachFunc(func() []state.HomeRow { return sec().Rows }, func(r state.HomeRow) string { return r.Key }, equalHomeRow, func(cx *core.Scope, row func() state.HomeRow, _ func() int) core.Node {
				return homeRow(cx, app, row, projectNames, isSelected, snoozeOpen)
			}),
			core.Show{
				When: func() bool { return sec().More > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{AlignItems: core.AlignStart, Padding: core.Edges{Left: 4}},
						Children: []core.Node{
							motion.Action{
								TestID:   "home-show-more-" + suffix,
								TextFunc: func() string { return locales.HomeShowMore(cx, sec().More) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { h.Toggle(state.HomeMoreKey(key)) },
							},
						},
					}
				},
			},
		},
	}
}

// homeRow is one row: the status glyph, the workspace and what it waits on, the toggle of its other sessions' sub-rows, and the actions that answer, finish or snooze it in place. Pressing it selects it for the keys and the detail pane; in a compact window, which has no detail pane, and on a phone at any width, it opens the row, and a phone's rows never show as selected. A long press, or a secondary click, opens its menu.
func homeRow(cx *core.Scope, app *state.AppState, row func() state.HomeRow, projectNames func() map[string]string, isSelected, snoozeOpen func(string) bool) core.Node {
	h := app.Home
	colors := ui.ColorsOf(cx)
	key := row().Key
	wsID := row().Workspace.ID
	selected := func() bool { return isSelected(key) }
	projectName := func() string {
		return projectNames()[row().Workspace.ProjectID]
	}
	title := func() string {
		r := row()
		if r.Sub {
			return nonEmptyStr(r.Session.Title, r.Session.Provider, r.Session.ID)
		}
		return nonEmptyStr(r.Workspace.Title, r.Workspace.ID)
	}
	summaryText := core.NewMemo(cx, func() string { return row().Summary(cx) }).Get
	compact := app.CompactLayout.Get
	// A phone has no hover and no keys to move a selection with, and a tap opens the row however wide the screen is, so its rows show neither.
	touch := cx.Env().Idiom() == core.IdiomPhone
	// The actions wrap below the title once the row is too narrow for both; on a phone the answers take a full-width line of their own under it.
	rowView := core.View{
		TestID: "home-row-" + key,
		Style:  core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(6, 8), CornerRadius: 8, MinWidth: core.Pt(0)},
		StyleFunc: func() core.Style {
			s := core.Style{Borders: core.Edges{Left: 3}, BorderColors: core.EdgeColors{Left: colors.Line()}}
			if !touch {
				s.Background = colors.Surface()
			}
			if row().Answers() || (!touch && selected()) {
				s.BorderColors.Left = colors.Accent()
			}
			if !touch {
				s.Hover = &core.Style{Background: colors.Now().Selection}
			}
			if row().Offline {
				s.Opacity = core.Alpha(0.55)
			}
			if row().Sub {
				s.Padding = core.Edges{Top: 4, Right: 8, Bottom: 4, Left: 32}
			}
			if !touch && selected() {
				s.Background = colors.Now().Selection
			}
			if h.IsMarked(wsID) && !row().Sub {
				s.BorderWidth, s.BorderColor = 1, colors.Accent()
			}
			return s
		},
		Children: []core.Node{
			motion.Button{
				TestID:    "home-select-" + key,
				LabelFunc: title,
				OnPress: func(core.PressEvent) {
					if touch || app.CompactLayout.GetUntracked() {
						h.OpenRow(core.Untracked(cx, row))
						return
					}
					h.Select(key)
					h.FocusList.Set(true)
				},
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(180), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Icon{
						SVGFunc:   func() *core.SVG { return theme.AttentionGlyph(row().Kind)() },
						LabelFunc: func() string { return theme.AttentionLabel(cx, row().Kind) },
						Style:     core.Style{Width: core.Pt(15), Height: core.Pt(15), FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style {
							return core.Style{Color: theme.AttentionColor(row().Kind, cx.Dark(), colors.Faint())}
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.Text{ContentFunc: title, MaxLines: 1, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
									core.Show{
										When: func() bool { return !row().Sub && projectName() != "" },
										Then: func(cx *core.Scope) core.Node {
											return core.Text{ContentFunc: projectName, MaxLines: 1, Style: core.Style{FontSize: 12, FlexShrink: core.Shrink(2)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Faint()} }}
										},
									},
									core.Show{
										When: func() bool { return !row().Sub && homeMultiHost(app) },
										Then: func(cx *core.Scope) core.Node {
											type rowHostMeta struct{ name, color string }
											hostMeta := core.NewMemo(cx, func() rowHostMeta {
												name, color := homeRowHost(app, row())
												return rowHostMeta{name: name, color: color}
											})
											return shellkit.HostBadge(cx, "host-badge-"+key, func() string {
												return hostMeta.Get().name
											}, func() string {
												return hostMeta.Get().color
											})
										},
									},
									core.Show{
										When: func() bool { return row().Workspace.SnoozedUntil != nil && !row().Sub },
										Then: func(cx *core.Scope) core.Node {
											return theme.Textf(func() string { return shellkit.SnoozedLabel(cx, row().Workspace) }, 12, ui.Regular, colors.Faint)
										},
									},
								},
							},
							core.Show{
								When: func() bool { return summaryText() != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										TestID:      "home-summary-" + key,
										ContentFunc: summaryText,
										MaxLines:    1,
										Style:       core.Style{FontSize: 12.5},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
									}
								},
							},
						},
					},
				},
			},
			core.Show{
				When: func() bool { return len(row().Subs) > 0 && !row().Sub },
				Then: func(cx *core.Scope) core.Node {
					return motion.Button{
						TestID:    "home-expand-" + key,
						LabelFunc: func() string { return locales.HomeMoreSessions(cx, len(row().Subs)) },
						Expanded:  func() bool { return h.Expanded(key) },
						OnPress:   func(core.PressEvent) { h.Toggle(key) },
						Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, Padding: core.Symmetric(2, 6), CornerRadius: 6, FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style { return core.Style{Hover: &core.Style{Background: colors.Raised()}} },
						Children: []core.Node{
							theme.Textf(func() string { return locales.HomeMoreSessions(cx, len(row().Subs)) }, 12, ui.Medium, colors.Muted),
							core.Icon{
								SVGFunc: func() *core.SVG {
									if h.Expanded(key) {
										return lucide.ChevronDown()
									}
									return lucide.ChevronRight()
								},
								Style:     core.Style{Width: core.Pt(12), Height: core.Pt(12)},
								StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return !compact() },
				Then: func(cx *core.Scope) core.Node { return homeRowDecisions(cx, app, row, false) },
			},
			homeRowManage(cx, app, row, snoozeOpen),
			core.Show{
				When: compact,
				Then: func(cx *core.Scope) core.Node { return homeRowDecisions(cx, app, row, true) },
			},
		},
	}
	return ui.ContextMenu{
		TestID:  "home-row-menu-" + key,
		Trigger: rowView,
		Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
			return core.Group(homeRowMenu(cx, app, row))
		})},
	}
}

// homeRowMenu is a row's long-press menu: Open, and for a workspace row Done and Snooze. Answers stay on the row's buttons.
func homeRowMenu(cx *core.Scope, app *state.AppState, row func() state.HomeRow) []core.Node {
	h := app.Home
	key := row().Key
	wsID := row().Workspace.ID
	items := []core.Node{
		motion.MenuItem{TestID: "home-menu-open-" + key, TextFunc: func() string { return locales.ShellOpen(cx) }, Icon: lucide.ArrowRight, Disabled: func() bool { return row().Offline }, OnSelect: func() { h.OpenRow(core.Untracked(cx, row)) }},
	}
	if row().Sub || row().HostID != "" {
		return items
	}
	return append(items,
		motion.MenuItem{TestID: "home-menu-done-" + key, Disabled: func() bool { return !app.Shell.CanComplete(wsID) }, TextFunc: func() string { return locales.InboxMarkDone(cx) }, Icon: lucide.Check, OnSelect: func() { h.DoneWorkspaces(h.SnoozeTargets(wsID)) }},
		motion.Submenu{
			TestID:   "home-menu-snooze-" + key,
			Text:     locales.InboxSnooze(cx),
			Icon:     lucide.AlarmClock,
			Back:     locales.ShellBack(cx),
			Children: []core.Node{shellkit.SnoozeItems(cx, app, func() protocol.Workspace { return row().Workspace }, func() []string { return h.SnoozeTargets(wsID) }, nil)},
		},
	)
}

// homeRowDecisions answer a row in place: Deny, Approve and, in a menu, Allow always for a permission, the options of a question, Approve and Deny for a plan. On a phone (full) they fill a line of their own, Deny and Approve in equal halves. A row of an offline host says so before its answers, which are off.
func homeRowDecisions(cx *core.Scope, app *state.AppState, row func() state.HomeRow, full bool) core.Node {
	colors := ui.ColorsOf(cx)
	key := row().Key
	offers := func(verb string) bool {
		r := row()
		return r.HasCard && app.CardOffers(r.Card, verb)
	}
	offline := func() bool { return row().Offline }
	small := func(testID string, text func() string, variant ui.ButtonVariant, press func()) core.Node {
		b := motion.Action{TestID: testID, TextFunc: text, Variant: variant, Size: ui.SizeSmall, Disabled: offline, OnPress: press}
		if !full {
			return b
		}
		b.Style = core.Style{Width: core.Pct(100)}
		return core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(96)}, Children: []core.Node{b}}
	}
	style := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink}
	if full {
		style = core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8, Width: core.Pct(100), Padding: core.Edges{Left: 25}}
	}
	return core.View{
		TestID: "home-decisions-" + key,
		Style:  style,
		Children: []core.Node{
			core.Show{
				When: offline,
				Then: func(cx *core.Scope) core.Node {
					return motion.Action{TestID: "home-offline-" + key, Size: ui.SizeSmall, Variant: ui.ButtonGhost, Icon: lucide.Settings2, TextFunc: func() string { return locales.HomeHostOffline(cx) }, OnPress: func() { app.OpenHostSettings(row().HostID) }}
				},
			},
			core.Show{
				When: func() bool { return offers("deny") },
				Then: func(cx *core.Scope) core.Node {
					return small("home-deny-"+key, func() string { return locales.PermissionDeny(cx) }, ui.ButtonOutline, func() { app.DenyCard(row().Card) })
				},
			},
			core.Show{
				When: func() bool {
					return offers("approve") && (row().Card.Kind == state.SlotPermission || row().Card.Question.Kind == state.QuestionKindPlan)
				},
				Then: func(cx *core.Scope) core.Node {
					return small("home-approve-"+key, func() string { return locales.AttentionApprove(cx) }, ui.ButtonPrimary, func() { app.ApproveCard(row().Card, false) })
				},
			},
			core.Show{
				When: func() bool { return offers("approve_always") && !offline() },
				Then: func(cx *core.Scope) core.Node {
					open := core.NewSignal(cx, false)
					return motion.Menu{
						TestID:       "home-more-" + key,
						LabelFunc:    func() string { return locales.HomeMoreActions(cx) },
						Open:         open.Get,
						OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
						Face: motion.MenuFace{
							Style:    core.Style{Width: core.Pt(26), Height: core.Pt(26), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6},
							Children: []core.Node{theme.Icon(lucide.Ellipsis, 14, colors.Muted)},
						},
						Children: []core.Node{
							motion.MenuItem{TestID: "home-allow-always-" + key, TextFunc: func() string { return locales.PermissionAllowAlways(cx) }, OnSelect: func() { app.ApproveCard(row().Card, true) }},
						},
					}
				},
			},
			// The options are those of the form's active question, which moves on as the user picks (PickQuestionDigit).
			core.Dynamic(func(cx *core.Scope) core.Node {
				r := row()
				if !r.HasCard || r.Card.Kind != state.SlotQuestion || r.Card.Question.Kind == state.QuestionKindPlan {
					return core.Group{}
				}
				qs := r.Card.Question.Questions
				active := app.QuestionAnswerOf(r.Card.DraftQuestion()).Active
				if active >= len(qs) {
					return core.Group{}
				}
				var out core.Group
				for n := 1; n <= 9; n++ {
					if !app.CardOffers(r.Card, "option."+strconv.Itoa(n)) {
						break
					}
					label := qs[active].Options[n-1].Label
					out = append(out, small("home-option-"+key+"-"+strconv.Itoa(n), func() string { return strconv.Itoa(n) + " " + label }, ui.ButtonOutline, func() { app.PickCardOption(row().Card, n) }))
				}
				return out
			}),
		},
	}
}

// homeRowManage finishes, snoozes or opens a row in place: Done and Snooze for a workspace row, then Open. A phone keeps Done for a ready row and Snooze, at a size a finger hits, and the row itself opens it.
func homeRowManage(cx *core.Scope, app *state.AppState, row func() state.HomeRow, snoozeOpen func(string) bool) core.Node {
	h := app.Home
	colors := ui.ColorsOf(cx)
	key := row().Key
	wsID := row().Workspace.ID
	compact := app.CompactLayout.Get
	done := func() { h.DoneWorkspaces(h.SnoozeTargets(wsID)) }
	manages := func() bool { return !row().Sub && row().HostID == "" }
	snooze := func(cx *core.Scope, size core.Points) core.Node {
		return motion.Menu{
			TestID:    "home-snooze-" + key,
			LabelFunc: func() string { return locales.InboxSnooze(cx) },
			Open:      func() bool { return snoozeOpen(wsID) && !row().Sub },
			OnOpenChange: func(o bool, _ base.Reason) {
				if o {
					h.SnoozeMenu.Set(wsID)
				} else if h.SnoozeMenu.GetUntracked() == wsID {
					h.SnoozeMenu.Set("")
				}
			},
			Face: motion.MenuFace{
				Style:    core.Style{Width: core.Pt(size), Height: core.Pt(size), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 6},
				Children: []core.Node{theme.Icon(lucide.AlarmClock, 14, colors.Muted)},
			},
			Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
				return shellkit.SnoozeItems(cx, app, func() protocol.Workspace { return row().Workspace }, func() []string { return h.SnoozeTargets(wsID) }, func() { h.SnoozeMenu.Set("") })
			})},
		}
	}
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
		Children: []core.Node{
			core.Show{
				When: func() bool { return manages() && !compact() },
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						motion.IconButton{
							TestID:   "home-done-" + key,
							Icon:     lucide.Check,
							Size:     26,
							IconSize: 14,
							Disabled: func() bool { return !app.Shell.CanComplete(wsID) }, LabelFunc: func() string { return locales.InboxMarkDone(cx) },
							Tooltip: func() string { return locales.InboxMarkDone(cx) },
							OnPress: done,
						},
						snooze(cx, 26),
					}
				},
			},
			core.Show{
				When: func() bool { return manages() && compact() && row().Kind == state.AttentionReady },
				Then: func(cx *core.Scope) core.Node {
					return motion.Action{TestID: "home-done-" + key, Disabled: func() bool { return !app.Shell.CanComplete(wsID) }, TextFunc: func() string { return locales.InboxMarkDone(cx) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: done}
				},
			},
			core.Show{
				When: func() bool { return manages() && compact() },
				Then: func(cx *core.Scope) core.Node { return snooze(cx, 32) },
			},
			motion.IconButton{
				TestID: "home-open-" + key,
				Icon: func() *core.SVG {
					if compact() {
						return lucide.ChevronRight()
					}
					return lucide.ArrowRight()
				},
				Size:      26,
				IconSize:  14,
				LabelFunc: func() string { return locales.ShellOpen(cx) },
				Tooltip:   func() string { return locales.ShellOpen(cx) },
				Disabled:  func() bool { return row().Offline },
				OnPress:   func() { h.OpenRow(core.Untracked(cx, row)) },
			},
		},
	}
}

// --- Detail pane ---

// homeDetail shows the selected row: the full card it waits on, the session's last turn, and a reply box that denies a permission with the reply as the reason or sends the session the reply.
func homeDetail(cx *core.Scope, app *state.AppState) core.Node {
	h := app.Home
	colors := ui.ColorsOf(cx)
	selected := core.NewMemo(cx, func() string {
		if r, ok := h.Selected(); ok {
			return r.Key
		}
		return ""
	})
	return core.View{
		TestID: "home-detail",
		Style:  core.Style{Animated: motion.Swap(cx, func() { selected.Get() }), FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.Show{
				When: func() bool { return selected.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					row := func() state.HomeRow {
						r, _ := h.Selected()
						return r
					}
					return core.Group{
						core.Scroll{
							Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
							Children: []core.Node{
								core.View{
									Style: core.Style{Padding: core.All(16), Gap: 12},
									Children: []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
											Children: []core.Node{
												core.Icon{
													SVGFunc: func() *core.SVG { return theme.AttentionGlyph(row().Kind)() },
													Style:   core.Style{Width: core.Pt(16), Height: core.Pt(16), FlexShrink: core.NoShrink},
													StyleFunc: func() core.Style {
														return core.Style{Color: theme.AttentionColor(row().Kind, cx.Dark(), colors.Faint())}
													},
												},
												core.Text{
													TestID:      "home-detail-title",
													ContentFunc: func() string { return nonEmptyStr(row().Workspace.Title, row().Workspace.ID) },
													MaxLines:    2,
													Style:       core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexShrink: core.Shrink(1)},
													StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
												},
												motion.Action{
													TestID:   "home-detail-open",
													TextFunc: func() string { return locales.ShellOpen(cx) },
													Icon:     lucide.ArrowRight,
													Variant:  ui.ButtonOutline,
													Size:     ui.SizeSmall,
													Disabled: func() bool { return row().Offline },
													OnPress:  func() { h.OpenRow(core.Untracked(cx, row)) },
												},
												motion.IconButton{TestID: "home-detail-close", Icon: lucide.X, Size: 32, LabelFunc: func() string { return locales.ActionClose(cx) }, OnPress: func() { h.Select(""); h.FocusList.Set(true) }},
											},
										},
										core.EachFunc(func() []state.SlotCard {
											if r := row(); r.Answers() {
												return []state.SlotCard{r.Card}
											}
											return nil
										}, func(c state.SlotCard) string { return c.Key }, equalSlotCard, func(cx *core.Scope, card func() state.SlotCard, _ func() int) core.Node {
											return core.View{
												TestID:    "home-detail-card",
												Style:     core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style { return core.Style{Background: colors.Raised(), BorderColor: colors.Border()} },
												Children:  []core.Node{workspace.AttentionCard(cx, app, core.Untracked(cx, card))},
											}
										}),
										homeLastTurn(cx, row),
									},
								},
							},
						},
						core.Show{
							When: func() bool { return row().RepliesTo() },
							Then: func(cx *core.Scope) core.Node { return homeReply(cx, app, row) },
						},
					}
				},
			},
		},
	}
}

// homeLastTurn is the session's last turn: the prompt and the reply it finished with, or the error it stopped on.
func homeLastTurn(cx *core.Scope, row func() state.HomeRow) core.Node {
	colors := ui.ColorsOf(cx)
	prompt := func() string { return row().Session.LastUserText }
	reply := func() string {
		a := row().Session
		if row().Kind == state.AttentionFailed && a.LastError != "" {
			return state.ErrorText(cx, a.LastError)
		}
		return a.LastAssistantText
	}
	return core.Show{
		When: func() bool { return prompt() != "" || reply() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "home-last-turn",
				Style:  core.Style{Gap: 6},
				Children: []core.Node{
					theme.Textf(func() string { return locales.HomeLastTurn(cx) }, 12, ui.Semibold, colors.Muted),
					core.Show{
						When: func() bool { return prompt() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{ContentFunc: prompt, MaxLines: 3, Style: core.Style{FontSize: 12.5}, StyleFunc: func() core.Style { return core.Style{Color: colors.Faint()} }}
						},
					},
					core.Show{
						When: func() bool { return reply() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{ContentFunc: reply, MaxLines: 12, Style: core.Style{FontSize: 13}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }}
						},
					},
				},
			}
		},
	}
}

// homeReply is the detail pane's reply box: it takes the focus on list.reply, and Return sends what it holds (state.HomeState.Reply).
func homeReply(cx *core.Scope, app *state.AppState, row func() state.HomeRow) core.Node {
	h := app.Home
	colors := ui.ColorsOf(cx)
	ref := &core.Ref{}
	session := core.NewMemo(cx, func() string { return row().Session.ID })
	// shown is the session whose reply text holds.
	shown := core.NewSignal(cx, session.GetUntracked())
	text := core.NewSignal(cx, h.ReplyDrafts[shown.GetUntracked()])
	// The box stays while another row is selected, and holds what was written for that row's session.
	cx.Effect(func() {
		id, written := session.Get(), text.Get()
		if id != shown.GetUntracked() {
			text.Set(h.ReplyDrafts[id])
			shown.Set(id)
			return
		}
		h.ReplyDrafts[id] = written
	})
	cx.Effect(func() {
		if !h.FocusReply.Get() {
			return
		}
		cx.Untrack(func() {
			h.FocusReply.Set(false)
			cx.Post(ref.Focus)
		})
	})
	denies := func() bool {
		r := row()
		return r.HasCard && r.Card.Kind == state.SlotPermission
	}
	send := func() {
		if h.Reply(text.GetUntracked()) {
			text.Set("")
			h.FocusList.Set(true)
		}
	}
	app.ReturnUnsent(cx, func() string { return state.UnsentFromHome(shown.Get()) }, text, nil)
	return core.View{
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.All(12), Borders: core.Edges{Top: 1}, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}} },
		Children: []core.Node{
			motion.Input{
				TestID: "home-reply",
				Ref:    ref,
				Value:  text.Get,
				PlaceholderFunc: func() string {
					if denies() {
						return locales.HomeDenyPlaceholder(cx)
					}
					return locales.HomeReplyPlaceholder(cx)
				},
				LabelFunc: func() string { return locales.HomeReply(cx) },
				OnChange:  text.Set,
				OnSubmit:  func(string) { send() },
				Style:     core.Style{FlexGrow: 1},
			},
			motion.IconButton{
				TestID:    "home-reply-send",
				Icon:      lucide.Send,
				Size:      30,
				IconSize:  14,
				LabelFunc: func() string { return locales.HomeReply(cx) },
				Disabled:  func() bool { return strings.TrimSpace(text.Get()) == "" },
				OnPress:   send,
			},
		},
	}
}
