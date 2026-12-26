package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	prefsui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/preferences"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	metadataModeAutomatic = "automatic"
	metadataModeManual    = "manual"
	// metadataModelSep joins provider and model ids into one Select value; neither id contains it.
	metadataModelSep = "\x00"
)

// settingsMetadataGeneration edits sessions' metadata generation config the way Paseo's Settings → Host → Workspaces page does: Automatic clears the provider list, choosing a model in Manual replaces only the first entry and keeps the rest of a hand-written fallback list.
func settingsMetadataGeneration(cx *core.Scope, app *state.AppState) core.Node {
	// The user chose Manual and may not have picked a model yet, so the host still has none.
	manual := core.NewSignal(cx, false)
	onHostChange(cx, app, func() { manual.Set(false) })
	mode := func() string {
		if manual.Get() || len(app.DaemonConfig.Get().MetadataGeneration.Providers) > 0 {
			return metadataModeManual
		}
		return metadataModeAutomatic
	}
	instructions := newHostField(cx, app, func() string { return app.DaemonConfig.Get().MetadataGeneration.Instructions })

	save := func(edit func(*protocol.MetadataGenerationConfig), after func()) {
		if app.Client() == nil {
			return
		}
		app.UpdateDaemonConfigLabeled(locales.MetadataSaveError(cx), func(cfg *protocol.DaemonConfig) { edit(&cfg.MetadataGeneration) }, func(protocol.DaemonConfig) {
			if after != nil {
				after()
			}
			app.RefreshAll()
		})
	}

	selectedModel := func() string {
		list := app.DaemonConfig.Get().MetadataGeneration.Providers
		if len(list) == 0 {
			return ""
		}
		return list[0].Provider + metadataModelSep + list[0].Model
	}

	return motion.FormSection{
		TestID:     "settings-metadata-generation",
		TitleFunc:  func() string { return locales.MetadataTitle(cx) },
		FooterFunc: func() string { return locales.MetadataDescription(cx) },
		Children: []core.Node{
			settingItem(cx, app, "metadata.selection", motion.FormRow{
				TitleFunc: func() string { return locales.MetadataSelection(cx) },
				DetailFunc: func() string {
					if mode() == metadataModeManual {
						return locales.MetadataManualHint(cx)
					}
					return locales.MetadataAutomaticHint(cx)
				},
				Control: motion.Select[string]{
					TestID:    "settings-metadata-mode",
					LabelFunc: func() string { return locales.MetadataSelection(cx) },
					Value:     mode,
					OnChange: func(v string) {
						manual.Set(v == metadataModeManual)
						if v == metadataModeAutomatic && len(app.DaemonConfig.GetUntracked().MetadataGeneration.Providers) > 0 {
							save(func(c *protocol.MetadataGenerationConfig) { c.Providers = nil }, nil)
						}
					},
					OptionsFunc: func() []ui.Option[string] {
						return []ui.Option[string]{
							{Value: metadataModeAutomatic, Label: locales.MetadataAutomatic(cx)},
							{Value: metadataModeManual, Label: locales.MetadataManual(cx)},
						}
					},
				},
			}),
			motion.Reveal{
				When: func() bool { return mode() == metadataModeManual },
				Then: func(cx *core.Scope) core.Node {
					return settingItem(cx, app, "metadata.model", motion.FormRow{
						TitleFunc:  func() string { return locales.MetadataModel(cx) },
						DetailFunc: func() string { return locales.MetadataModelHint(cx) },
						Control: motion.Select[string]{
							TestID:          "settings-metadata-model",
							LabelFunc:       func() string { return locales.MetadataModel(cx) },
							PlaceholderFunc: func() string { return locales.MetadataModelPlaceholder(cx) },
							Value:           selectedModel,
							OptionsFunc:     func() []ui.Option[string] { return readyModelOptions(app) },
							OnChange: func(v string) {
								provider, model, ok := strings.Cut(v, metadataModelSep)
								if !ok {
									return
								}
								save(func(c *protocol.MetadataGenerationConfig) {
									first := protocol.MetadataGenerationProvider{Provider: provider, Model: model}
									if len(c.Providers) == 0 {
										c.Providers = []protocol.MetadataGenerationProvider{first}
										return
									}
									next := append([]protocol.MetadataGenerationProvider(nil), c.Providers...)
									next[0] = first
									c.Providers = next
								}, func() { manual.Set(false) })
							},
						},
					})
				},
			},
			settingItem(cx, app, "metadata.recaps", motion.FormRow{
				TitleFunc:  func() string { return locales.MetadataRecaps(cx) },
				DetailFunc: func() string { return locales.MetadataRecapsHint(cx) },
				Control: motion.Switch{
					TestID:    "settings-metadata-recaps",
					LabelFunc: func() string { return locales.MetadataRecaps(cx) },
					Checked:   func() bool { return !app.DaemonConfig.Get().MetadataGeneration.SkipRecaps },
					OnChange: func(on bool) {
						save(func(c *protocol.MetadataGenerationConfig) { c.SkipRecaps = !on }, nil)
					},
				},
			}),
			core.Show{When: app.SuggestedReplies.Available, Then: func(cx *core.Scope) core.Node {
				return settingItem(cx, app, "metadata.suggest-replies", motion.FormRow{
					TitleFunc:  func() string { return locales.MetadataSuggestReplies(cx) },
					DetailFunc: func() string { return locales.MetadataSuggestRepliesHint(cx) },
					Control: motion.Switch{
						TestID:    "settings-metadata-suggest-replies",
						LabelFunc: func() string { return locales.MetadataSuggestReplies(cx) },
						Checked:   func() bool { return app.DaemonConfig.Get().MetadataGeneration.SuggestReplies },
						OnChange: func(on bool) {
							save(func(c *protocol.MetadataGenerationConfig) { c.SuggestReplies = on }, nil)
						},
					},
				})
			}},
			settingItem(cx, app, "metadata.titles-follow", motion.FormRow{
				TitleFunc:  func() string { return locales.MetadataTitlesFollow(cx) },
				DetailFunc: func() string { return locales.MetadataTitlesFollowHint(cx) },
				Control: motion.Switch{
					TestID:    "settings-metadata-titles-follow",
					LabelFunc: func() string { return locales.MetadataTitlesFollow(cx) },
					Checked:   func() bool { return app.DaemonConfig.Get().MetadataGeneration.TitlesFollow },
					OnChange: func(on bool) {
						save(func(c *protocol.MetadataGenerationConfig) { c.TitlesFollow = on }, nil)
					},
				},
			}),
			settingItem(cx, app, "metadata.instructions", core.View{
				Style: core.Style{Gap: 8, Padding: core.Symmetric(10, 12)},
				Children: []core.Node{
					theme.Textf(func() string { return locales.MetadataInstructions(cx) }, 13, ui.Medium, ui.ColorsOf(cx).Text),
					prefsui.SettingsPlain(cx, theme.Textf(func() string { return locales.MetadataInstructionsHint(cx) }, 12, ui.Regular, ui.ColorsOf(cx).Muted)),
					motion.Input{
						TestID:          "settings-metadata-instructions",
						Value:           instructions.Get,
						OnChange:        instructions.Set,
						Multiline:       true,
						PlaceholderFunc: func() string { return locales.MetadataInstructionsPlaceholder(cx) },
						LabelFunc:       func() string { return locales.MetadataInstructions(cx) },
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
						Children: []core.Node{
							motion.Action{
								TestID:   "settings-metadata-instructions-save",
								TextFunc: func() string { return locales.ActionSave(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								Disabled: func() bool { _, changed := instructions.Edit(); return !changed },
								OnPress: func() {
									text, _ := instructions.Edit()
									save(func(c *protocol.MetadataGenerationConfig) { c.Instructions = text }, func() { instructions.Saved(text) })
								},
							},
						},
					},
				},
			}),
		},
	}
}

// readyModelOptions lists every model of the ready providers as "provider<sep>model" options, for settings that pick a model for one-shot structured generations.
func readyModelOptions(app *state.AppState) []ui.Option[string] {
	var out []ui.Option[string]
	for _, p := range app.Providers.Get() {
		// The scripted demo agent cannot follow a JSON schema; the daemon never uses it for structured generations.
		if p.Provider == "demo" || p.Status != protocol.ProviderStatusReady {
			continue
		}
		label := p.Label
		if label == "" {
			label = p.Provider
		}
		for _, m := range p.Models {
			name := m.Label
			if name == "" {
				name = m.ID
			}
			out = append(out, ui.Option[string]{Value: p.Provider + metadataModelSep + m.ID, Label: label + " · " + name, Leading: theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 14}})
		}
	}
	return out
}
