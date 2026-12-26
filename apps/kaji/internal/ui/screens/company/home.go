package company

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// homeMaxSessions is the largest ×N the dispatch bar offers: more than one session runs the task in an arena of that many lanes.
const homeMaxSessions = 4

// HomeConfigPicker is homeConfigMenu behind the face its layout draws from the session's mark, name and model.
func HomeConfigPicker(cx *core.Scope, app *state.AppState, face func(icon func() *core.SVG, session, model func() string) core.Node) core.Node {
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
					return NonEmptyStr(m.Label, m.ID)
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
				name = NonEmptyStr(p.Label, p.Provider)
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
					TextFunc: func() string { return NonEmptyStr(item().Label, item().Provider) },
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
						Text:     NonEmptyStr(f.Model.Label, id),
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
						Text:     NonEmptyStr(m.Label, id),
						Checked:  func() bool { return h.Config.Get().Model == id },
						OnSelect: func() { h.SetModel(id) },
					})
				}
				for _, m := range p.Modes {
					id := m.ID
					modes = append(modes, motion.MenuItem{
						TestID:   "home-mode-" + id,
						Text:     NonEmptyStr(m.Label, id),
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

// HomeCountPicker is homeCountMenu behind face.
func HomeCountPicker(cx *core.Scope, app *state.AppState, face core.Node) core.Node {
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
