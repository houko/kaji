package workspace

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// runningPlaceholder says what the keys do with a message while a session of providerID runs its turn: Return queues it, unless the "Press Enter to send" setting makes it start a line, and another key steers the turn where the provider can take a message into it.
func runningPlaceholder(cx *core.Scope, app *state.AppState, providerID string) string {
	enter, alternate := cx.KeyLabel("enter"), shortcuts.Display(cx, app.Shell.ShortcutCombo("composer.send.alternate"))
	p := app.ProviderByID(providerID)
	steers := p != nil && p.Steers
	if !app.EnterToSend.Get() {
		switch {
		case alternate == "":
			return locales.ComposerPlaceholder(cx)
		case steers:
			return locales.ComposerSteers(cx, alternate)
		}
		return locales.ComposerQueues(cx, alternate)
	}
	if !steers || alternate == "" {
		return locales.ComposerQueues(cx, enter)
	}
	return locales.ComposerQueuesOrSteers(cx, enter, alternate)
}

// ComposerConfigMenu is the composer's session configuration chip (session.config): the chip names the provider, model, thinking effort and mode, and its menu picks the provider, and in submenus the model, mode, thinking effort, each of the provider's own options (Paseo composer/session-controls) and the profile, all driven by the provider snapshot. face replaces the chip.
func ComposerConfigMenu(cx *core.Scope, app *state.AppState, face *motion.MenuFace) core.Node {
	colors := ui.ColorsOf(cx)
	open := app.Chat.ConfigOpen
	choose := func(apply func()) func() {
		return func() {
			open.Set(false)
			apply()
		}
	}

	provider := func() *protocol.ProviderSnapshotEntry { return app.ComposerProviderEntry() }
	model := func() *protocol.AgentModelDefinition { return app.ComposerModelEntry() }

	providerLabel := func() string {
		if p := provider(); p != nil {
			return reviewdata.NonEmpty(p.Label, p.Provider)
		}
		return app.ComposerProvider.Get()
	}
	modelLabel := func() string {
		if m := model(); m != nil {
			return m.Label
		}
		if cur := app.ComposerModel.Get(); cur != "" {
			return cur
		}
		return locales.ComposerModelDefault(cx)
	}
	modes := func() []protocol.SessionMode {
		if p := provider(); p != nil {
			return p.Modes
		}
		return nil
	}
	modeLabel := func() string {
		cur := app.ComposerMode.Get()
		for _, m := range modes() {
			if m.ID == cur {
				return m.Label
			}
		}
		if cur == "" {
			return locales.ComposerModelDefault(cx)
		}
		return cur
	}
	thinking := func() []protocol.AgentSelectOption {
		if m := model(); m != nil {
			return m.ThinkingOptions
		}
		return nil
	}
	thinkLabel := func() string {
		cur := app.ComposerThinking.Get()
		for _, o := range thinking() {
			if o.ID == cur {
				return o.Label
			}
		}
		return reviewdata.NonEmpty(cur, locales.ComposerModelDefault(cx))
	}
	controls := func() []protocol.AgentOptionControl {
		p := provider()
		if p == nil {
			return nil
		}
		modelID := ""
		if m := model(); m != nil {
			modelID = m.ID
		}
		return state.ControlsForModel(*p, modelID)
	}
	profileLabel := func() string {
		return cmp.Or(app.ComposerProfile(), locales.ComposerModelDefault(cx))
	}
	// The submenus name their current choice, so each is rebuilt when its name changes. The names are memos because a provider refresh sets an equal snapshot: rebuilding a submenu gives it a new identity and closes it while it is open. Workaround for https://github.com/nsgo-dev/nsgo/issues/3362.
	modelText := core.NewMemo(cx, func() string { return locales.ShellSwitchModel(cx, modelLabel()) })
	modeText := core.NewMemo(cx, func() string {
		if len(modes()) == 0 {
			return ""
		}
		return locales.ShellSwitchMode(cx, modeLabel())
	})
	thinkingText := core.NewMemo(cx, func() string {
		if len(thinking()) == 0 {
			return ""
		}
		return locales.ShellSwitchThinking(cx, thinkLabel())
	})
	profileText := core.NewMemo(cx, func() string {
		if len(app.ApplicableProfiles()) == 0 {
			return ""
		}
		return fmt.Sprintf("%s: %s", locales.ProfilePickerLabel(cx), profileLabel())
	})
	// The chip cuts its end first where it is narrow: the mode goes before the thinking effort, and the model stays longest.
	summary := func() string {
		parts := []string{providerLabel(), modelLabel()}
		if options := thinking(); len(options) > 1 {
			cur := app.ComposerThinking.Get()
			if i := slices.IndexFunc(options, func(o protocol.AgentSelectOption) bool { return o.ID == cur }); i >= 0 {
				parts = append(parts, options[i].Label)
			}
		}
		if len(modes()) > 0 {
			parts = append(parts, modeLabel())
		}
		return strings.Join(parts, " · ")
	}

	if face == nil {
		face = &motion.MenuFace{
			TestID: "composer-config-face",
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(4, 8), CornerRadius: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pct(100), Overflow: core.Hidden},
			StyleFunc: func() core.Style {
				return core.Style{Hover: &core.Style{Background: colors.Hover()}}
			},
			Children: []core.Node{
				// SVGFunc keeps the chip's brand mark in step with the selected provider.
				core.Icon{
					SVGFunc: func() *core.SVG {
						if p := provider(); p != nil {
							return theme.ProviderIconSVG(p.Provider, p.Extends, cx.Dark())
						}
						return theme.ProviderIconSVG(app.ComposerProvider.Get(), "", cx.Dark())
					},
					Style:     core.Style{Width: core.Pt(13), Height: core.Pt(13), FlexShrink: core.NoShrink},
					StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
				},
				core.Text{
					ContentFunc: summary,
					MaxLines:    1,
					Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
				},
				// What subagents run shows only when it differs from this session.
				core.Show{When: func() bool { return subagentModelLabel(app) != "" }, Then: func(cx *core.Scope) core.Node {
					return core.Text{
						TestID:      "composer-subagents-chosen",
						ContentFunc: func() string { return locales.ComposerSubagents(cx, subagentModelLabel(app)) },
						MaxLines:    1,
						Style:       core.Style{FontSize: 12, FlexShrink: core.Shrink(2), MinWidth: core.Pt(0)},
						StyleFunc:   theme.Colored(colors.Muted),
					}
				}},
				theme.Icon(lucide.ChevronDown, 11, colors.Muted),
			},
		}
	}
	return motion.Menu{
		TestID:       "composer-config",
		LabelFunc:    func() string { return locales.ComposerSessionConfig(cx) },
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Placement:    core.PlaceTop,
		Trigger:      ui.Button{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pct(100)}},
		Face:         *face,
		Children: []core.Node{
			core.Each(func() []protocol.ProviderSnapshotEntry {
				var out []protocol.ProviderSnapshotEntry
				for _, p := range app.Providers.Get() {
					if p.Enabled {
						out = append(out, p)
					}
				}
				return out
			}, func(p protocol.ProviderSnapshotEntry) string { return p.Provider },
				func(cx *core.Scope, item func() protocol.ProviderSnapshotEntry, _ func() int) core.Node {
					return motion.MenuItem{
						TestID:   "composer-provider-" + item().Provider,
						Icon:     theme.ProviderIcon(cx, item().Provider, item().Extends),
						TextFunc: func() string { return reviewdata.NonEmpty(item().Label, item().Provider) },
						Checked:  func() bool { return app.ComposerProvider.Get() == item().Provider },
						Disabled: func() bool {
							return item().Status == protocol.ProviderStatusUnavailable && item().Provider != app.ComposerProvider.Get()
						},
						OnSelect: choose(func() { app.SelectComposerProvider(item().Provider) }),
					}
				}),
			ui.MenuSeparator{},

			core.Dynamic(func(cx *core.Scope) core.Node {
				return motion.Submenu{
					TestID: "composer-model",
					Text:   modelText.Get(),
					Icon:   lucide.Sparkles,
					Back:   locales.ShellBack(cx),
					Children: []core.Node{
						core.Show{When: func() bool { return len(app.FavoriteModels()) > 0 }, Then: func(cx *core.Scope) core.Node {
							return core.Group{
								ui.MenuLabel{Text: locales.ModelFavorites(cx)},
								core.Each(app.FavoriteModels, state.FavoriteModel.Key, func(cx *core.Scope, item func() state.FavoriteModel, _ func() int) core.Node {
									f := core.Untracked(cx, item)
									return motion.MenuItem{
										TestID:   "composer-favorite-" + f.Model.ID,
										Icon:     theme.ProviderIcon(cx, f.Provider.Provider, f.Provider.Extends),
										TextFunc: func() string { return reviewdata.NonEmpty(item().Model.Label, f.Model.ID) },
										Checked: func() bool {
											m := model()
											return app.ComposerProvider.Get() == f.Provider.Provider && m != nil && m.ID == f.Model.ID
										},
										OnSelect: choose(func() { app.SelectModel(f.Provider.Provider, f.Model.ID) }),
									}
								}),
								ui.MenuSeparator{},
							}
						}},
						core.Each(func() []protocol.AgentModelDefinition {
							p := provider()
							if p == nil {
								return nil
							}
							return state.VisibleModels(*p, app.ComposerModel.Get())
						}, func(m protocol.AgentModelDefinition) string { return m.ID },
							func(cx *core.Scope, item func() protocol.AgentModelDefinition, _ func() int) core.Node {
								return motion.MenuItem{
									TestID:   "composer-model-" + item().ID,
									TextFunc: func() string { return item().Label },
									Checked: func() bool {
										m := model()
										return m != nil && m.ID == item().ID
									},
									OnSelect: choose(func() { app.SelectComposerModel(item().ID) }),
								}
							}),
						ui.MenuSeparator{},
						motion.MenuItem{
							TestID:   "composer-model-browser",
							TextFunc: func() string { return locales.ModelBrowserTitle(cx) + "…" },
							OnSelect: choose(func() { app.ModelBrowserOpen.Set(true) }),
						},
					},
				}
			}),

			core.Dynamic(func(cx *core.Scope) core.Node {
				text := modeText.Get()
				if text == "" {
					return core.Group{}
				}
				return motion.Submenu{
					TestID: "composer-mode",
					Text:   text,
					Icon:   lucide.Shield,
					Back:   locales.ShellBack(cx),
					Children: []core.Node{
						core.Each(modes, func(m protocol.SessionMode) string { return m.ID },
							func(cx *core.Scope, item func() protocol.SessionMode, _ func() int) core.Node {
								return motion.MenuItem{
									TestID:   "composer-mode-" + item().ID,
									TextFunc: func() string { return item().Label },
									Trailing: core.Text{ContentFunc: func() string { return modeDescription(cx, item()) }, MaxLines: 1, Style: core.Style{FontSize: 11.5, Margin: core.Edges{Left: 16}}, StyleFunc: theme.Colored(colors.Muted)},
									Checked:  func() bool { return app.ComposerMode.Get() == item().ID },
									OnSelect: choose(func() { app.SelectComposerMode(item().ID) }),
								}
							}),
					},
				}
			}),

			allowedMenu(cx, app, choose),

			core.Dynamic(func(cx *core.Scope) core.Node {
				text := thinkingText.Get()
				if text == "" {
					return core.Group{}
				}
				return motion.Submenu{
					TestID: "composer-thinking",
					Text:   text,
					Icon:   lucide.Brain,
					Back:   locales.ShellBack(cx),
					Children: []core.Node{
						core.Each(thinking, func(o protocol.AgentSelectOption) string { return o.ID },
							func(cx *core.Scope, item func() protocol.AgentSelectOption, _ func() int) core.Node {
								return motion.MenuItem{
									TestID:   "composer-thinking-" + item().ID,
									TextFunc: func() string { return item().Label },
									Checked:  func() bool { return app.ComposerThinking.Get() == item().ID },
									OnSelect: choose(func() { app.SelectComposerThinking(item().ID) }),
								}
							}),
					},
				}
			}),

			subagentModelMenu(cx, app, choose),

			core.Each(controls, func(c protocol.AgentOptionControl) string { return c.Type + ":" + c.Key },
				func(cx *core.Scope, item func() protocol.AgentOptionControl, _ func() int) core.Node {
					if item().Type == "select" {
						return composerSelectControl(cx, app, item)
					}
					on := func() bool {
						v, _ := app.ComposerOptions.Get()[item().Key].(bool)
						return v
					}
					// A switch stays open, so several can be set at once.
					return motion.MenuItem{
						TestID:          "composer-option-" + item().Key,
						Icon:            controlIcon(item().Icon),
						TextFunc:        func() string { return item().Label },
						Trailing:        core.Text{ContentFunc: func() string { return item().Description }, MaxLines: 1, Style: core.Style{FontSize: 11.5, Margin: core.Edges{Left: 16}}, StyleFunc: theme.Colored(colors.Muted)},
						Checked:         on,
						NoCloseOnSelect: true,
						OnSelect: func() {
							if on() {
								app.SetComposerOption(item().Key, nil)
							} else {
								app.SetComposerOption(item().Key, true)
							}
						},
					}
				}),

			core.Dynamic(func(cx *core.Scope) core.Node {
				text := profileText.Get()
				if text == "" {
					return core.Group{}
				}
				return motion.Submenu{
					TestID: "composer-profile",
					Text:   text,
					Icon:   lucide.UserCheck,
					Back:   locales.ShellBack(cx),
					Children: []core.Node{
						core.Show{
							// An existing session keeps the instructions it was created with, so only a new one can go without a profile.
							When: func() bool { return app.SelectedSessionID.Get() == "" },
							Then: func(cx *core.Scope) core.Node {
								return motion.MenuItem{
									TestID:   "composer-profile-none",
									TextFunc: func() string { return locales.ComposerModelDefault(cx) },
									Checked:  func() bool { return app.SelectedProfileID.Get() == "" },
									OnSelect: choose(func() { app.SelectedProfileID.Set("") }),
								}
							},
						},
						core.Each(app.ApplicableProfiles, func(p protocol.SessionProfile) string { return p.ID },
							func(cx *core.Scope, item func() protocol.SessionProfile, _ func() int) core.Node {
								return motion.MenuItem{
									TestID:   "composer-profile-" + item().ID,
									TextFunc: func() string { return item().Name },
									Checked:  func() bool { return app.UsesProfile(item()) },
									OnSelect: choose(func() { app.ApplyProfile(item()) }),
								}
							}),
					},
				}
			}),
		},
	}
}

// subagentModelLabel names what subagents run, "" while they run what their creator runs (tracked).
func subagentModelLabel(app *state.AppState) string {
	chosen := app.SubagentModel()
	if chosen.Provider == "" {
		return ""
	}
	if m := app.SubagentModelEntry(); m != nil {
		return m.Label
	}
	return cmp.Or(chosen.Model, chosen.Provider)
}

// subagentModelMenu picks what the sessions that sessions create run: what their creator runs, or a provider's model with its thinking level. It is a setting of the host, so it holds for every conversation there. choose closes the menu around it and applies a choice.
func subagentModelMenu(cx *core.Scope, app *state.AppState, choose func(func()) func()) core.Node {
	is := func(provider, model string) func() bool {
		return func() bool {
			c := app.SubagentModel()
			return c.Provider == provider && (provider == "" || c.Model == model)
		}
	}
	providers := func() []protocol.ProviderSnapshotEntry {
		var out []protocol.ProviderSnapshotEntry
		for _, p := range app.Providers.Get() {
			if p.Enabled && p.Status != protocol.ProviderStatusUnavailable {
				out = append(out, p)
			}
		}
		return out
	}
	thinking := func() []protocol.AgentSelectOption {
		if m := app.SubagentModelEntry(); m != nil {
			return m.ThinkingOptions
		}
		return nil
	}
	return core.Show{When: func() bool { return app.ServerInfo.Get().Features.ChildSessionModel }, Then: func(cx *core.Scope) core.Node {
		return motion.Submenu{
			TestID: "composer-subagents",
			Key:    "composer-subagents",
			TextFunc: func() string {
				return locales.ComposerSubagents(cx, cmp.Or(subagentModelLabel(app), locales.ComposerSubagentsFollow(cx)))
			},
			Icon: lucide.Workflow,
			Back: locales.ShellBack(cx),
			Children: []core.Node{
				ui.MenuLabel{Text: locales.ComposerSubagentsScope(cx, core.Untracked(cx, app.ActiveHostName))},
				motion.MenuItem{
					TestID:   "composer-subagents-follow",
					TextFunc: func() string { return locales.ComposerSubagentsFollow(cx) },
					Checked:  is("", ""),
					OnSelect: choose(func() { app.SelectSubagentModel(protocol.ChildSessionModel{}) }),
				},
				ui.MenuSeparator{},
				core.Each(providers, func(p protocol.ProviderSnapshotEntry) string { return p.Provider }, func(cx *core.Scope, item func() protocol.ProviderSnapshotEntry, _ func() int) core.Node {
					id := core.Untracked(cx, item).Provider
					return motion.Submenu{
						TestID:   "composer-subagents-" + id,
						Key:      "composer-subagents-" + id,
						TextFunc: func() string { return reviewdata.NonEmpty(item().Label, id) },
						Icon:     theme.ProviderIcon(cx, id, core.Untracked(cx, item).Extends),
						Back:     locales.ShellBack(cx),
						Children: []core.Node{
							core.Each(func() []protocol.AgentModelDefinition { return state.VisibleModels(item(), app.SubagentModel().Model) }, func(m protocol.AgentModelDefinition) string { return m.ID }, func(cx *core.Scope, model func() protocol.AgentModelDefinition, _ func() int) core.Node {
								mid := core.Untracked(cx, model).ID
								return motion.MenuItem{
									TestID:   "composer-subagents-" + id + "-" + mid,
									TextFunc: func() string { return model().Label },
									Checked:  is(id, mid),
									OnSelect: choose(func() { app.SelectSubagentModel(protocol.ChildSessionModel{Provider: id, Model: mid}) }),
								}
							}),
						},
					}
				}),
				core.Show{When: func() bool { return len(thinking()) > 0 }, Then: func(cx *core.Scope) core.Node { return ui.MenuSeparator{} }},
				core.Each(thinking, func(o protocol.AgentSelectOption) string { return o.ID }, func(cx *core.Scope, item func() protocol.AgentSelectOption, _ func() int) core.Node {
					id := core.Untracked(cx, item).ID
					return motion.MenuItem{
						TestID:   "composer-subagents-thinking-" + id,
						TextFunc: func() string { return item().Label },
						Checked:  func() bool { return app.SubagentModel().ThinkingOption == id },
						OnSelect: choose(func() {
							m := app.DaemonConfig.GetUntracked().ChildSessionModel
							m.ThinkingOption = id
							app.SelectSubagentModel(m)
						}),
					}
				}),
			},
		}
	}}
}

// composerSelectControl is the submenu of a provider option with choices, named by its current choice.
func composerSelectControl(cx *core.Scope, app *state.AppState, item func() protocol.AgentOptionControl) core.Node {
	open := app.Chat.ConfigOpen
	current := func() string {
		c := item()
		if v, ok := app.ComposerOptions.Get()[c.Key].(string); ok && v != "" {
			return v
		}
		if d, ok := c.DefaultValue.(string); ok {
			return d
		}
		return ""
	}
	// A memo, like the config menu's submenus: rebuilding the submenu on an equal provider snapshot would close it.
	type face struct{ key, text, icon string }
	trigger := core.NewMemo(cx, func() face {
		c := item()
		text := c.Label
		cur := current()
		for _, ch := range c.Choices {
			if ch.Value == cur {
				text = fmt.Sprintf("%s: %s", c.Label, ch.Label)
			}
		}
		return face{key: c.Key, text: text, icon: c.Icon}
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		f := trigger.Get()
		return motion.Submenu{
			TestID: "composer-option-" + f.key,
			Text:   f.text,
			Icon:   controlIcon(f.icon),
			Back:   locales.ShellBack(cx),
			Children: []core.Node{
				core.Each(func() []protocol.AgentOptionChoice { return item().Choices }, func(ch protocol.AgentOptionChoice) string { return ch.Value },
					func(cx *core.Scope, choice func() protocol.AgentOptionChoice, _ func() int) core.Node {
						return motion.MenuItem{
							TestID:   "composer-option-" + item().Key + "-" + choice().Value,
							TextFunc: func() string { return choice().Label },
							Checked:  func() bool { return current() == choice().Value },
							OnSelect: func() {
								open.Set(false)
								if d, ok := item().DefaultValue.(string); ok && d == choice().Value {
									app.SetComposerOption(item().Key, nil)
									return
								}
								app.SetComposerOption(item().Key, choice().Value)
							},
						}
					}),
			},
		}
	})
}

// controlIcon maps a provider control's icon name (Paseo uses lucide names) to an icon.
func controlIcon(name string) func() *core.SVG {
	switch name {
	case "zap":
		return lucide.Zap
	case "workflow", "Workflow":
		return lucide.Workflow
	case "list-todo":
		return lucide.ListTodo
	default:
		return lucide.SlidersHorizontal
	}
}

// allowedMenu lists what the user allowed for the rest of the session on show; picking an entry takes it back. It is absent while nothing is allowed.
func allowedMenu(cx *core.Scope, app *state.AppState, choose func(func()) func()) core.Node {
	colors := ui.ColorsOf(cx)
	rules := func() []protocol.PermissionRule {
		if ag := app.SelectedSession(); ag != nil {
			return ag.PermissionRules
		}
		return nil
	}
	name := func(cx *core.Scope, r protocol.PermissionRule) string {
		if r.Command == "" {
			return locales.PermissionRuleAny(cx, r.Tool)
		}
		return strings.Join(strings.Fields(r.Command), " ")
	}
	// The name is a memo for the same reason as those of the submenus above.
	text := core.NewMemo(cx, func() string {
		var names []string
		for _, r := range rules() {
			names = append(names, name(cx, r))
		}
		return strings.Join(names, ", ")
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		if text.Get() == "" {
			return core.Group{}
		}
		return motion.Submenu{
			TestID: "composer-allowed",
			Text:   locales.ComposerAllowed(cx, clipLabel(text.Get(), 40)),
			Icon:   lucide.ShieldCheck,
			Back:   locales.ShellBack(cx),
			Children: []core.Node{
				core.Each(rules, func(r protocol.PermissionRule) string { return r.ID },
					func(cx *core.Scope, item func() protocol.PermissionRule, _ func() int) core.Node {
						return motion.MenuItem{
							TestID:   "composer-allowed-" + item().ID,
							TextFunc: func() string { return clipLabel(name(cx, item()), 60) },
							Trailing: core.Text{ContentFunc: func() string { return locales.ComposerAllowedRevoke(cx) }, MaxLines: 1, Style: core.Style{FontSize: 11.5, Margin: core.Edges{Left: 16}}, StyleFunc: theme.Colored(colors.Muted)},
							OnSelect: choose(func() { app.RemovePermissionRule(app.SelectedSessionID.GetUntracked(), item().ID) }),
						}
					}),
			},
		}
	})
}

// clipLabel shortens a command or name of any length to n characters for a button or menu row.
func clipLabel(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
