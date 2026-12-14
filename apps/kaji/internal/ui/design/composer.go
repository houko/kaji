package design

import (
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/design"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm/kaji/apps/kaji/locales"
)

func compose(cx *core.Scope, app *state.AppState, d *state.DesignDraft, source string, ready func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	focus := core.NewSignal(cx, false)
	wide := core.NewSignal(cx, false)
	height := core.Points(76)
	if source != "" {
		height = 40
	}
	submit := func() {
		req := design.Brief{Text: d.Text.GetUntracked(), Kind: d.Kind.GetUntracked(), Style: d.Style.GetUntracked(), Source: source, Element: d.Element.GetUntracked()}.Generate()
		app.SendDesignPrompt(req.Prompt)
		d.Pending.Set(req.Path)
		d.LastBrief = d.Text.GetUntracked()
		d.Text.Set("")
	}
	return core.View{
		TestID:   "design-composer",
		OnLayout: func(b core.Bounds) { wide.Set(b.Size.Width >= 525) },
		Style: core.Style{CornerRadius: 16, BorderWidth: 1, Padding: core.All(10), Gap: 6, FlexShrink: core.NoShrink,
			Shadows: []core.BoxShadow{ui.Shadow(0, 4, 18, 0, core.RGBA(0x1b283f, 0.07)), ui.Shadow(0, 1, 3, 0, core.RGBA(0x1b283f, 0.04))}},
		StyleFunc: func() core.Style {
			border := colors.Line()
			if focus.Get() {
				border = colors.Accent()
			}
			return core.Style{Background: colors.Surface(), BorderColor: border}
		},
		Children: []core.Node{
			core.Input{
				TestID: "design-brief", Value: d.Text.Get, OnChange: d.Text.Set, Multiline: true,
				OnFocus: func() { focus.Set(true) }, OnBlur: func() { focus.Set(false) },
				LabelFunc: func() string { return locales.PaneDesign(cx) },
				PlaceholderFunc: func() string {
					if source != "" {
						return locales.DesignChanges(cx)
					}
					return locales.DesignBrief(cx)
				},
				Style: core.Style{Height: core.Pt(height), FontSize: 15, TextAlignVertical: core.TextAlignVerticalTop, Padding: core.Symmetric(5, 6)},
				StyleFunc: func() core.Style {
					return core.Style{Color: colors.Text(), PlaceholderColor: colors.Muted(), SelectionColor: colors.Now().Selection}
				},
			},
			core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter, Wrap: core.Wrap},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						if source != "" {
							return styleSelector(cx, d)
						}
						if !wide.Get() {
							return formatSelector(cx, d)
						}
						return formats(cx, d)
					}),
					core.View{Style: core.Style{FlexGrow: 1}},
					core.Show{When: func() bool { return source != "" && wide.Get() }, Then: func(cx *core.Scope) core.Node { return agentIdentity(cx, app) }},
					ui.Button{TestID: "design-submit", Icon: lucide.ArrowUp, Style: core.Style{CornerRadius: 10, Height: core.Pt(34)},
						TextFunc: func() string {
							if source != "" {
								return locales.DesignRevise(cx)
							}
							return locales.DesignCreate(cx)
						},
						Disabled: func() bool { return !ready() || strings.TrimSpace(d.Text.Get()) == "" || d.Pending.Get() != "" }, OnPress: submit},
				}},
		},
	}
}

func formats(cx *core.Scope, d *state.DesignDraft) core.Node {
	colors := ui.ColorsOf(cx)
	option := func(key string, icon func() *core.SVG, label func(*core.Scope) string) core.Node {
		active := func() bool { return d.Kind.Get() == key }
		text := func() string { return label(cx) }
		return motion.Button{
			TestID: "design-" + key, LabelFunc: text, Selected: active, OnPress: func(core.PressEvent) { d.Kind.Set(key) },
			Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter, CornerRadius: 7, Padding: core.Symmetric(7, 10)},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: colors.Surface(), Color: colors.Text(), Shadows: []core.BoxShadow{ui.Shadow(0, 1, 3, 0, core.RGBA(0, 0.12))}}
				}
				return core.Style{Color: colors.Muted()}
			},
			Children: []core.Node{ui.Icon(icon, 14, ui.Inherited), core.Text{ContentFunc: text, Style: core.Style{FontWeight: ui.Medium, FontSize: 12.5}}},
		}
	}
	return core.View{TestID: "design-format", Style: core.Style{Direction: core.Row, CornerRadius: 10, Padding: core.All(3), Gap: 2},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} },
		Children:  []core.Node{option(design.Web, lucide.PanelTop, locales.DesignWeb), option(design.App, lucide.Smartphone, locales.DesignApp), option(design.Slides, lucide.Presentation, locales.DesignSlides)},
	}
}

func formatSelector(cx *core.Scope, d *state.DesignDraft) core.Node {
	return ui.Select[string]{TestID: "design-format", Value: d.Kind.Get, OnChange: d.Kind.Set, LabelFunc: func() string { return locales.DesignFormat(cx) },
		OptionsFunc: func() []ui.Option[string] {
			return []ui.Option[string]{
				{Value: design.Web, Label: locales.DesignWeb(cx), TestID: "design-web"},
				{Value: design.App, Label: locales.DesignApp(cx), TestID: "design-app"},
				{Value: design.Slides, Label: locales.DesignSlides(cx), TestID: "design-slides"},
			}
		}}
}

func styleSelector(cx *core.Scope, d *state.DesignDraft) core.Node {
	return ui.Select[string]{TestID: "design-style", LabelFunc: func() string { return locales.DesignStyle(cx) }, Value: d.Style.Get, OnChange: d.Style.Set,
		OptionsFunc: func() []ui.Option[string] {
			return []ui.Option[string]{
				{Label: locales.DesignKeep(cx), Value: ""}, {Label: "Minimal", Value: "Minimal"}, {Label: "Bento", Value: "Bento"}, {Label: "Neon", Value: "Neon"},
			}
		}}
}

func agentIdentity(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
		ui.Icon(func() *core.SVG {
			provider := app.ComposerProvider.Get()
			return theme.ProviderIconSVG(provider, app.ProviderExtends(provider), cx.Dark())
		}, 14, colors.Muted),
		core.Text{MaxLines: 1, Style: core.Style{FontSize: 12, FontWeight: ui.Medium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
			ContentFunc: func() string {
				if model := app.ComposerModel.Get(); model != "" {
					return model
				}
				return app.ComposerProvider.Get()
			}, StyleFunc: ui.Colored(colors.Muted)},
	}}
}
