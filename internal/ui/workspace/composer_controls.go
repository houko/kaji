package workspace

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// composerProviderControls builds the composer's provider, model, mode and thinking pickers and the provider's own option controls (Paseo composer/agent-controls), all driven by the provider snapshot.
func composerProviderControls(cx *core.Scope, app *state.AppState, chip func(testID string, icon func() *core.SVG, text func() string) core.Node) []core.Node {
	colors := ui.ColorsOf(cx)
	provOpen := core.NewSignal(cx, false)
	modelOpen := core.NewSignal(cx, false)
	modeOpen := core.NewSignal(cx, false)
	thinkOpen := core.NewSignal(cx, false)

	provider := func() *protocol.ProviderSnapshotEntry { return app.ComposerProviderEntry() }
	model := func() *protocol.AgentModelDefinition { return app.ComposerModelEntry() }

	providerLabel := func() string {
		if p := provider(); p != nil {
			if p.Label != "" {
				return p.Label
			}
			return p.Provider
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
	modes := func() []protocol.AgentMode {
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
		return cur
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

	return []core.Node{
		ui.Menu{
			Open:         provOpen.Get,
			OnOpenChange: func(open bool, _ base.Reason) { provOpen.Set(open) },
			Face: chip("composer-provider", func() *core.SVG {
				if p := provider(); p != nil {
					return theme.ProviderIconSVG(p.Provider, p.Extends, cx.Dark())
				}
				return theme.ProviderIconSVG(app.ComposerProvider.Get(), "", cx.Dark())
			}, providerLabel),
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
						return ui.MenuItem{
							TestID: "composer-provider-" + item().Provider,
							Icon:   theme.ProviderIcon(cx, item().Provider, item().Extends),
							TextFunc: func() string {
								if l := item().Label; l != "" {
									return l
								}
								return item().Provider
							},
							Checked: func() bool { return app.ComposerProvider.Get() == item().Provider },
							Disabled: func() bool {
								return item().Status == protocol.ProviderStatusUnavailable && item().Provider != app.ComposerProvider.Get()
							},
							OnSelect: func() {
								provOpen.Set(false)
								app.SelectComposerProvider(item().Provider)
							},
						}
					}),
			},
		},

		ui.Menu{
			Open:         modelOpen.Get,
			OnOpenChange: func(open bool, _ base.Reason) { modelOpen.Set(open) },
			Face:         chip("composer-model", lucide.Sparkles, modelLabel),
			Children: []core.Node{
				core.Each(func() []protocol.AgentModelDefinition {
					p := provider()
					if p == nil {
						return nil
					}
					return state.VisibleModels(*p, app.ComposerModel.Get())
				}, func(m protocol.AgentModelDefinition) string { return m.ID },
					func(cx *core.Scope, item func() protocol.AgentModelDefinition, _ func() int) core.Node {
						return ui.MenuItem{
							TextFunc: func() string { return item().Label },
							Checked: func() bool {
								m := model()
								return m != nil && m.ID == item().ID
							},
							OnSelect: func() {
								modelOpen.Set(false)
								app.SelectComposerModel(item().ID)
							},
						}
					}),
				ui.MenuItem{
					Text: locales.ModelBrowserTitle(cx) + "…",
					OnSelect: func() {
						modelOpen.Set(false)
						app.ModelBrowserOpen.Set(true)
					},
				},
			},
		},

		core.Show{
			When: func() bool { return len(modes()) > 0 },
			Then: func(cx *core.Scope) core.Node {
				return ui.Menu{
					Open:         modeOpen.Get,
					OnOpenChange: func(open bool, _ base.Reason) { modeOpen.Set(open) },
					Face:         chip("composer-mode", lucide.Shield, modeLabel),
					Children: []core.Node{
						core.Each(modes, func(m protocol.AgentMode) string { return m.ID },
							func(cx *core.Scope, item func() protocol.AgentMode, _ func() int) core.Node {
								return ui.MenuItem{
									TestID:   "composer-mode-" + item().ID,
									TextFunc: func() string { return item().Label },
									Trailing: core.Text{ContentFunc: func() string { return modeDescription(cx, item()) }, MaxLines: 1, Style: core.Style{FontSize: 11.5, Margin: core.Edges{Left: 16}}, StyleFunc: ui.Colored(colors.Muted)},
									Checked:  func() bool { return app.ComposerMode.Get() == item().ID },
									OnSelect: func() {
										modeOpen.Set(false)
										app.SelectComposerMode(item().ID)
									},
								}
							}),
					},
				}
			},
		},

		core.Show{
			When: func() bool { return len(thinking()) > 0 },
			Then: func(cx *core.Scope) core.Node {
				return ui.Menu{
					Open:         thinkOpen.Get,
					OnOpenChange: func(open bool, _ base.Reason) { thinkOpen.Set(open) },
					Face:         chip("composer-thinking", lucide.Brain, thinkLabel),
					Children: []core.Node{
						core.Each(thinking, func(o protocol.AgentSelectOption) string { return o.ID },
							func(cx *core.Scope, item func() protocol.AgentSelectOption, _ func() int) core.Node {
								return ui.MenuItem{
									TestID:   "composer-thinking-" + item().ID,
									TextFunc: func() string { return item().Label },
									Checked:  func() bool { return app.ComposerThinking.Get() == item().ID },
									OnSelect: func() {
										thinkOpen.Set(false)
										app.SelectComposerThinking(item().ID)
									},
								}
							}),
					},
				}
			},
		},

		core.Each(controls, func(c protocol.AgentOptionControl) string { return c.Type + ":" + c.Key },
			func(cx *core.Scope, item func() protocol.AgentOptionControl, _ func() int) core.Node {
				c := item()
				if c.Type == "select" {
					return composerSelectControl(cx, app, item, chip)
				}
				on := func() bool {
					v, _ := app.ComposerOptions.Get()[item().Key].(bool)
					return v
				}
				return ui.Press{
					TestID:   "composer-option-" + c.Key,
					Label:    c.Label,
					Selected: on,
					Tooltip:  ui.Textf(func() string { return item().Description }, 12, ui.Regular, colors.Text),
					OnPress: func() {
						if on() {
							app.SetComposerOption(item().Key, nil)
						} else {
							app.SetComposerOption(item().Key, true)
						}
					},
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(4, 7), CornerRadius: 6},
					StyleFunc: func() core.Style {
						if on() {
							return core.Style{Background: colors.Hover()}
						}
						return core.Style{}
					},
					Children: []core.Node{
						ui.Icon(controlIcon(c.Icon), 13, func() core.Color {
							if on() {
								return colors.Accent()
							}
							return colors.Muted()
						}),
						core.Text{
							ContentFunc: func() string { return item().Label },
							MaxLines:    1,
							Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
							StyleFunc: func() core.Style {
								if on() {
									return core.Style{Color: colors.Accent()}
								}
								return core.Style{Color: colors.Text()}
							},
						},
					},
				}
			}),
	}
}

func composerSelectControl(cx *core.Scope, app *state.AppState, item func() protocol.AgentOptionControl, chip func(testID string, icon func() *core.SVG, text func() string) core.Node) core.Node {
	open := core.NewSignal(cx, false)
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
	label := func() string {
		c := item()
		cur := current()
		for _, ch := range c.Choices {
			if ch.Value == cur {
				return fmt.Sprintf("%s: %s", c.Label, ch.Label)
			}
		}
		return c.Label
	}
	return ui.Menu{
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Face:         chip("composer-option-"+item().Key, controlIcon(item().Icon), label),
		Children: []core.Node{
			core.Each(func() []protocol.AgentOptionChoice { return item().Choices }, func(ch protocol.AgentOptionChoice) string { return ch.Value },
				func(cx *core.Scope, choice func() protocol.AgentOptionChoice, _ func() int) core.Node {
					return ui.MenuItem{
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
