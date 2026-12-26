package design

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/design"
	"github.com/yldm-ai/kaji/apps/kaji/internal/logo"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// drawnLogo is a checked concept with the pictures the pane shows, which are the ones Export writes. They are nil when it cannot be drawn.
type drawnLogo struct {
	logo.Concept
	rounded, mac, android *core.SVG
}

// logos are the concepts of the open design. The zero value, for any other kind, has none and never shows.
type logos struct {
	concepts *core.Signal[[]drawnLogo]
	chosen   *core.Signal[string]
	read     *core.Signal[bool] // concepts are those of the file
	page     *core.Signal[bool] // the user asked for the page itself
}

func readLogos(cx *core.Scope, d *state.DesignDraft, html func() string) logos {
	l := logos{concepts: core.NewSignalFunc(cx, []drawnLogo(nil), nil), chosen: core.NewSignal(cx, ""), read: core.NewSignal(cx, false), page: core.NewSignal(cx, false)}
	if name, ok := design.ConceptOf(d.Element.GetUntracked()); ok {
		l.chosen.Set(name)
	}
	run := 0
	cx.Effect(func() {
		page := html()
		run++
		if page == "" { // a failed reload keeps what shows
			return
		}
		mine := run
		go func() {
			var drawn []drawnLogo
			for _, c := range logo.Parse(page) {
				drawn = append(drawn, draw(c.Check()))
			}
			cx.Post(func() {
				if mine == run {
					l.concepts.Set(drawn)
					l.read.Set(true)
				}
			})
		}()
	})
	return l
}

func draw(c logo.Concept) drawnLogo {
	l := drawnLogo{Concept: c}
	if !c.Drawn() {
		return l
	}
	for _, p := range []struct {
		to     **core.SVG
		source []byte
	}{{&l.rounded, c.Rounded()}, {&l.mac, c.Mac()}, {&l.android, c.AndroidRound()}} {
		svg, err := core.ParseSVG(p.source)
		if err != nil {
			return drawnLogo{Concept: c}
		}
		*p.to = svg
	}
	return l
}

// shown reports whether the icons show in the page's place. A page without any concept shows itself.
func (l logos) shown() bool {
	return l.concepts != nil && !l.page.Get() && (!l.read.Get() || len(l.concepts.Get()) > 0)
}

// missing reports whether the page of a logo design has no concept.
func (l logos) missing() bool {
	return l.concepts != nil && l.read.Get() && len(l.concepts.Get()) == 0
}

func findDrawnLogo(all []drawnLogo, chosen string) drawnLogo {
	for i := range all {
		if all[i].Name == chosen {
			return all[i]
		}
	}
	return all[0]
}

func (l logos) current() (drawnLogo, bool) {
	all := l.concepts.Get()
	if len(all) == 0 {
		return drawnLogo{}, false
	}
	return findDrawnLogo(all, l.chosen.Get()), true
}

func (l logos) exportButton(cx *core.Scope, app *state.AppState, room func() bool) core.Node {
	busy := core.NewSignal(cx, false)
	return labelled(room, motion.Action{TestID: "design-export", Size: ui.SizeSmall, Variant: ui.ButtonOutline, Icon: lucide.Download, Busy: busy.Get,
		LabelFunc: func() string { return locales.DesignLogoExport(cx) },
		Disabled: func() bool {
			c, ok := l.current()
			return busy.Get() || !ok || len(c.Ready()) == 0
		},
		OnPress: func() {
			c, ok := l.current()
			if !ok {
				return
			}
			busy.Set(true)
			go func() {
				data, err := c.Export()
				cx.Post(func() { busy.Set(false) })
				app.Scope.Post(func() {
					if err != nil {
						app.NotifyError(locales.ExplorerSaveFailed(app.Scope, c.FileName(), err.Error()))
						return
					}
					app.SaveHere(c.FileName(), data)
				})
			}()
		}})
}

func (l logos) pageButton(cx *core.Scope) core.Node {
	return motion.IconButton{TestID: "design-page", Size: 28, Disabled: l.missing,
		Icon: func() *core.SVG {
			if l.shown() {
				return lucide.AppWindow()
			}
			return lucide.Hexagon()
		},
		LabelFunc: func() string {
			if l.shown() {
				return locales.DesignLogoPage(cx)
			}
			return locales.DesignLogoIcons(cx)
		},
		OnPress: func() { l.page.Set(!l.page.GetUntracked()) }}
}

func (l logos) view(cx *core.Scope, d *state.DesignDraft) core.Node {
	roomy := core.NewSignal(cx, false)
	return core.View{Style: fill, OnLayout: func(b core.Bounds) { roomy.Set(b.Size.Width >= 560) }, Children: []core.Node{
		core.Scroll{TestID: "logo-view", Style: fill, Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(760), AlignSelf: core.AlignCenter, Padding: core.All(16), Gap: 16}, Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					var tiles []core.Node
					for _, c := range l.concepts.Get() {
						tiles = append(tiles, l.tile(cx, d, c, roomy.Get))
					}
					return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 12}, Children: tiles}
				}),
				core.Dynamic(func(cx *core.Scope) core.Node {
					c, ok := l.current()
					if !ok {
						return core.Group(nil)
					}
					var parts []core.Node
					if len(c.Issues) > 0 {
						parts = append(parts, issues(cx, c.Issues))
					}
					if c.rounded != nil {
						parts = append(parts, places(cx, c, roomy.Get()))
					}
					return core.Group(parts)
				}),
			}},
		}},
	}}
}

func (l logos) tile(cx *core.Scope, d *state.DesignDraft, c drawnLogo, roomy func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	selected := func() bool {
		now, _ := l.current()
		return now.Name == c.Name
	}
	picture := []core.Node{core.SVGView{SVG: c.rounded, Style: core.Style{Width: core.Pct(100), AspectRatio: 1}}}
	if c.rounded == nil {
		picture = []core.Node{core.View{Style: core.Style{Width: core.Pct(100), AspectRatio: 1, CornerRadius: 20, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Surface()} },
			Children:  []core.Node{theme.Icon(lucide.TriangleAlert, 28, colors.Danger)}}}
	}
	return motion.Button{TestID: "logo-concept-" + c.Name, Label: c.Name, Selected: selected,
		OnPress: func(core.PressEvent) {
			l.chosen.Set(c.Name)
			d.Element.Set(design.ConceptHint(c.Name))
		},
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Gap: 6},
		StyleFunc: func() core.Style {
			if roomy() {
				return core.Style{FlexBasis: core.Pt(112), MaxWidth: core.Pt(172)}
			}
			return core.Style{FlexBasis: core.Pct(40), MaxWidth: core.Pct(48)}
		},
		Children: []core.Node{
			core.View{Style: core.Style{CornerRadius: 26, BorderWidth: 2, Padding: core.All(5)},
				StyleFunc: func() core.Style {
					if selected() {
						return core.Style{BorderColor: colors.Accent()}
					}
					return core.Style{BorderColor: core.Transparent}
				},
				Children: picture},
			core.Text{Content: c.Name, MaxLines: 1, Style: core.Style{AlignSelf: core.AlignCenter, MaxWidth: core.Pct(100), FontSize: 12.5, FontWeight: ui.Medium},
				StyleFunc: func() core.Style {
					if selected() {
						return core.Style{Color: colors.Accent()}
					}
					return core.Style{Color: colors.Text()}
				}},
		}}
}

var formatNames = map[logo.Format]string{logo.MacOS: "macOS", logo.IOS: "iOS", logo.Android: "Android", logo.Windows: "Windows", logo.Web: "Web"}

func issues(cx *core.Scope, found []logo.Issue) core.Node {
	colors := ui.ColorsOf(cx)
	var rows []core.Node
	for _, issue := range found {
		icon, tint := lucide.CircleAlert, colors.Danger
		blocked := issue.Blocks()
		if len(blocked) == 0 {
			icon, tint = lucide.TriangleAlert, colors.Warn
		}
		words := []core.Node{theme.Textf(func() string { return issueText(cx, issue) }, 13, ui.Medium, colors.Text)}
		if len(blocked) > 0 {
			names := make([]string, len(blocked))
			for i, f := range blocked {
				names[i] = formatNames[f]
			}
			words = append(words, theme.Textf(func() string { return locales.LogoSkipped(cx, strings.Join(names, ", ")) }, 12, ui.Regular, colors.Muted))
		}
		rows = append(rows, core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
			core.View{Style: core.Style{Padding: core.Edges{Top: 1}}, Children: []core.Node{theme.Icon(icon, 15, tint)}},
			core.View{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2}, Children: words},
		}})
	}
	return core.View{TestID: "logo-issues", Style: core.Style{Gap: 8}, Children: rows}
}

func issueText(cx *core.Scope, i logo.Issue) string {
	switch i.Problem {
	case logo.BadCanvas:
		return locales.LogoBadCanvas(cx)
	case logo.NoBackground:
		return locales.LogoNoBackground(cx)
	case logo.NoForeground:
		return locales.LogoNoForeground(cx)
	case logo.Loose:
		return locales.LogoLoose(cx, i.Detail)
	case logo.Unsupported:
		return locales.LogoUnsupported(cx, i.Detail)
	case logo.External:
		return locales.LogoExternal(cx, i.Detail)
	case logo.SeeThrough:
		return locales.LogoSeeThrough(cx)
	case logo.Cut:
		return locales.LogoCut(cx)
	case logo.OutsideSafe:
		return locales.LogoOutsideSafe(cx)
	case logo.Faint:
		return locales.LogoFaint(cx)
	}
	return locales.LogoBroken(cx, i.Detail)
}

// places shows the logo at its small sizes and where people meet it, among neutral neighbours.
func places(cx *core.Scope, c drawnLogo, roomy bool) core.Node {
	colors := ui.ColorsOf(cx)
	picture := func(svg *core.SVG, side core.Points) core.Node {
		return core.SVGView{SVG: svg, Style: core.Style{Width: core.Pt(side), Height: core.Pt(side), FlexShrink: core.NoShrink}}
	}
	// A neighbour takes side points, of which margin on each edge stays empty.
	neighbour := func(icon func() *core.SVG, side, margin, radius core.Points) core.Node {
		return core.View{Style: core.Style{Width: core.Pt(side), Height: core.Pt(side), Padding: core.All(margin), FlexShrink: core.NoShrink}, Children: []core.Node{
			core.View{Style: core.Style{FlexGrow: 1, CornerRadius: radius, BorderCurve: core.BorderCurveContinuous, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} },
				Children:  []core.Node{theme.Icon(icon, (side-2*margin)*0.5, colors.Muted)}},
		}}
	}
	place := func(id string, label func() string, content ...core.Node) core.Node {
		return core.View{TestID: "logo-place-" + id, Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 6}, Children: []core.Node{
			core.View{Style: core.Style{Height: core.Pt(124), CornerRadius: 14, Overflow: core.Hidden, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
				StyleFunc: func() core.Style { return core.Style{Background: colors.Surface()} }, Children: content},
			core.View{Style: core.Style{AlignSelf: core.AlignCenter}, Children: []core.Node{theme.Textf(label, 12, ui.Medium, colors.Muted)}},
		}}
	}
	words := func(s string) func() string { return func() string { return s } }

	var samples []core.Node
	for _, side := range []core.Points{64, 32, 16} {
		samples = append(samples, picture(c.rounded, side))
	}
	sizes := place("sizes", words("64 · 32 · 16 px"), core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 24}, Children: samples})

	const dock = 50
	macMargin := core.Points(dock) * 100 / 1024
	dockIcon := func(icon func() *core.SVG) core.Node { return neighbour(icon, dock, macMargin, 9) }
	inDock := place("dock", func() string { return locales.LogoDock(cx) }, core.View{
		Style:     core.Style{Direction: core.Row, CornerRadius: 18, BorderCurve: core.BorderCurveContinuous, Padding: core.All(5), BorderWidth: 1},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
		Children:  []core.Node{dockIcon(lucide.Folder), dockIcon(lucide.Globe), picture(c.mac, dock), dockIcon(lucide.Mail)}})

	taskIcon := func(icon func() *core.SVG) core.Node { return neighbour(icon, 24, 0, 5) }
	inTaskbar := place("taskbar", func() string { return locales.LogoTaskbar(cx) }, core.View{Style: core.Style{FlexGrow: 1}}, core.View{
		Style: core.Style{Direction: core.Row, AlignSelf: core.AlignStretch, JustifyContent: core.JustifyCenter, Gap: 14, Padding: core.All(10), Borders: core.Edges{Top: 1}},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
		},
		Children: []core.Node{taskIcon(lucide.LayoutGrid), taskIcon(lucide.Search), taskIcon(lucide.Folder), picture(c.rounded, 24), taskIcon(lucide.Mail)}})

	const app, appGap = 42, 12
	home := func(id, name string, svg *core.SVG, radius core.Points) core.Node {
		row := func(children ...core.Node) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, Gap: appGap}, Children: children}
		}
		appIcon := func(icon func() *core.SVG) core.Node { return neighbour(icon, app, 0, radius) }
		return place(id, words(name), core.View{Style: core.Style{Gap: appGap}, Children: []core.Node{
			row(appIcon(lucide.MessageCircle), picture(svg, app), appIcon(lucide.Calendar)),
			row(appIcon(lucide.Music), appIcon(lucide.Compass), appIcon(lucide.Image)),
		}})
	}
	phones := []core.Node{home("iphone", "iPhone", c.rounded, 9.5), home("android", "Android", c.android, app/2)}

	pair := func(children ...core.Node) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, Gap: 12}, Children: children}
	}
	if roomy {
		return core.Group{pair(sizes, inDock), pair(inTaskbar, half(phones))}
	}
	return core.Group{pair(sizes), pair(inDock), pair(inTaskbar), pair(phones...)}
}

// half gives two places the room of one.
func half(children []core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, Gap: 12, FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: children}
}
