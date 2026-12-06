package screens

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

const (
	metadataModeAutomatic = "automatic"
	metadataModeManual    = "manual"
	// metadataModelSep joins provider and model ids into one Select value; neither id contains it.
	metadataModelSep = "\x00"
)

// settingsMetadataGeneration edits agents' metadata generation config the way Paseo's Settings → Host → Workspaces page does: Automatic clears the provider list, choosing a model in Manual replaces only the first entry and keeps the rest of a hand-written fallback list.
func settingsMetadataGeneration(cx *core.Scope, app *state.AppState) core.Node {
	initial := app.DaemonConfig.GetUntracked().MetadataGeneration
	mode := core.NewSignal(cx, metadataModeAutomatic)
	if len(initial.Providers) > 0 {
		mode.Set(metadataModeManual)
	}
	instructions := core.NewSignal(cx, initial.Instructions)

	save := func(edit func(*protocol.MetadataGenerationConfig)) {
		cl := app.Client()
		if cl == nil {
			return
		}
		cfg := app.DaemonConfig.GetUntracked()
		edit(&cfg.MetadataGeneration)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			saved, err := cl.SetDaemonConfig(ctx, cfg)
			app.Scope.Post(func() {
				if err != nil {
					app.NotifyError(locales.MetadataSaveError(cx) + ": " + err.Error())
					return
				}
				app.DaemonConfig.Set(saved)
			})
			app.RefreshAll()
		}()
	}

	selectedModel := func() string {
		list := app.DaemonConfig.Get().MetadataGeneration.Providers
		if len(list) == 0 {
			return ""
		}
		return list[0].Provider + metadataModelSep + list[0].Model
	}

	return ui.FormSection{
		TestID:     "settings-metadata-generation",
		TitleFunc:  func() string { return locales.MetadataTitle(cx) },
		FooterFunc: func() string { return locales.MetadataDescription(cx) },
		Children: []core.Node{
			settingItem(cx, app, "metadata.selection", ui.FormRow{
				TitleFunc: func() string { return locales.MetadataSelection(cx) },
				DetailFunc: func() string {
					if mode.Get() == metadataModeManual {
						return locales.MetadataManualHint(cx)
					}
					return locales.MetadataAutomaticHint(cx)
				},
				Control: ui.Select[string]{
					TestID:    "settings-metadata-mode",
					LabelFunc: func() string { return locales.MetadataSelection(cx) },
					Value:     mode.Get,
					OnChange: func(v string) {
						mode.Set(v)
						if v == metadataModeAutomatic && len(app.DaemonConfig.GetUntracked().MetadataGeneration.Providers) > 0 {
							save(func(c *protocol.MetadataGenerationConfig) { c.Providers = nil })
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
			core.Show{
				When: func() bool { return mode.Get() == metadataModeManual },
				Then: func(cx *core.Scope) core.Node {
					return settingItem(cx, app, "metadata.model", ui.FormRow{
						TitleFunc:  func() string { return locales.MetadataModel(cx) },
						DetailFunc: func() string { return locales.MetadataModelHint(cx) },
						Control: ui.Select[string]{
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
								})
							},
						},
					})
				},
			},
			settingItem(cx, app, "metadata.instructions", core.View{
				Style: core.Style{Gap: 8, Padding: core.Symmetric(10, 12)},
				Children: []core.Node{
					ui.Textf(func() string { return locales.MetadataInstructions(cx) }, 13, ui.Medium, ui.ColorsOf(cx).Text),
					ui.Textf(func() string { return locales.MetadataInstructionsHint(cx) }, 12, ui.Regular, ui.ColorsOf(cx).Muted),
					ui.Input{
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
							ui.Button{
								TestID:   "settings-metadata-instructions-save",
								TextFunc: func() string { return locales.ActionSave(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								Disabled: func() bool {
									return strings.TrimSpace(instructions.Get()) == strings.TrimSpace(app.DaemonConfig.Get().MetadataGeneration.Instructions)
								},
								OnPress: func() {
									text := strings.TrimSpace(instructions.GetUntracked())
									save(func(c *protocol.MetadataGenerationConfig) { c.Instructions = text })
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
