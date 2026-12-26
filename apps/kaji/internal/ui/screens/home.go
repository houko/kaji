package screens

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DispatchForm is the bar itself, whose composer ref names and opens into a page where opens says there is room for one; dispatch starts its task.
func DispatchForm(cx *core.Scope, app *state.AppState, ref *core.Ref, autoFocus, opens bool, dispatch func(stay bool)) core.Node {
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

// HomeChip is the face of a dispatch bar picker: an icon, the current choice and a chevron.
func HomeChip(cx *core.Scope, testID string, icon func() *core.SVG, text func() string) core.Node {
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
		Face: HomeChip(cx, "home-host-face", lucide.Server, func() string {
			if app.Home.Placed() {
				return locales.HomeAutomatic(cx)
			}
			id := app.ActiveHostID.Get()
			for _, host := range app.Hosts.Get() {
				if host.ID == id {
					return companydata.NonEmptyStr(host.Name, host.ID)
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
					TextFunc: func() string { return companydata.NonEmptyStr(item().Name, item().ID) },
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
	return companydata.HomeConfigPicker(cx, app, func(icon func() *core.SVG, session, model func() string) core.Node {
		return HomeChip(cx, "home-config-face", icon, func() string { return session() + " · " + model() })
	})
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
	return companydata.HomeCountPicker(cx, app, HomeChip(cx, "home-count-face", lucide.Users, func() string { return "×" + strconv.Itoa(app.Home.Count.Get()) }))
}
