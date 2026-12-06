package screens

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

// settingsAutoReview picks the model that reviews tool requests of agents in auto permission mode. Inheriting clears the auto_review provider list, so the daemon follows the metadata generation selection.
func settingsAutoReview(cx *core.Scope, app *state.AppState) core.Node {
	save := func(providers []protocol.MetadataGenerationProvider) {
		cl := app.Client()
		if cl == nil {
			return
		}
		cfg := app.DaemonConfig.GetUntracked()
		cfg.AutoReview.Providers = providers
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			saved, err := cl.SetDaemonConfig(ctx, cfg)
			app.Scope.Post(func() {
				if err != nil {
					app.NotifyError(locales.AutoReviewSaveError(cx) + ": " + err.Error())
					return
				}
				app.DaemonConfig.Set(saved)
			})
		}()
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

	return ui.FormSection{
		TestID:     "settings-auto-review",
		TitleFunc:  func() string { return locales.AutoReviewTitle(cx) },
		FooterFunc: func() string { return locales.AutoReviewDescription(cx) },
		Children: []core.Node{
			settingItem(cx, app, "auto-review.model", ui.FormRow{
				TitleFunc:  func() string { return locales.AutoReviewModel(cx) },
				DetailFunc: func() string { return locales.AutoReviewModelHint(cx) },
				Control: ui.Select[string]{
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
