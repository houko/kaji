package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsAutoReview picks the model that reviews tool requests of sessions in auto permission mode. Inheriting clears the auto_review provider list, so the daemon follows the metadata generation selection.
func settingsAutoReview(cx *core.Scope, app *state.AppState) core.Node {
	save := func(providers []protocol.MetadataGenerationProvider) {
		if app.Client() == nil {
			return
		}
		app.UpdateDaemonConfigLabeled(locales.AutoReviewSaveError(cx), func(cfg *protocol.DaemonConfig) { cfg.AutoReview.Providers = providers }, nil)
	}

	options := func() []ui.Option[string] {
		return append([]ui.Option[string]{{Value: "", Label: locales.AutoReviewModelInherit(cx)}}, readyModelOptions(app)...)
	}

	selected := func() string {
		list := app.DaemonConfig.Get().AutoReview.Providers
		if len(list) == 0 {
			return ""
		}
		return list[0].Provider + metadataModelSep + list[0].Model
	}

	return motion.FormSection{
		TestID:     "settings-auto-review",
		TitleFunc:  func() string { return locales.AutoReviewTitle(cx) },
		FooterFunc: func() string { return locales.AutoReviewDescription(cx) },
		Children: []core.Node{
			settingItem(cx, app, "auto-review.model", motion.FormRow{
				TitleFunc:  func() string { return locales.AutoReviewModel(cx) },
				DetailFunc: func() string { return locales.AutoReviewModelHint(cx) },
				Control: motion.Select[string]{
					TestID:      "settings-auto-review-model",
					LabelFunc:   func() string { return locales.AutoReviewModel(cx) },
					Value:       selected,
					OptionsFunc: options,
					OnChange: func(v string) {
						if strings.TrimSpace(v) == "" {
							save(nil)
							return
						}
						provider, model, ok := strings.Cut(v, metadataModelSep)
						if !ok {
							return
						}
						save([]protocol.MetadataGenerationProvider{{Provider: provider, Model: model}})
					},
				},
			}),
		},
	}
}
