package screens

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/updater"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

// settingsSectionView is how Settings shows a section of state.SettingsSections: its row in the section list and its page.
type settingsSectionView struct {
	icon   func() *core.SVG
	label  func(cx *core.Scope) string
	render func(cx *core.Scope, app *state.AppState) core.Node
}

// settingsSectionViews holds the view of every section of state.SettingsSections.
var settingsSectionViews = map[string]settingsSectionView{
	state.SettingsGeneral:       {lucide.SlidersHorizontal, locales.SettingsGeneral, settingsGeneral},
	state.SettingsAppearance:    {lucide.Palette, locales.SettingsAppearance, settingsAppearance},
	state.SettingsNotifications: {lucide.Bell, locales.SettingsNotifications, settingsNotifications},
	state.SettingsShortcuts:     {lucide.Keyboard, locales.SettingsShortcuts, settingsShortcuts},
	state.SettingsVoice:         {lucide.Mic, locales.SettingsVoice, settingsVoiceAndSpeech},
	state.SettingsProviders:     {lucide.Bot, locales.SettingsProviders, settingsProviders},
	state.SettingsModels:        {lucide.BrainCircuit, locales.SettingsModels, settingsModels},
	state.SettingsProfiles:      {lucide.UserCheck, locales.SettingsProfiles, settingsProfilesAndSkills},
	state.SettingsPrompts:       {lucide.ScrollText, locales.SettingsPrompts, settingsPrompts},
	state.SettingsAgentTools:    {lucide.Wrench, locales.SettingsAgentTools, settingsAgentTools},
	state.SettingsBots:          {lucide.Bot, locales.BotsSettingsTitle, settingsBots},
	state.SettingsWorktrees:     {lucide.GitBranch, locales.SettingsWorktrees, settingsWorkspaceCleanup},
	state.SettingsIntegrations:  {lucide.Layers, locales.SettingsIntegrations, settingsIntegrations},
	state.SettingsSecrets:       {lucide.KeyRound, locales.SecretsTitle, settingsSecrets},
	state.SettingsHosts:         {lucide.Server, locales.SettingsHosts, settingsHosts},
	state.SettingsDevices:       {lucide.MonitorSmartphone, locales.SettingsDevices, connectedDevicesSection},
	state.SettingsAccess:        {lucide.ShieldCheck, locales.SettingsAccess, settingsAccess},
	state.SettingsTunnels:       {lucide.Globe, locales.SettingsTunnelsHub, settingsTunnelsAndHub},
	state.SettingsDaemon:        {lucide.ServerCog, locales.SettingsDaemon, settingsDaemonSection},
	state.SettingsPlugins:       {lucide.Puzzle, locales.NavPlugins, settingsPlugins},
	state.SettingsAbout:         {lucide.Info, locales.SettingsAbout, settingsAbout},
}

// settingsGroupLabel names a group of the section list.
func settingsGroupLabel(cx *core.Scope, g state.SettingsGroup) string {
	switch g {
	case state.SettingsGroupAgents:
		return locales.SettingsGroupAgents(cx)
	case state.SettingsGroupCode:
		return locales.SettingsGroupCode(cx)
	case state.SettingsGroupConnections:
		return locales.SettingsGroupConnections(cx)
	}
	return locales.SettingsGeneral(cx)
}

// SettingsSectionInfo is how the command center shows a section of state.SettingsSections: its name, its group's name ("" for Plugins and About, which have none) and its icon.
func SettingsSectionInfo(cx *core.Scope, sec state.SettingsSectionDef) (label, group string, icon func() *core.SVG) {
	v := settingsSectionViews[sec.ID]
	if sec.Group != "" {
		group = settingsGroupLabel(cx, sec.Group)
	}
	return v.label(cx), group, v.icon
}

// settingsDisclosure shares the same full-row button and expansion semantics across the navigation and the General form.
func settingsDisclosure(cx *core.Scope, id string, icon func() *core.SVG, label func() string, open func() bool, toggle func(), summary func() string) motion.Button {
	colors := ui.ColorsOf(cx)
	title := ui.Textf(label, 14, ui.Regular, colors.Text)
	title.Style.FlexShrink = core.Shrink(1)
	title.Style.FlexGrow = 1
	title.Style.MinWidth = core.Pt(0)
	children := []core.Node{motion.Crest(icon, 24, open), title}
	if summary != nil {
		children = append(children, ui.Textf(summary, 12, ui.Regular, colors.Muted))
	}
	children = append(children, settingsArrow(cx, open))
	return motion.Button{
		TestID: id, LabelFunc: label, HintFunc: summary, Expanded: open,
		OnPress:   func(core.PressEvent) { toggle() },
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(10, 12), MinHeight: core.Pt(44), CornerRadius: 8},
		StyleFunc: func() core.Style { return core.Style{FocusVisible: ui.FocusRing(cx, 2)} },
		Children:  children,
	}
}

func settingsArrow(cx *core.Scope, open func() bool) core.Node {
	return ui.IconOf(func() *core.SVG {
		if open() {
			return lucide.ChevronDown()
		}
		return lucide.ChevronRight()
	}, 14, ui.ColorsOf(cx).Muted)
}

func settingsGroupButton(cx *core.Scope, g state.SettingsGroup, expanded *core.Signal[state.SettingsGroup], phone bool) motion.Button {
	icon := lucide.Bot
	switch g {
	case state.SettingsGroupCode:
		icon = lucide.Braces
	case state.SettingsGroupConnections:
		icon = lucide.Network
	}
	id := "settings-group-" + string(g)
	label := func() string { return settingsGroupLabel(cx, g) }
	open := func() bool { return expanded.Get() == g }
	toggle := func() {
		if expanded.GetUntracked() == g {
			expanded.Set("")
		} else {
			expanded.Set(g)
		}
	}
	if phone {
		return motion.Button{
			TestID: id, LabelFunc: label, Expanded: open,
			OnPress:  func(core.PressEvent) { toggle() },
			Children: []core.Node{motion.FormRow{Icon: icon, TitleFunc: label, Control: settingsArrow(cx, open), MinHeight: 44}},
		}
	}
	btn := settingsDisclosure(cx, id, icon, label, open, toggle, nil)
	btn.Style.Padding = core.Symmetric(6, 10)
	btn.Style.MinHeight = core.Pt(32)
	return btn
}

// settingsPhoneGroups are Settings' sections as a phone's grouped list, each row opening its page through open. Shortcuts are left out where there is no keyboard.
func settingsPhoneGroups(cx *core.Scope, open func(id string)) []core.Node {
	keyboard := func() bool {
		switch cx.Env().Idiom() {
		case core.IdiomDesktop, core.IdiomMac:
			return true
		}
		return false
	}
	expanded := core.NewSignal(cx, state.SettingsGroup(""))
	var common, groups, other []core.Node
	var previous state.SettingsGroup
	for _, sec := range state.SettingsSections {
		v := settingsSectionViews[sec.ID]
		row := motion.FormRow{
			TestID: "settings-nav-" + sec.ID, Icon: v.icon,
			TitleFunc: func() string { return v.label(cx) },
			OnPress:   func() { open(sec.ID) },
		}
		switch g := sec.Group; g {
		case state.SettingsGroupGeneral:
			if sec.ID == state.SettingsShortcuts {
				common = append(common, core.Show{When: keyboard, Then: func(*core.Scope) core.Node { return row }})
			} else {
				common = append(common, row)
			}
		case "":
			other = append(other, row)
		default:
			if g != previous {
				groups = append(groups, settingsGroupButton(cx, g, expanded, true))
				previous = g
			}
			groups = append(groups, core.Show{
				When: func() bool { return expanded.Get() == g },
				Then: func(*core.Scope) core.Node { return row },
			})
		}
	}
	return []core.Node{motion.FormSection{DividerInset: motion.FormDivider, Children: common}, motion.FormSection{DividerInset: motion.FormDivider, Children: groups}, motion.FormSection{DividerInset: motion.FormDivider, Children: other}}
}

// SettingsScreen implements Paseo's canonical list+detail Settings shell, its sections under the groups of state.SettingsSections, then Plugins and About.
func SettingsScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)

	navRow := func(sec state.SettingsSectionDef) motion.Button {
		v := settingsSectionViews[sec.ID]
		label := func() string { return v.label(cx) }
		return motion.Button{
			TestID:    "settings-nav-" + sec.ID,
			LabelFunc: label,
			OnPress:   func(core.PressEvent) { app.SettingsSection.Set(sec.ID) },
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(5, 8), CornerRadius: 18},
			StyleFunc: func() core.Style {
				if app.SettingsSection.Get() == sec.ID {
					return core.Style{Background: core.RGB(0x1e505e), Color: motion.Gilt(), BorderWidth: 1, BorderColor: motion.Gilt()}
				}
				return core.Style{Color: colors.Text()}
			},
			Children: []core.Node{
				motion.Crest(v.icon, 25, func() bool { return app.SettingsSection.Get() == sec.ID }),
				core.Text{ContentFunc: label, Style: core.Style{FontSize: 13}},
			},
		}
	}
	// Follow deep links as well as clicks. Opening another group only previews its destinations until a page is selected.
	expanded := core.NewSignal(cx, state.SettingsGroup(""))
	cx.Effect(func() {
		active := app.SettingsSection.Get()
		for _, sec := range state.SettingsSections {
			if sec.ID == active {
				expanded.Set(sec.Group)
				return
			}
		}
	})
	navRows := func(strip bool) []core.Node {
		var rows []core.Node
		var previous state.SettingsGroup
		for _, sec := range state.SettingsSections {
			g := sec.Group
			if g == "" || g == state.SettingsGroupGeneral {
				rows = append(rows, navRow(sec))
				continue
			}
			if g != previous {
				rows = append(rows, settingsGroupButton(cx, g, expanded, false))
				previous = g
			}
			rows = append(rows, core.Show{
				When: func() bool { return expanded.Get() == g },
				Then: func(*core.Scope) core.Node {
					row := navRow(sec)
					if !strip {
						row.Style.Margin.Left = 12
					}
					return row
				},
			})
		}
		return rows
	}

	// The section list gives way to the strip in the compact layout, and also when the screen itself, beside the sidebar of a narrow window, leaves the detail column too little room for a setting's title beside its controls.
	screenWidth := core.NewSignal(cx, core.Points(0))
	isCompact := core.NewMemo(cx, func() bool {
		w := cx.Env().Window().Width
		if w > 0 && w < theme.CompactBreakpoint {
			return true
		}
		sw := screenWidth.Get()
		return sw > 0 && sw < settingsListMinScreenWidth
	})

	// A phone window shows Settings the way the phone's own settings do: the sections as a grouped list, each opening its page in the list's place (state.ShellUIState.MoreDetailOpen), with back to the list.
	phone := core.NewMemo(cx, func() bool {
		w := cx.Env().Window().Width
		return app.CompactLayout.Get() || w > 0 && w < theme.CompactBreakpoint
	})
	pageOpen := app.Shell.MoreDetailOpen
	listShown := func() bool { return phone.Get() && !pageOpen.Get() }
	phoneGroups := settingsPhoneGroups(cx, func(id string) {
		app.SettingsSection.Set(id)
		pageOpen.Set(true)
	})

	// Pages are built as their section shows, each one's setting rows scrolled to and highlighted from here (settingItem).
	scroll := &settingsScroll{scroll: &core.Ref{}, content: &core.Ref{}}
	settingsScrollKey.Provide(cx, scroll)
	// The phone's header names the open page, so the page's sections leave that title out (sectionTitle).
	settingsHeaderKey.Provide(cx, func() string {
		if phone.Get() && pageOpen.Get() {
			return settingsSectionViews[app.SettingsSection.Get()].label(cx)
		}
		return ""
	})
	pages := make([]core.Node, 0, len(state.SettingsSections))
	for _, sec := range state.SettingsSections {
		id, render := sec.ID, settingsSectionViews[sec.ID].render
		pages = append(pages, core.Show{
			When: func() bool { return app.SettingsSection.Get() == id },
			Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "settings-page-" + id, Style: core.Style{Gap: 16}, Children: []core.Node{
					core.Show{When: func() bool { return !phone.Get() }, Then: func(cx *core.Scope) core.Node {
						label, group, icon := SettingsSectionInfo(cx, sec)
						return core.View{TestID: "sigil-" + id, Style: core.Style{Direction: core.Row, Gap: 12, AlignItems: core.AlignCenter}, Children: []core.Node{
							motion.Crest(icon, 44, func() bool { return true }),
							core.View{Style: core.Style{FlexGrow: 1, Gap: 2}, Children: []core.Node{
								core.Show{When: func() bool { return group != "" && group != label }, Then: func(*core.Scope) core.Node { return ui.Text(group, 11, ui.Medium, colors.Muted) }}, ui.Text(label, 18, ui.Semibold, colors.Accent),
							}},
							ui.Text("✦", 20, ui.Semibold, colors.Accent),
						}}
					}},
					render(cx, app),
				}}
			},
		})
	}

	return core.View{
		TestID:   "screen-settings",
		Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		OnLayout: func(b core.Bounds) { screenWidth.Set(b.Size.Width) },
		Children: []core.Node{
			screenHeader(cx, app, lucide.Settings, func() string {
				if phone.Get() && pageOpen.Get() {
					return settingsSectionViews[app.SettingsSection.Get()].label(cx)
				}
				return locales.NavSettings(cx)
			}, nil),
			motion.Reveal{
				When: listShown,
				Then: func(cx *core.Scope) core.Node {
					return core.Scroll{
						TestID: "settings-section-list",
						Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						Children: []core.Node{
							core.View{Style: core.Style{Padding: core.All(16), Gap: 20}, Children: phoneGroups},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return isCompact.Get() && !phone.Get() },
				Then: func(cx *core.Scope) core.Node {
					return core.Scroll{
						TestID:     "settings-section-strip",
						Horizontal: true,
						Style:      core.Style{Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style {
							return core.Style{Background: theme.SidebarSurface(cx), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{
							core.View{Style: core.Style{Direction: core.Row, Padding: core.Symmetric(6, 8), Gap: 4}, Children: navRows(true)},
						},
					}
				},
			},
			core.Show{When: func() bool { return !listShown() }, Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0)},
					Children: []core.Node{
						// Desktop settings category list
						core.Show{
							When: func() bool { return !isCompact.Get() },
							Then: func(cx *core.Scope) core.Node {
								return core.Scroll{
									Style: core.Style{Width: core.Pt(210), FlexShrink: core.NoShrink, Borders: core.Edges{Right: 1}},
									StyleFunc: func() core.Style {
										return core.Style{Background: theme.SidebarSurface(cx), BorderColors: core.EdgeColors{Right: colors.Line()}}
									},
									Children: []core.Node{
										core.View{Style: core.Style{Padding: core.All(9), Gap: 5}, Children: []core.Node{
											core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(29), Top: core.Pt(23), Bottom: core.Pt(23), Width: core.Pt(1)}, StyleFunc: ui.Filled(colors.Border)},
											core.Group(navRows(false)),
										}},
									},
								}
							},
						},

						// Settings detail column (max 720pt)
						core.Scroll{
							Ref:   scroll.scroll,
							Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
							Children: []core.Node{
								core.View{
									Ref:   scroll.content,
									Style: core.Style{Padding: core.All(16), AlignItems: core.AlignCenter},
									Children: []core.Node{
										core.View{
											TestID:   "settings-detail-host",
											Style:    core.Style{Width: core.Pct(100), MaxWidth: core.Pt(720), Gap: 20, Animated: motion.Swap(cx, func() { app.SettingsSection.Get() })},
											Children: pages,
										},
									},
								},
							},
						},
					},
				}
			}},
		},
	}
}

// settingsListMinScreenWidth is the narrowest Settings screen that keeps the 210pt section list: below it the detail column would be narrower than a setting row's controls.
const settingsListMinScreenWidth core.Points = 760

// settingsScroll is the Settings detail column, which a setting row scrolls itself into view in.
type settingsScroll struct{ scroll, content *core.Ref }

// settingsHeaderKey gives a Settings page the title the phone's header shows above it, "" when the header names no page.
var settingsHeaderKey = core.NewKey[func() string]("kaji.settingsHeader", nil)

// sectionTitle is a section's title, or nothing on a phone page whose header already says it, as iOS Settings does not repeat a page's name above its first card.
func sectionTitle(cx *core.Scope, title func(*core.Scope) string) func() string {
	header := settingsHeaderKey.Use(cx)
	return func() string {
		t := title(cx)
		if header != nil && header() == t {
			return ""
		}
		return t
	}
}

// settingsScrollKey gives the setting rows of a Settings page the column they show in.
var settingsScrollKey = core.NewKey[*settingsScroll]("kaji.settingsScroll", nil)

// settingItem is the row of the setting id names in state.SettingsIndex: state.AppState.OpenSetting scrolls it into view and highlights it for a moment.
func settingItem(cx *core.Scope, app *state.AppState, id string, row core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	scroll := settingsScrollKey.Use(cx)
	ref := &core.Ref{}
	highlighted := func() bool { return app.SettingsHighlight.Get() == id }
	cx.Effect(func() {
		if !highlighted() || scroll == nil {
			return
		}
		cx.Untrack(func() {
			ref.Measure(func(_, page core.Bounds, ok bool) {
				if !ok || app.SettingsHighlight.GetUntracked() != id {
					return
				}
				app.SettingVisible(id)
				if content, ok := scroll.content.Bounds(); ok {
					scroll.scroll.ScrollTo(core.Point{Y: max(page.Origin.Y-content.Origin.Y-48, 0)}, true)
				}
			})
		})
	})
	return core.View{
		TestID: "settings-item-" + id,
		Ref:    ref,
		StyleFunc: func() core.Style {
			if highlighted() {
				return core.Style{Background: ui.Alpha(colors.Accent(), 0.16)}
			}
			return core.Style{}
		},
		Children: []core.Node{row},
	}
}

// Keep a linked row visible after the temporary search highlight fades.
func settingsOptions(cx *core.Scope, app *state.AppState, id string, icon func() *core.SVG, title func(*core.Scope) string, items []string, flags func(protocol.DaemonConfig) []bool, rows func(*core.Scope) core.Node) core.Node {
	open := core.NewSignal(cx, false)
	cx.Effect(func() {
		if slices.Contains(items, app.SettingsHighlight.Get()) {
			open.Set(true)
		}
	})
	summary := func() string {
		count := 0
		for _, enabled := range flags(app.DaemonConfig.Get()) {
			if enabled {
				count++
			}
		}
		if count == 0 {
			return locales.SettingsAllOff(cx)
		}
		return locales.SettingsEnabledCount(cx, strconv.Itoa(count))
	}
	return core.Group{
		settingsDisclosure(cx, id, icon, func() string { return title(cx) }, open.Get, func() { open.Set(!open.GetUntracked()) }, summary),
		core.Show{When: open.Get, Then: rows},
	}
}

func settingsGeneral(cx *core.Scope, app *state.AppState) core.Node {
	return core.Group{
		motion.FormSection{
			TitleFunc: sectionTitle(cx, locales.SettingsGeneral),
			Children: []core.Node{
				settingItem(cx, app, "general.language", motion.FormRow{
					TitleFunc: func() string { return locales.Language(cx) },
					Control: ui.Select[string]{
						TestID:   "settings-language-select",
						Value:    app.LanguagePref.Get,
						OnChange: func(v string) { _ = app.LanguagePref.Set(v) },
						Options: []ui.Option[string]{
							{Value: "", LabelFunc: func() string { return locales.LanguageSystem(cx) }},
							{Value: "en", Label: "English"},
							{Value: "zh-Hans", Label: "简体中文"},
							{Value: "ja", Label: "日本語"},
						},
					},
				}),
				settingItem(cx, app, "general.enter-to-send", motion.FormRow{
					TitleFunc:  func() string { return locales.SettingsEnterToSend(cx) },
					DetailFunc: func() string { return locales.SettingsEnterToSendDetail(cx) },
					Control: motion.Switch{
						Checked:  app.EnterToSend.Get,
						OnChange: func(v bool) { _ = app.EnterToSend.Set(v) },
					},
				}),
			},
		},
		motion.FormSection{
			Children: []core.Node{
				settingsOptions(cx, app, "settings-automation", lucide.Workflow, locales.SettingsAgentAutomation,
					[]string{"general.terminal-hooks", "general.usage-limit-auto-resume", "general.review-auto-send"},
					func(cfg protocol.DaemonConfig) []bool {
						return []bool{cfg.EnableTerminalAgentHooks, cfg.UsageLimitAutoResume, cfg.Review.AutoSend}
					},
					func(cx *core.Scope) core.Node {
						return core.Group{
							settingItem(cx, app, "general.terminal-hooks", motion.FormRow{
								TitleFunc:  func() string { return locales.SettingsTerminalHooks(cx) },
								DetailFunc: func() string { return locales.SettingsTerminalHooksDetail(cx) },
								Control: motion.Switch{
									TestID:  "settings-terminal-hooks-switch",
									Checked: func() bool { return app.DaemonConfig.Get().EnableTerminalAgentHooks },
									OnChange: func(v bool) {
										if app.Client() == nil {
											return
										}
										app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.EnableTerminalAgentHooks = v }, nil)
									},
								},
							}),
							settingItem(cx, app, "general.usage-limit-auto-resume", motion.FormRow{
								TitleFunc:  func() string { return locales.SettingsUsageLimitAutoResume(cx) },
								DetailFunc: func() string { return locales.SettingsUsageLimitAutoResumeDetail(cx) },
								Control: motion.Switch{
									TestID:  "settings-usage-limit-auto-resume-switch",
									Checked: func() bool { return app.DaemonConfig.Get().UsageLimitAutoResume },
									OnChange: func(v bool) {
										if app.Client() == nil {
											return
										}
										app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.UsageLimitAutoResume = v }, nil)
									},
								},
							}),
							settingItem(cx, app, "general.review-auto-send", motion.FormRow{
								TitleFunc:  func() string { return locales.SettingsReviewAutoSend(cx) },
								DetailFunc: func() string { return locales.SettingsReviewAutoSendDetail(cx) },
								Control: motion.Switch{
									TestID:  "settings-review-auto-send-switch",
									Checked: func() bool { return app.DaemonConfig.Get().Review.AutoSend },
									OnChange: func(v bool) {
										if app.Client() == nil {
											return
										}
										app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.Review.AutoSend = v }, nil)
									},
								},
							}),
						}
					}),
				settingsOptions(cx, app, "settings-control", lucide.ShieldCheck, locales.SettingsComputerAccess,
					[]string{"general.browser-tools", "general.remote-desktop", "general.agent-computer-use"},
					func(cfg protocol.DaemonConfig) []bool {
						return []bool{cfg.BrowserTools, cfg.RemoteDesktop, cfg.AgentComputerUse}
					},
					func(cx *core.Scope) core.Node {
						return core.Group{
							settingItem(cx, app, "general.browser-tools", motion.FormRow{
								TitleFunc:  func() string { return locales.SettingsBrowserTools(cx) },
								DetailFunc: func() string { return locales.SettingsBrowserToolsDetail(cx) },
								Control: motion.Switch{
									TestID:  "settings-browser-tools-switch",
									Checked: func() bool { return app.DaemonConfig.Get().BrowserTools },
									OnChange: func(v bool) {
										if app.Client() == nil {
											return
										}
										app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.BrowserTools = v }, nil)
									},
								},
							}),
							remoteDesktopSettings(cx, app),
						}
					}),
			},
		},
		motion.FormSection{
			TitleFunc: func() string { return locales.SettingsUpdatesTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "updates.check", motion.FormRow{
					TitleFunc: func() string {
						if app.LocalRevision() != "" {
							return "Kaji · " + appVersion(cx, app)
						}
						return locales.SettingsUpToDate(cx)
					},
					Control: motion.Action{
						TestID:   "settings-check-updates",
						TextFunc: func() string { return locales.SettingsCheckUpdates(cx) },
						Icon:     lucide.RefreshCw,
						Variant:  ui.ButtonOutline,
						Size:     ui.SizeSmall,
						OnPress:  func() { updater.Check(cx) },
					},
				}),
				updateModeRow(cx, app),
				updateChannelRow(cx, app),
			},
		},
	}
}

// settingsAbout is Settings → About: the app's version, what changed, the welcome tour and the open-source licenses of what the app is built from.
func settingsAbout(cx *core.Scope, app *state.AppState) core.Node {
	noticesOpen := core.NewSignal(cx, false)
	return core.Group{motion.FormSection{
		TitleFunc: func() string { return locales.ShellAboutKaji(cx) },
		Children: []core.Node{
			settingItem(cx, app, "about.version", motion.FormRow{
				TitleFunc: func() string { return locales.SettingsVersion(cx) },
				Value:     func() string { return appVersion(cx, app) },
			}),
			localUpdateRow(cx, app),
			settingItem(cx, app, "about.whats-new", motion.FormRow{
				TitleFunc: func() string { return locales.ShellWhatsNew(cx) },
				Control: motion.Action{
					TestID:   "settings-whats-new",
					TextFunc: func() string { return locales.ShellOpen(cx) },
					Variant:  ui.ButtonOutline,
					Size:     ui.SizeSmall,
					OnPress:  func() { app.Shell.ChangelogOpen.Set(true) },
				},
			}),
			settingItem(cx, app, "about.onboarding", motion.FormRow{
				TitleFunc: func() string { return locales.ShellOnboardWelcome(cx) },
				Control: motion.Action{
					TestID:   "settings-onboarding",
					TextFunc: func() string { return locales.ShellOpen(cx) },
					Variant:  ui.ButtonOutline,
					Size:     ui.SizeSmall,
					OnPress: func() {
						app.Shell.OnboardingStep.Set(state.OnboardingAppearance)
						app.Shell.OnboardingOpen.Set(true)
					},
				},
			}),
			// The notices nsgo build collects; a development build has none.
			core.Show{
				When: func() bool { return core.ThirdPartyNotices() != "" },
				Then: func(cx *core.Scope) core.Node {
					return settingItem(cx, app, "about.licenses", motion.FormRow{
						TitleFunc: func() string { return locales.SettingsLicenses(cx) },
						Control: motion.Action{
							TestID:   "settings-licenses",
							TextFunc: func() string { return locales.ShellOpen(cx) },
							Variant:  ui.ButtonOutline,
							Size:     ui.SizeSmall,
							OnPress:  func() { noticesOpen.Set(true) },
						},
					})
				},
			},
		},
	}, motion.Dialog{
		TestID:       "settings-licenses-dialog",
		Open:         noticesOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) { noticesOpen.Set(open) },
		TitleFunc:    func() string { return locales.SettingsLicenses(cx) },
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{MaxHeight: core.Pt(480)},
				Children: []core.Node{
					core.Text{Content: core.ThirdPartyNotices(), Style: core.Style{FontFamily: ui.Mono, FontSize: 11}},
				},
			},
		},
	}}
}

// appVersion is the version nsgo.yaml gives the app, marked as a development build unless nsgo build made it.
func appVersion(cx *core.Scope, app *state.AppState) string {
	if rev := app.LocalRevision(); rev != "" {
		return locales.SettingsVersionDevelopment(cx, rev[:min(10, len(rev))])
	}
	info := core.App()
	v := info.Version
	if v == "" {
		v = "—"
	}
	if info.Build != "" && info.Build != info.Version {
		v += " (" + info.Build + ")"
	}
	if info.Development {
		return locales.SettingsVersionDevelopment(cx, v)
	}
	return v
}

// settingsAppearance is Settings → Appearance: theme, sizes and the workspace tab row, the color themes, and how the chat shows an agent's work.
func settingsAppearance(cx *core.Scope, app *state.AppState) core.Node {
	return core.Group{settingsAppearanceForm(cx, app), motion.FormSection{
		TitleFunc: func() string { return locales.ShellThemes(cx) },
		Children: []core.Node{
			settingItem(cx, app, "appearance.color-theme", core.View{Style: core.Style{Padding: core.All(12)}, Children: []core.Node{shellkit.ThemePicker(cx, app)}}),
		},
	}, settingsChatDisplay(cx, app)}
}

func settingsAppearanceForm(cx *core.Scope, app *state.AppState) core.Node {
	return motion.FormSection{
		TitleFunc: sectionTitle(cx, locales.SettingsAppearance),
		Children: []core.Node{
			settingItem(cx, app, "appearance.theme", motion.FormRow{
				TitleFunc: func() string { return locales.SettingsTheme(cx) },
				Control: ui.Select[string]{
					TestID: "settings-theme-select",
					Value:  app.AppearancePref.Get,
					OnChange: func(v string) {
						_ = app.AppearancePref.Set(v)
						if v != "dark" {
							_ = app.Shell.ThemeVariant.Set("")
						}
					},
					Options: []ui.Option[string]{
						{Value: "system", Label: locales.SettingsThemeSystem(cx)},
						{Value: "light", Label: locales.SettingsThemeLight(cx)},
						{Value: "dark", Label: locales.SettingsThemeDark(cx)},
					},
				},
			}),
			core.Show{
				When: func() bool { return len(theme.PluginThemeChoices(app.Plugins.Get())) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return settingItem(cx, app, "appearance.plugin-theme", motion.FormRow{
						TitleFunc: func() string { return locales.PluginsColorTheme(cx) },
						Control: ui.Select[string]{
							TestID:   "settings-plugin-theme-select",
							Value:    app.PluginTheme.Get,
							OnChange: func(v string) { _ = app.PluginTheme.Set(v) },
							OptionsFunc: func() []ui.Option[string] {
								opts := []ui.Option[string]{{Value: "", Label: locales.PluginsColorThemeDefault(cx)}}
								for _, c := range theme.PluginThemeChoices(app.Plugins.Get()) {
									opts = append(opts, ui.Option[string]{Value: c.Value, Label: c.Label})
								}
								return opts
							},
						},
					})
				},
			},
			settingItem(cx, app, "appearance.interface-size", motion.FormRow{
				TitleFunc: func() string { return locales.SettingsInterfaceSize(cx) },
				Control: ui.Select[int]{
					Value:    app.InterfaceSize.Get,
					OnChange: func(v int) { _ = app.InterfaceSize.Set(v) },
					Options: []ui.Option[int]{
						{Value: 13, Label: "13 pt"},
						{Value: 14, Label: "14 pt"},
						{Value: 15, Label: "15 pt"},
						{Value: 16, Label: "16 pt"},
					},
				},
			}),
			settingItem(cx, app, "appearance.code-size", motion.FormRow{
				TitleFunc: func() string { return locales.SettingsCodeSize(cx) },
				Control: ui.Select[int]{
					Value:    app.CodeSize.Get,
					OnChange: func(v int) { _ = app.CodeSize.Set(v) },
					Options: []ui.Option[int]{
						{Value: 12, Label: "12 pt"},
						{Value: 13, Label: "13 pt"},
						{Value: 14, Label: "14 pt"},
						{Value: 15, Label: "15 pt"},
					},
				},
			}),
			settingItem(cx, app, "appearance.workspace-tabs", motion.FormRow{
				TitleFunc: func() string { return locales.SettingsShowWorkspaceTabs(cx) },
				Control: motion.Switch{
					TestID:    "settings-show-workspace-tabs",
					LabelFunc: func() string { return locales.SettingsShowWorkspaceTabs(cx) },
					Checked:   app.ShowWorkspaceTabs.Get,
					OnChange:  func(on bool) { _ = app.ShowWorkspaceTabs.Set(on) },
				},
			}),
		},
	}
}

func settingsHosts(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	syncSrc := core.NewSignal(cx, "")
	syncDst := core.NewSignal(cx, "")
	syncHost := core.NewSignal(cx, "")
	syncStatus := core.NewSignal(cx, "")
	// Machine status is read when the list is shown, and again as hosts connect.
	cx.Effect(func() {
		_ = app.ConnStatus.Get()
		_ = app.RemoteWorkspaces.Get()
		cx.Untrack(app.Resources.RefreshHostMachines)
	})

	runDirSync := func(direction string) {
		cl := app.Client()
		src := strings.TrimSpace(syncSrc.GetUntracked())
		dst := strings.TrimSpace(syncDst.GetUntracked())
		if cl == nil || src == "" || dst == "" {
			return
		}
		hostID := strings.TrimSpace(syncHost.GetUntracked())
		syncStatus.Set(locales.DirSyncSyncing(cx))
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			res, err := cl.SyncDirectory(ctx, protocol.DirectorySyncRequest{
				SourceDir:    src,
				TargetDir:    dst,
				TargetHostID: hostID,
				Direction:    direction,
			})
			app.Scope.Post(func() {
				if err != nil {
					syncStatus.Set(locales.DirSyncFailed(cx, err.Error()))
					return
				}
				syncStatus.Set(locales.DirSyncSummary(cx, strconv.Itoa(len(res.Copied)), strconv.Itoa(len(res.Updated)), strconv.Itoa(len(res.Deleted)), strconv.Itoa(res.Skipped)))
			})
		}()
	}

	return core.Group{
		motion.FormSection{
			TitleFunc: sectionTitle(cx, locales.SettingsHosts),
			Children: []core.Node{
				core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID },
					func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
						h := item()
						return settingItem(cx, app, state.HostSettingID(state.SettingsHosts, h.ID), motion.FormRow{
							Title: h.Name,
							DetailFunc: func() string {
								hm, ok := app.Resources.Machines.Get()[h.ID]
								switch {
								case ok && hm.Status != nil:
									return h.URL + "\n" + usageview.MachineSummary(cx, *hm.Status)
								case ok && hm.NeedsUpdate:
									return h.URL + "\n" + locales.MachineNeedsUpdate(cx)
								}
								return h.URL
							},
							Control: core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.Show{
										When: func() bool { return app.ActiveHostID.Get() == h.ID },
										Then: func(cx *core.Scope) core.Node {
											return ui.Badge{TextFunc: func() string {
												switch app.ConnStatus.Get() {
												case "connected":
													return locales.HostConnected(cx)
												case "connecting":
													return locales.HostConnecting(cx)
												case "error":
													return locales.HostError(cx)
												}
												return locales.HostDisconnected(cx)
											}}
										},
										Else: func(cx *core.Scope) core.Node {
											return motion.Action{
												TextFunc: func() string { return locales.HostConnect(cx) },
												Variant:  ui.ButtonOutline,
												Size:     ui.SizeSmall,
												OnPress:  func() { go app.ConnectHost(h) },
											}
										},
									},
									core.Show{
										When: func() bool { return h.Transport == state.HostTransportSSH },
										Then: func(cx *core.Scope) core.Node {
											return motion.IconButton{
												TestID:    "host-ssh-setup-" + h.ID,
												Icon:      lucide.Download,
												Size:      24,
												LabelFunc: func() string { return locales.HostSetupInstall(cx) },
												OnPress:   func() { app.OpenSSHSetup(h.ID) },
											}
										},
									},
									core.Show{
										When: func() bool { return !h.IsLocal },
										Then: func(cx *core.Scope) core.Node {
											return motion.IconButton{
												Icon:      lucide.Trash,
												Size:      24,
												LabelFunc: func() string { return locales.HostRemove(cx) },
												OnPress:   func() { app.RemoveHost(h.ID) },
											}
										},
									},
								},
							},
						})
					}),
				// Each row is the action itself, as a phone's settings row is, rather than a title beside a button saying it again.
				settingItem(cx, app, "hosts.add", motion.FormRow{
					TestID:    "settings-add-host",
					Icon:      lucide.Server,
					TitleFunc: func() string { return locales.HostAdd(cx) },
					OnPress:   func() { app.AddHostOpen.Set(true) },
				}),
				settingItem(cx, app, "hosts.pair", motion.FormRow{
					TestID:     "settings-pair",
					Icon:       lucide.QrCode,
					TitleFunc:  func() string { return locales.HostPair(cx) },
					DetailFunc: func() string { return locales.HostPairSubtitle(cx) },
					OnPress:    func() { app.PairDialogOpen.Set(true) },
				}),
			},
		},
		// The relay's one row names it, so its card has no title saying it again.
		motion.FormSection{
			Children: []core.Node{
				settingItem(cx, app, "hosts.relay", motion.FormRow{
					TitleFunc:  func() string { return locales.SettingsRelayEnabled(cx) },
					DetailFunc: func() string { return locales.SettingsRelayDesc(cx) },
					Control: core.View{
						TestID: "settings-relay-switch",
						Children: []core.Node{
							motion.Switch{
								Checked: func() bool { return app.DaemonConfig.Get().RelayEnabled },
								OnChange: func(on bool) {
									if app.Client() == nil {
										return
									}
									app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.RelayEnabled = on }, func(protocol.DaemonConfig) { app.RefreshAll() })
								},
							},
						},
					},
				}),
			},
		},
		motion.FormSection{
			TitleFunc: func() string { return locales.DirSyncTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "hosts.directory-sync", core.View{
					Style: core.Style{Gap: 8, Padding: core.Symmetric(8, 12)},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, Gap: 8},
							Children: []core.Node{
								core.View{
									Style: core.Style{FlexGrow: 1},
									Children: []core.Node{
										motion.Input{Value: syncSrc.Get, OnChange: syncSrc.Set, PlaceholderFunc: func() string { return locales.DirSyncLocalPlaceholder(cx) }, LabelFunc: func() string { return locales.DirSyncLocalPlaceholder(cx) }},
									},
								},
								core.View{
									Style: core.Style{FlexGrow: 1},
									Children: []core.Node{
										motion.Input{Value: syncDst.Get, OnChange: syncDst.Set, PlaceholderFunc: func() string { return locales.DirSyncRemotePlaceholder(cx) }, LabelFunc: func() string { return locales.DirSyncRemotePlaceholder(cx) }},
									},
								},
							},
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
							Children: []core.Node{
								core.View{
									Style: core.Style{FlexGrow: 1},
									Children: []core.Node{
										motion.Input{Value: syncHost.Get, OnChange: syncHost.Set, PlaceholderFunc: func() string { return locales.DirSyncHostPlaceholder(cx) }, LabelFunc: func() string { return locales.DirSyncHostPlaceholder(cx) }},
									},
								},
								motion.Action{
									TextFunc: func() string { return locales.DirSyncPush(cx) },
									Variant:  ui.ButtonPrimary,
									Size:     ui.SizeSmall,
									OnPress:  func() { runDirSync("push") },
								},
								motion.Action{
									TextFunc: func() string { return locales.DirSyncPull(cx) },
									Variant:  ui.ButtonSecondary,
									Size:     ui.SizeSmall,
									OnPress:  func() { runDirSync("pull") },
								},
							},
						},
						core.Show{
							When: func() bool { return syncStatus.Get() != "" },
							Then: func(cx *core.Scope) core.Node {
								return core.Text{
									ContentFunc: syncStatus.Get,
									Style:       core.Style{FontSize: 11.5},
									StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
								}
							},
						},
					},
				}),
			},
		},
	}
}

// providerStatusSlotWidth reserves a consistent trailing badge column width per
// locale so install/detail/config controls align vertically across Ready,
// Not installed, and Disabled rows.
func providerStatusSlotWidth(cx *core.Scope) core.Points {
	switch i18n.Language(cx) {
	case "zh-Hans":
		return 62
	case "ja":
		return 102
	default:
		return 92
	}
}

func settingsProviders(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	acpID := core.NewSignal(cx, "")
	acpCmd := core.NewSignal(cx, "")
	editingProv := core.NewSignal(cx, "")
	binOverride := core.NewSignal(cx, "")
	installLog := core.NewSignal(cx, "")
	detailProv := core.NewSignal(cx, "")
	compact := compactMemo(cx)
	acpCatalogOpen := core.NewSignal(cx, false)
	actions := providerActions{
		install: func(pid string) {
			cl := app.Client()
			p := app.ProviderByID(pid)
			if cl == nil || p == nil {
				return
			}
			installLog.Set(locales.ProviderInstallRunning(cx, p.InstallCommand) + "\n")
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer cancel()
				out, err := cl.InstallProvider(ctx, pid)
				app.Scope.Post(func() {
					if err != nil {
						installLog.Set(out + "\nERROR: " + err.Error())
						app.NotifyError(err.Error())
						return
					}
					installLog.Set(out + "\nOK: " + pid)
					app.NotifyInfo(locales.ProviderInstalled(cx, pid))
				})
				app.RefreshAll()
			}()
		},
		editBinary: func(pid string) {
			if editingProv.GetUntracked() == pid {
				editingProv.Set("")
				return
			}
			editingProv.Set(pid)
			binOverride.Set(app.DaemonConfig.GetUntracked().Providers[pid].BinaryPath)
		},
	}

	saveBinaryOverride := func() {
		pid := editingProv.GetUntracked()
		if app.Client() == nil || pid == "" {
			return
		}
		binaryPath := strings.TrimSpace(binOverride.GetUntracked())
		app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) {
			// A new map, so the edit does not write into the config the daemon last confirmed.
			cfg.Providers = maps.Clone(cfg.Providers)
			if cfg.Providers == nil {
				cfg.Providers = make(map[string]protocol.ProviderUserConf)
			}
			uc := cfg.Providers[pid]
			uc.BinaryPath = binaryPath
			cfg.Providers[pid] = uc
		}, func(protocol.DaemonConfig) {
			editingProv.Set("")
			app.NotifyInfo(pid + ": saved")
			app.RefreshAll()
		})
	}

	addCustomACP := func() {
		cl := app.Client()
		id := strings.TrimSpace(acpID.GetUntracked())
		cmd := strings.TrimSpace(acpCmd.GetUntracked())
		if cl == nil || id == "" || cmd == "" {
			return
		}
		command, args, err := state.ParseCustomACPCommand(cmd)
		if err != nil {
			app.NotifyError(locales.SettingsProviderCustomInvalid(cx, err.Error()))
			return
		}
		app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) {
			// A clipped slice, so the append does not write into the config the daemon last confirmed.
			cfg.CustomACP = append(slices.Clip(cfg.CustomACP), protocol.CustomACPProviderConfig{
				ID:      id,
				Label:   id,
				Command: command,
				Args:    args,
			})
		}, func(protocol.DaemonConfig) {
			acpID.Set("")
			acpCmd.Set("")
			app.NotifyInfo(locales.ProviderCustomAdded(cx, id))
			app.RefreshAll()
		})
	}

	return core.Group{
		motion.FormSection{DividerInset: motion.FormDivider,
			TitleFunc: sectionTitle(cx, locales.SettingsProviders),
			Children: []core.Node{
				core.Each(app.Providers.Get, func(p protocol.ProviderSnapshotEntry) string { return p.Provider },
					func(cx *core.Scope, item func() protocol.ProviderSnapshotEntry, _ func() int) core.Node {
						p := item()
						statusBadgeStyle := core.Style{
							Width:          core.Pct(100),
							AlignSelf:      core.AlignStretch,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
						detail := p.Description
						if p.BinaryPath != "" {
							detail = tildePath(p.BinaryPath)
							if p.Version != "" {
								detail += " · " + p.Version
							}
						}
						updateBadge := core.Show{
							When: func() bool { return item().UpdateAvailable },
							Then: func(cx *core.Scope) core.Node {
								return ui.Badge{TextFunc: func() string { return locales.ProviderUpdateBadge(cx) }, Variant: ui.BadgeWarn}
							},
						}
						installBtn := core.Show{
							When: func() bool {
								return item().InstallCommand != ""
							},
							Then: func(cx *core.Scope) core.Node {
								return motion.Action{
									TestID:   "provider-install-" + p.Provider,
									TextFunc: func() string { return locales.ProviderInstallRun(cx) },
									Variant:  ui.ButtonOutline,
									Size:     ui.SizeSmall,
									OnPress:  func() { actions.install(item().Provider) },
								}
							},
						}
						detailBtn := motion.IconButton{
							TestID:    "provider-detail-" + p.Provider,
							Icon:      lucide.SlidersHorizontal,
							Size:      24,
							LabelFunc: func() string { return locales.ProviderDetails(cx) },
							OnPress:   func() { detailProv.Set(p.Provider) },
						}
						configBtn := motion.IconButton{
							TestID:    "provider-config-" + p.Provider,
							Icon:      lucide.Settings,
							Size:      24,
							LabelFunc: func() string { return locales.ProviderCustomBinary(cx) },
							OnPress:   func() { actions.editBinary(p.Provider) },
						}
						statusSlot := core.View{
							StyleFunc: func() core.Style {
								return core.Style{
									Width:          core.Pt(providerStatusSlotWidth(cx)),
									FlexShrink:     core.NoShrink,
									AlignItems:     core.AlignStretch,
									JustifyContent: core.JustifyCenter,
								}
							},
							Children: []core.Node{
								core.Show{
									When: func() bool { return !item().Enabled },
									Then: func(cx *core.Scope) core.Node {
										return ui.Badge{
											TestID:   "provider-disabled-" + item().Provider,
											TextFunc: func() string { return locales.ProviderDisabledBadge(cx) },
											Style:    statusBadgeStyle,
										}
									},
									Else: func(cx *core.Scope) core.Node {
										return ui.Badge{
											TestID: "provider-status-" + p.Provider,
											TextFunc: func() string {
												if item().Status == protocol.ProviderStatusReady {
													return locales.SettingsProviderAvailable(cx)
												}
												return locales.SettingsProviderUnavailable(cx)
											},
											Style: statusBadgeStyle,
										}
									},
								},
							},
						}
						leading := core.View{
							Style:    core.Style{Width: core.Pt(24), Height: core.Pt(24), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
							Children: []core.Node{theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 18, TestID: "provider-icon-" + p.Provider}},
						}
						// A phone gives the name the row's width: the status stays at its end, the row opens the provider's details, and installing and the custom path sit under the name.
						return core.View{
							TestID: "provider-row-" + p.Provider,
							Children: []core.Node{
								core.Show{
									When: compact.Get,
									Then: func(cx *core.Scope) core.Node {
										return motion.FormRow{
											TestID:  "provider-open-" + p.Provider,
											Leading: leading,
											Title:   p.Label,
											Below: core.Text{
												Content:   detail,
												MaxLines:  1,
												Style:     core.Style{FontSize: 13},
												StyleFunc: ui.Colored(colors.Muted),
											},
											Control: core.View{
												Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{updateBadge, statusSlot},
											},
											OnPress: func() { detailProv.Set(p.Provider) },
										}
									},
									Else: func(cx *core.Scope) core.Node {
										return motion.FormRow{
											Leading: leading,
											Title:   p.Label,
											Detail:  detail,
											Control: core.View{
												Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{updateBadge, installBtn, detailBtn, configBtn, statusSlot},
											},
										}
									},
								},
							},
						}
					}),
				// Custom binary path override editor
				motion.Reveal{
					When: func() bool { return editingProv.Get() != "" },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							// The row wraps on a phone, so the path gets the full width and the buttons sit under it.
							Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Gap: 8, Padding: core.All(12)},
							Children: []core.Node{
								core.View{
									Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(260)},
									Children: []core.Node{
										motion.Input{
											TestID:          "provider-binary-input",
											Value:           binOverride.Get,
											OnChange:        binOverride.Set,
											PlaceholderFunc: func() string { return locales.ProviderCustomBinary(cx) + " (" + editingProv.Get() + ")" },
											LabelFunc:       func() string { return locales.ProviderCustomBinary(cx) },
										},
									},
								},
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
									Children: []core.Node{
										motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { editingProv.Set("") }},
										motion.Action{TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: saveBinaryOverride},
									},
								},
							},
						}
					},
				},
				// Live install / update output box
				core.Show{
					When: func() bool { return strings.TrimSpace(installLog.Get()) != "" },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Padding: core.All(12), Gap: 4},
							Children: []core.Node{
								ui.Textf(func() string { return locales.ProviderInstallOutput(cx) }, 12, ui.Medium, colors.Muted),
								core.Scroll{
									Style:     core.Style{MaxHeight: core.Pt(140), Padding: core.All(8), CornerRadius: 6, BorderWidth: 1},
									StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
									Children:  []core.Node{core.Text{ContentFunc: installLog.Get, Style: core.Style{FontFamily: ui.Mono, FontSize: 11.5}}},
								},
							},
						}
					},
				},
			},
		},
		motion.FormSection{
			TitleFunc: func() string { return locales.SettingsProviderCustom(cx) },
			Children: []core.Node{
				motion.FormRow{
					TitleFunc: func() string { return locales.SettingsAcpProviderId(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{Value: acpID.Get, OnChange: acpID.Set, Placeholder: "e.g. my-agent", LabelFunc: func() string { return locales.SettingsAcpProviderId(cx) }}},
					},
				},
				motion.FormRow{
					TitleFunc: func() string { return locales.SettingsAcpCommand(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{Value: acpCmd.Get, OnChange: acpCmd.Set, Placeholder: "e.g. my-agent --acp", LabelFunc: func() string { return locales.SettingsAcpCommand(cx) }}},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 6, Padding: core.All(12)},
					Children: []core.Node{
						motion.Action{TestID: "acp-catalog-open", Icon: lucide.LayoutGrid, TextFunc: func() string { return locales.AcpCatalogTitle(cx) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { acpCatalogOpen.Set(true) }},
						motion.Action{TextFunc: func() string { return locales.ActionCreate(cx) }, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: addCustomACP},
					},
				},
			},
		},
		providerDetailDialog(cx, app, detailProv, actions),
		acpCatalogDialog(cx, app, acpCatalogOpen),
	}
}

// settingsModels is Settings → Agents → Models & permissions: the reviewer of tool requests in auto permission mode, the turn and cost limits, auto-compact and the model of one-shot metadata generations.
func settingsModels(cx *core.Scope, app *state.AppState) core.Node {
	return core.Group{
		settingsAutoReview(cx, app),
		settingsLimits(cx, app),
		settingsAutoCompact(cx, app),
		settingsMetadataGeneration(cx, app),
	}
}

// settingsShortcuts lists every keyboard action with its key under where the key works, and lets the user record a new key, unassign it or reset it (Paseo keyboard/shortcut-override-store.ts).
func settingsShortcuts(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	sectionsOut := []core.Node{
		core.View{
			Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
			Children: []core.Node{
				motion.Action{
					TestID:   "shortcuts-reset-all",
					TextFunc: func() string { return locales.ShellResetAll(cx) },
					Variant:  ui.ButtonGhost,
					Size:     ui.SizeSmall,
					Disabled: func() bool { return len(sh.ShortcutOverrides.Get()) == 0 },
					OnPress:  sh.ResetAllShortcuts,
				},
			},
		},
	}
	for _, scope := range state.ShortcutScopes {
		var rows []core.Node
		for _, a := range state.ShortcutActions {
			if a.Scope == scope {
				rows = append(rows, shortcutRow(cx, app, a.ID, colors))
			}
		}
		if len(rows) == 0 {
			continue
		}
		sectionsOut = append(sectionsOut, motion.FormSection{
			TestID:    "shortcut-scope-" + scope.String(),
			TitleFunc: func() string { return shortcuts.ScopeLabel(cx, scope) },
			Children:  rows,
		})
	}
	return core.View{TestID: "settings-shortcuts", Style: core.Style{Gap: 16}, Children: sectionsOut}
}

func shortcutRow(cx *core.Scope, app *state.AppState, id string, colors ui.Colors) core.Node {
	sh := app.Shell
	recording := func() bool { return sh.ShortcutCapture.Get() == id }
	recorder := &core.Ref{}
	return motion.FormRow{
		TitleFunc: func() string { return shortcuts.Label(cx, id) },
		Control: core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
			Children: []core.Node{
				core.View{
					TestID:    "shortcut-key-" + id,
					Ref:       recorder,
					Focusable: func() bool { return true },
					OnKeyDown: func(ev core.KeyEvent) bool {
						if !recording() {
							return false
						}
						if ev.Key == "escape" && ev.Modifiers == (core.Modifiers{}) {
							sh.ShortcutCapture.Set("")
							return true
						}
						combo := state.ComboFromKeyEvent(ev, cx.Env().AppleKeys())
						if combo == "" {
							return true
						}
						if a, _ := state.ShortcutActionByID(id); !a.Scope.Allows(combo) {
							app.NotifyError(locales.ShellShortcutNeedsModifier(cx, shortcuts.Display(cx, combo), shortcuts.Display(cx, "mod+"+combo)))
							return true
						}
						if other := sh.ShortcutConflict(id, combo); other != "" {
							app.NotifyError(locales.ShellShortcutTaken(cx, shortcuts.Display(cx, combo), shortcuts.Label(cx, other)))
							return true
						}
						sh.SetShortcut(id, combo)
						sh.ShortcutCapture.Set("")
						return true
					},
					OnBlur: func() {
						if recording() {
							sh.ShortcutCapture.Set("")
						}
					},
					Style: core.Style{MinWidth: core.Pt(96), Padding: core.Symmetric(3, 8), CornerRadius: 6, BorderWidth: 1, AlignItems: core.AlignCenter},
					StyleFunc: func() core.Style {
						if recording() {
							return core.Style{BorderColor: colors.Accent(), Background: colors.Now().Selection}
						}
						return core.Style{BorderColor: colors.Line(), Background: colors.Inset()}
					},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string {
								if recording() {
									return locales.ShellPressKeys(cx)
								}
								if label := shortcuts.Display(cx, sh.ShortcutCombo(id)); label != "" {
									return label
								}
								return locales.ShellUnassigned(cx)
							},
							MaxLines:  1,
							Style:     core.Style{FontSize: 12, FontFamily: ui.Mono},
							StyleFunc: ui.Colored(colors.Text),
						},
					},
				},
				motion.IconButton{
					TestID:    "shortcut-record-" + id,
					Icon:      lucide.Keyboard,
					Size:      26,
					LabelFunc: func() string { return locales.ShellRecordShortcut(cx) },
					OnPress: func() {
						sh.ShortcutCapture.Set(id)
						cx.Post(recorder.Focus)
					},
				},
				motion.IconButton{
					TestID:    "shortcut-unassign-" + id,
					Icon:      lucide.CircleSlash,
					Size:      26,
					LabelFunc: func() string { return locales.ShellUnassign(cx) },
					Disabled:  func() bool { return sh.ShortcutCombo(id) == "" },
					OnPress:   func() { sh.SetShortcut(id, "") },
				},
				motion.IconButton{
					TestID:    "shortcut-reset-" + id,
					Icon:      lucide.RotateCcw,
					Size:      26,
					LabelFunc: func() string { return locales.ShellResetShortcut(cx) },
					Disabled:  func() bool { return !sh.IsShortcutOverridden(id) },
					OnPress:   func() { sh.ResetShortcut(id) },
				},
			},
		},
	}
}

// --- Shared screen chrome helpers ---

// screenHeader is a destination's header: the sidebar toggle, its icon and title, and trailing (nil for none) at its end. In the compact layout the tab bar takes the sidebar toggle's place, and a screen More opened has back to More's list instead.
func screenHeader(cx *core.Scope, app *state.AppState, icon func() *core.SVG, title func() string, trailing core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	isCompact := core.NewMemo(cx, func() bool {
		w := cx.Env().Window().Width
		return app.CompactLayout.Get() || w > 0 && w < theme.CompactBreakpoint
	})
	// A phone shows back on a page below a tab's root: one of More's destinations, or an open bot or group.
	underMore := func() bool {
		switch app.Shell.MobileTab() {
		case state.MobileTabSettings:
			return !app.Shell.MoreOpen.Get()
		case state.MobileTabBots:
			return app.Bots.DetailOpen()
		}
		return false
	}
	var right []core.Node
	if trailing != nil {
		right = append(right, trailing)
	}
	return core.View{
		Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Borders:        core.Edges{Bottom: 1},
			Gap:            8,
			FlexShrink:     core.NoShrink,
		},
		StyleFunc: func() core.Style {
			st := core.Style{Padding: core.Symmetric(8, 12), Background: ui.Alpha(colors.Surface(), .88), BorderColors: core.EdgeColors{Bottom: colors.Border()}}
			if isCompact.Get() {
				// A phone navigation bar: at least 44pt tall, with the title at the page's 16pt inset.
				st.Padding, st.MinHeight = core.Symmetric(0, 16), core.Pt(44)
			}
			return st
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return !isCompact.Get() },
						Then: func(cx *core.Scope) core.Node {
							// Settings shows no sidebar to toggle (shell.Root), so its header goes back instead.
							return core.Show{
								When: func() bool { return app.ActiveNav.Get() == state.NavSettings },
								Then: func(cx *core.Scope) core.Node {
									return motion.IconButton{
										TestID:    "btn-settings-back",
										Icon:      lucide.ChevronLeft,
										Size:      30,
										LabelFunc: func() string { return locales.ShellBack(cx) },
										OnPress:   app.LeaveSettings,
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return motion.IconButton{
										TestID:    "btn-toggle-sidebar",
										Icon:      lucide.PanelLeft,
										Size:      30,
										LabelFunc: func() string { return locales.SidebarToggle(cx) },
										OnPress:   func() { app.SidebarOpen.Update(func(v bool) bool { return !v }) },
									}
								},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: underMore,
								Then: func(cx *core.Scope) core.Node {
									return motion.IconButton{
										TestID:    "btn-mobile-back",
										Icon:      lucide.ChevronLeft,
										Size:      30,
										LabelFunc: func() string { return locales.ShellBack(cx) },
										OnPress:   func() { app.Shell.MobileBack() },
									}
								},
							}
						},
					},
					shellkit.HistoryButtons(cx, app),
					motion.Crest(icon, 28, func() bool { return true }),
					core.Text{
						ContentFunc: title,
						MaxLines:    1,
						Style:       core.Style{FlexShrink: core.Shrink(1)},
						StyleFunc: func() core.Style {
							if isCompact.Get() {
								return core.Style{FontSize: 17, FontWeight: core.FontWeightSemibold, Color: colors.Text()}
							}
							return core.Style{FontSize: 16, FontWeight: core.FontWeightSemibold, Color: colors.Accent()}
						},
					},
				},
			},
			core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
				Children: right,
			},
		},
	}
}

func centeredEmpty(cx *core.Scope, model string, text func() string, action core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	children := []core.Node{
		motion.Miniature(model, 180, 112),
		ui.Textf(text, 14, ui.Regular, colors.Muted),
	}
	if action != nil {
		children = append(children, action)
	}
	return core.View{
		Style: core.Style{
			FlexGrow:       1,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(32),
			Gap:            10,
		},
		Children: children,
	}
}
