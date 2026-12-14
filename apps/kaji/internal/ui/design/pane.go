package design

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/design"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/locales"
)

var fill = core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}

func Pane(cx *core.Scope, app *state.AppState) core.Node {
	cwd := core.NewMemo(cx, func() string {
		if w := app.SelectedWorkspace(); w != nil {
			return w.Cwd
		}
		return ""
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		d := app.DesignDraft()
		dir := cwd.Get()
		if dir == "" {
			return core.Group(nil)
		}
		g := observe(cx, app, d, dir)
		return core.View{TestID: "design-pane", Style: fill, Children: []core.Node{
			toolbar(cx, app, d, g),
			core.Show{When: func() bool { return g.problem.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return ui.Textf(g.problem.Get, 12, ui.Medium, ui.ColorsOf(cx).Muted)
			}},
			core.Show{When: func() bool { return d.Pending.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, Gap: 6, Padding: core.Symmetric(4, 12), AlignItems: core.AlignCenter},
					Children: []core.Node{
						ui.Textf(func() string { return locales.DesignWaiting(cx) }, 12, ui.Medium, ui.ColorsOf(cx).Muted),
						core.Text{TestID: "design-target", ContentFunc: d.Pending.Get, MaxLines: 1, Style: core.Style{FontSize: 11, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
						ui.IconButton{TestID: "design-dismiss", Size: 24, Icon: lucide.X, LabelFunc: func() string { return locales.ActionCancel(cx) }, OnPress: func() {
							d.Pending.Set("")
							if d.Text.GetUntracked() == "" {
								d.Text.Set(d.LastBrief)
							}
						}},
					}}
			}},
			core.Dynamic(func(cx *core.Scope) core.Node {
				if source := d.Source.Get(); source != "" {
					return preview(cx, app, d, g, source)
				}
				return start(cx, app, d)
			}),
		}}
	})
}

func toolbar(cx *core.Scope, app *state.AppState, d *state.DesignDraft, g gallery) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(6, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
		Children: []core.Node{
			ui.Select[string]{TestID: "design-gallery", LabelFunc: func() string { return locales.DesignGallery(cx) }, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)},
				Value: d.Source.Get, OptionsFunc: func() []ui.Option[string] {
					opts := []ui.Option[string]{{Label: locales.DesignNew(cx), Value: "", TestID: "design-new"}}
					for _, p := range g.paths.Get() {
						opts = append(opts, ui.Option[string]{Label: p, Value: p, TestID: "design-file-" + p})
					}
					return opts
				},
				OnChange: func(v string) {
					d.ChangeSource(v)
				}},
			ui.IconButton{TestID: "design-refresh", Icon: lucide.RefreshCw, Size: 28, LabelFunc: func() string { return locales.DesignReload(cx) }, OnPress: g.refresh},
			core.Show{When: func() bool { return d.Source.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return ui.IconButton{TestID: "design-source", Icon: lucide.FileCode, Size: 28, LabelFunc: func() string { return locales.DesignSource(cx) }, OnPress: func() { app.OpenFile(d.Source.GetUntracked()) }}
			}},
		}}
}

func start(cx *core.Scope, app *state.AppState, d *state.DesignDraft) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Scroll{Style: fill, Children: []core.Node{
		core.View{Style: core.Style{Padding: core.Symmetric(32, 16), Gap: 18, MaxWidth: core.Pt(640), Width: core.Pct(100), AlignSelf: core.AlignCenter},
			Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 9}, Children: []core.Node{
					ui.Icon(lucide.PencilRuler, 20, colors.Accent),
					ui.Textf(func() string { return locales.DesignNew(cx) }, 20, ui.Semibold, colors.Text),
				}},
				ui.Textf(func() string { return locales.DesignOpen(cx) }, 13, ui.Medium, colors.Muted),
				core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
					swatch(cx, d, "", 0xf0f4fa, 0x95afca, 0x526c91),
					swatch(cx, d, "Minimal", 0xf4f4f1, 0x0c0c09, 0x312c85),
					swatch(cx, d, "Bento", 0xfff5e6, 0xfad4c0, 0x80a1c1),
					swatch(cx, d, "Neon", 0xffffff, 0xbbf351, 0x00bcff),
				}},
				compose(cx, app, d, "", func() bool { return true }),
			}},
	}}
}

func swatch(cx *core.Scope, d *state.DesignDraft, name string, paper, primary, accent uint32) core.Node {
	colors := ui.ColorsOf(cx)
	block := func(c uint32, grow float32) core.Node {
		return core.View{Style: core.Style{CornerRadius: 5, Background: core.RGB(c), FlexGrow: grow}}
	}
	label := func() string {
		if name == "" {
			return locales.DesignProject(cx)
		}
		return name
	}
	return base.Button{TestID: "design-style-" + name, LabelFunc: label,
		OnPress: func(core.PressEvent) { d.Style.Set(name) },
		Style:   core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Padding: core.All(5), Gap: 6, CornerRadius: 10, BorderWidth: 2},
		StyleFunc: func() core.Style {
			border := colors.Line()
			if d.Style.Get() == name {
				border = colors.Accent()
			}
			return core.Style{BorderColor: border, Color: colors.Text()}
		},
		Children: []core.Node{
			core.View{Style: core.Style{Background: core.RGB(paper), Height: core.Pt(74), CornerRadius: 6, Padding: core.All(8), Direction: core.Row, Gap: 5},
				Children: []core.Node{block(primary, 2), core.View{Style: core.Style{FlexGrow: 1, Gap: 5}, Children: []core.Node{block(accent, 1), block(0x111827, 1)}}}},
			core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Medium, AlignSelf: core.AlignCenter}},
		}}
}

func compose(cx *core.Scope, app *state.AppState, d *state.DesignDraft, source string, ready func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Gap: 8, FlexShrink: core.NoShrink}, Children: []core.Node{
		ui.Input{TestID: "design-brief", Value: d.Text.Get, OnChange: d.Text.Set, Multiline: true, LabelFunc: func() string { return locales.PaneDesign(cx) },
			PlaceholderFunc: func() string {
				if source != "" {
					return locales.DesignChanges(cx)
				}
				return locales.DesignBrief(cx)
			}},
		core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter}, Children: []core.Node{
			formatOrStyle(cx, d, source),
			ui.Button{TestID: "design-submit", Icon: lucide.Sparkles,
				TextFunc: func() string {
					if source != "" {
						return locales.DesignRevise(cx)
					}
					return locales.DesignCreate(cx)
				},
				Disabled: func() bool { return !ready() || strings.TrimSpace(d.Text.Get()) == "" || d.Pending.Get() != "" }, OnPress: func() {
					req := design.Brief{Text: d.Text.GetUntracked(), Kind: d.Kind.GetUntracked(), Style: d.Style.GetUntracked(), Source: source, Element: d.Element.GetUntracked()}.Generate()
					app.SendDesignPrompt(req.Prompt)
					d.Pending.Set(req.Path)
					d.LastBrief = d.Text.GetUntracked()
					d.Text.Set("")
				}},
		}},
		ui.Textf(func() string {
			provider := app.ComposerProvider.Get()
			if model := app.ComposerModel.Get(); model != "" {
				return provider + " · " + model
			}
			return provider
		}, 11, ui.Regular, colors.Muted),
	}}
}

func formatOrStyle(cx *core.Scope, d *state.DesignDraft, source string) core.Node {
	if source == "" {
		return ui.Select[string]{TestID: "design-format", Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, Value: d.Kind.Get, OnChange: d.Kind.Set, LabelFunc: func() string { return locales.DesignFormat(cx) },
			OptionsFunc: func() []ui.Option[string] {
				return []ui.Option[string]{
					{Value: design.Web, Label: locales.DesignWeb(cx), TestID: "design-web"},
					{Value: design.App, Label: locales.DesignApp(cx), TestID: "design-app"},
					{Value: design.Slides, Label: locales.DesignSlides(cx), TestID: "design-slides"},
				}
			}}
	}
	return ui.Select[string]{TestID: "design-style", LabelFunc: func() string { return locales.DesignStyle(cx) }, Value: d.Style.Get, OnChange: d.Style.Set,
		Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)},
		OptionsFunc: func() []ui.Option[string] {
			label := locales.DesignKeep(cx)
			return []ui.Option[string]{{Label: label, Value: ""}, {Label: "Minimal", Value: "Minimal"}, {Label: "Bento", Value: "Bento"}, {Label: "Neon", Value: "Neon"}}
		}}
}
