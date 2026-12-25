package design

import (
	_ "embed"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

var (
	//go:embed art/mark.svg
	mark []byte
	//go:embed art/project.svg
	project []byte
	//go:embed art/minimal.svg
	minimal []byte
	//go:embed art/bento.svg
	bento []byte
	//go:embed art/neon.svg
	neon []byte

	artwork = sync.OnceValue(func() map[string]*core.SVG {
		return map[string]*core.SVG{
			"mark":    core.MustParseSVG(mark),
			"":        core.MustParseSVG(project),
			"Minimal": core.MustParseSVG(minimal),
			"Bento":   core.MustParseSVG(bento),
			"Neon":    core.MustParseSVG(neon),
		}
	})
)

func start(cx *core.Scope, app *state.AppState, d *state.DesignDraft, g gallery) core.Node {
	colors := ui.ColorsOf(cx)
	height := core.NewSignal(cx, core.Points(0))
	compact := core.NewSignal(cx, false)
	return core.View{
		Style:    fill,
		OnLayout: func(b core.Bounds) { height.Set(b.Size.Height); compact.Set(b.Size.Width < 550) },
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Padding: core.Symmetric(6, 12), Gap: 4}, Children: []core.Node{
				agentIdentity(cx, app), core.View{Style: core.Style{FlexGrow: 1}}, galleryMenu(cx, app, d, g), refreshButton(cx, g),
			}},
			core.Scroll{Style: fill, Children: []core.Node{
				core.View{
					Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(684), AlignSelf: core.AlignCenter, Gap: 24},
					StyleFunc: func() core.Style {
						top := max(core.Points(12), (height.Get()-552)/2)
						if compact.Get() {
							top = 16
						}
						return core.Style{Padding: core.Edges{Top: top, Left: 20, Right: 20, Bottom: 28}}
					},
					Children: []core.Node{
						core.View{Style: core.Style{AlignItems: core.AlignCenter, Gap: 14}, Children: []core.Node{
							motion.Miniature("pane-design", 116, 86),
							core.Text{ContentFunc: func() string { return locales.DesignTitle(cx) }, Style: core.Style{FontWeight: ui.Semibold},
								StyleFunc: func() core.Style {
									size := core.Points(28)
									if compact.Get() {
										size = 23
									}
									return core.Style{FontSize: size, Color: colors.Text()}
								}},
						}},
						compose(cx, app, d, "", func() bool { return true }),
						core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
							theme.Textf(func() string { return locales.DesignStyle(cx) }, 13, ui.Medium, colors.Muted),
							core.Dynamic(func(cx *core.Scope) core.Node {
								row := func(keys ...string) core.Node {
									var cards []core.Node
									for _, key := range keys {
										cards = append(cards, styleCard(cx, d, key))
									}
									return core.View{Style: core.Style{Direction: core.Row, Gap: 10}, Children: cards}
								}
								if compact.Get() {
									return core.Group{row("", "Minimal"), row("Bento", "Neon")}
								}
								return row("", "Minimal", "Bento", "Neon")
							}),
						}},
					},
				},
			}},
		},
	}
}

func styleCard(cx *core.Scope, d *state.DesignDraft, key string) core.Node {
	colors := ui.ColorsOf(cx)
	label := func() string {
		if key == "" {
			return locales.DesignProject(cx)
		}
		return key
	}
	selected := func() bool { return d.Style.Get() == key }
	return motion.Button{
		TestID: "design-style-" + key, LabelFunc: label, Selected: selected,
		OnPress: func(core.PressEvent) { d.Style.Set(key) },
		Style:   core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 6},
		Children: []core.Node{
			core.View{Style: core.Style{CornerRadius: 14},
				StyleFunc: func() core.Style {
					if selected() {
						return core.Style{Padding: core.All(3), BorderWidth: 2, BorderColor: colors.Accent()}
					}
					return core.Style{Padding: core.All(5), Hover: &core.Style{Background: colors.Inset()}}
				},
				Children: []core.Node{
					core.View{Style: core.Style{CornerRadius: 9, Overflow: core.Hidden}, Children: []core.Node{
						core.SVGView{SVG: artwork()[key], Style: core.Style{Width: core.Pct(100), AspectRatio: 200.0 / 128}},
					}},
					core.Show{When: selected, Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style:     core.Style{Position: core.Absolute, Right: core.Pt(8), Top: core.Pt(8), Width: core.Pt(19), Height: core.Pt(19), CornerRadius: 10, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
							StyleFunc: func() core.Style { return core.Style{Background: colors.AccentFill()} },
							Children:  []core.Node{theme.Icon(lucide.Check, 13, colors.OnAccent)},
						}
					}},
				}},
			core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{AlignSelf: core.AlignCenter, FontWeight: ui.Medium, FontSize: 12.5},
				StyleFunc: func() core.Style {
					if selected() {
						return core.Style{Color: colors.Accent()}
					}
					return core.Style{Color: colors.Text()}
				}},
		},
	}
}
