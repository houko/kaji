package screens

import (
	"maps"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsBackupModels edits the models that go on, in order, with a turn whose own model fails for good.
func settingsBackupModels(cx *core.Scope, app *state.AppState) core.Node {
	list := core.NewMemoFunc(cx, func() []protocol.BackupModel {
		if !app.ConfigKnown() {
			return nil
		}
		return app.DaemonConfig.Get().BackupModels
	}, slices.Equal).Get
	return core.Show{When: func() bool { return app.ServerInfo.Get().Features.BackupModels }, Then: func(cx *core.Scope) core.Node {
		allOptions := core.NewMemoFunc(cx, func() []ui.Option[string] {
			provs := app.Providers.Get()
			total := 0
			for i := range provs {
				p := &provs[i]
				if p.Provider == "demo" || p.Status != protocol.ProviderStatusReady || p.IsNSGoBot() {
					continue
				}
				total += len(p.Models)
			}
			if total == 0 {
				return nil
			}
			out := make([]ui.Option[string], 0, total)
			for i := range provs {
				p := &provs[i]
				// An NSGo Bot works on a computer of its own, so it cannot go on with work on this one.
				if p.Provider == "demo" || p.Status != protocol.ProviderStatusReady || p.IsNSGoBot() {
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
					out = append(out, ui.Option[string]{
						Value:   p.Provider + metadataModelSep + m.ID,
						Label:   label + " · " + name,
						Leading: theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 14},
					})
				}
			}
			return out
		}, nil)
		chosenKeys := core.NewMemoFunc(cx, func() map[string]struct{} {
			cur := list()
			if len(cur) == 0 {
				return nil
			}
			m := make(map[string]struct{}, len(cur))
			for _, b := range cur {
				m[b.Provider+metadataModelSep+b.Model] = struct{}{}
			}
			return m
		}, maps.Equal)
		availableOptions := core.NewMemoFunc(cx, func() []ui.Option[string] {
			all := allOptions.Get()
			chosen := chosenKeys.Get()
			if len(chosen) == 0 {
				return all
			}
			out := make([]ui.Option[string], 0, len(all))
			for _, o := range all {
				if _, used := chosen[o.Value]; !used {
					out = append(out, o)
				}
			}
			return out
		}, nil)
		return motion.FormSection{
			TestID:     "settings-backup-models",
			TitleFunc:  func() string { return locales.BackupModelsTitle(cx) },
			FooterFunc: func() string { return locales.BackupModelsHint(cx) },
			Children: []core.Node{
				core.Each(list, protocol.BackupModel.String, func(cx *core.Scope, item func() protocol.BackupModel, index func() int) core.Node {
					return backupModelRow(cx, app, item, index, list)
				}),
				settingItem(cx, app, "backup-models.add", motion.FormRow{
					TitleFunc: func() string { return locales.BackupModelsAdd(cx) },
					Control: motion.Select[string]{
						TestID:          "settings-backup-models-add",
						LabelFunc:       func() string { return locales.BackupModelsAdd(cx) },
						PlaceholderFunc: func() string { return locales.MetadataModelPlaceholder(cx) },
						Value:           func() string { return "" },
						Disabled:        func() bool { return len(list()) >= protocol.MaxBackupModels },
						OptionsFunc:     availableOptions.Get,
						OnChange: func(v string) {
							if b := backupModelOf(v); b.Provider != "" {
								app.SetBackupModels(append(slices.Clone(app.DaemonConfig.GetUntracked().BackupModels), b))
							}
						},
					},
				}),
			},
		}
	}}
}

func backupModelOf(option string) protocol.BackupModel {
	provider, model, _ := strings.Cut(option, metadataModelSep)
	return protocol.BackupModel{Provider: provider, Model: model}
}

func backupModelRow(cx *core.Scope, app *state.AppState, item func() protocol.BackupModel, index func() int, listFn func() []protocol.BackupModel) core.Node {
	b := core.Untracked(cx, item)
	id := b.Provider + "-" + b.Model
	name := func() string { return app.ModelTitle(b.Provider, b.Model) }
	last := func() bool { return index() == len(listFn())-1 }
	edit := func(fn func([]protocol.BackupModel, int) []protocol.BackupModel) func() {
		return func() {
			list := slices.Clone(app.DaemonConfig.GetUntracked().BackupModels)
			if i := slices.Index(list, b); i >= 0 {
				app.SetBackupModels(fn(list, i))
			}
		}
	}
	move := func(delta int) func() {
		return edit(func(list []protocol.BackupModel, i int) []protocol.BackupModel {
			if j := i + delta; j >= 0 && j < len(list) {
				list[i], list[j] = list[j], list[i]
			}
			return list
		})
	}
	return motion.FormRow{
		TestID:       "backup-model-" + id,
		TitleFunc:    name,
		LeadingWidth: 24,
		Leading:      theme.ProviderMark{Provider: b.Provider, Size: 18},
		Control: core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2}, Children: []core.Node{
			motion.IconButton{TestID: "backup-model-up-" + id, Icon: lucide.ChevronUp, Size: 24, LabelFunc: func() string { return locales.QueueUp(cx) + " · " + name() }, Disabled: func() bool { return index() == 0 }, OnPress: move(-1)},
			motion.IconButton{TestID: "backup-model-down-" + id, Icon: lucide.ChevronDown, Size: 24, LabelFunc: func() string { return locales.QueueDown(cx) + " · " + name() }, Disabled: last, OnPress: move(1)},
			motion.IconButton{TestID: "backup-model-remove-" + id, Icon: lucide.X, Size: 24, LabelFunc: func() string { return locales.ProviderRemove(cx) + " · " + name() }, OnPress: edit(func(list []protocol.BackupModel, i int) []protocol.BackupModel {
				return slices.Delete(list, i, i+1)
			})},
		}},
	}
}
