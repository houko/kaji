package design

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/design"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

func preview(cx *core.Scope, app *state.AppState, d *state.DesignDraft, g gallery, source string) core.Node {
	colors := ui.ColorsOf(cx)
	phone := core.NewSignal(cx, design.KindOf(source) == design.App)
	run := core.NewSignal(cx, false)
	review := core.NewSignalFunc(cx, (*state.DesignDelivery)(nil), nil)
	pickerReady := core.NewSignal(cx, false)
	cx.Effect(func() { g.html.Get(); run.Get(); pickerReady.Set(false) })
	ready := func() bool { return g.html.Get() != "" && g.problem.Get() == "" }
	submitted := core.NewMemo(cx, func() bool {
		return app.NewDelivery(source, g.html.Get()).Submitted
	})
	var icons logos
	if design.KindOf(source) == design.Logo {
		icons = readLogos(cx, d, g.html.Get)
	}
	wide := core.NewSignal(cx, false)
	spacious := core.NewSignal(cx, false)
	return core.View{Style: fill, OnLayout: func(b core.Bounds) { wide.Set(b.Size.Width >= 610); spacious.Set(b.Size.Width >= 800) }, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, Gap: 4, AlignItems: core.AlignCenter, Padding: core.Symmetric(6, 10), FlexShrink: core.NoShrink, Borders: core.Edges{Bottom: 1}},
			StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
			Children: []core.Node{
				core.View{Style: core.Style{MinWidth: core.Pt(0), FlexGrow: 1, FlexShrink: core.Shrink(1), Direction: core.Row}, Children: []core.Node{galleryMenu(cx, app, d, g)}},
				labelled(spacious.Get, motion.Action{TestID: "design-new", Icon: lucide.Plus, Variant: ui.ButtonGhost, Size: ui.SizeSmall, LabelFunc: func() string { return locales.DesignNew(cx) }, OnPress: func() { d.ChangeSource("") }}),
				refreshButton(cx, g),
				motion.IconButton{TestID: "design-source", Icon: lucide.FileCode, Size: 28, LabelFunc: func() string { return locales.DesignSource(cx) }, OnPress: func() { app.OpenFile(source) }},
				core.Show{When: func() bool { return !icons.shown() }, Then: func(cx *core.Scope) core.Node {
					return core.Group{
						motion.IconButton{TestID: "design-width", Size: 28,
							Icon: func() *core.SVG {
								if phone.Get() {
									return lucide.Monitor()
								}
								return lucide.Smartphone()
							},
							LabelFunc: func() string {
								if phone.Get() {
									return locales.DesignDesktop(cx)
								}
								return locales.DesignPhone(cx)
							},
							OnPress: func() { phone.Set(!phone.GetUntracked()) }},
						motion.IconButton{TestID: "design-interactive", Size: 28,
							Icon: func() *core.SVG {
								if run.Get() {
									return lucide.MousePointerClick()
								}
								return lucide.Play()
							},
							LabelFunc: func() string {
								if run.Get() {
									return locales.DesignPick(cx)
								}
								return locales.DesignPlay(cx)
							},
							OnPress: func() { run.Set(!run.GetUntracked()) }},
					}
				}},
				core.Show{When: func() bool { return pickerReady.Get() && wide.Get() && !icons.shown() }, Then: func(cx *core.Scope) core.Node {
					return core.Text{TestID: "design-picker-ready", ContentFunc: func() string { return locales.DesignPick(cx) }, MaxLines: 1, Style: core.Style{FontSize: 12, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }}
				}},
				core.Show{When: func() bool { return icons.concepts != nil }, Then: func(cx *core.Scope) core.Node {
					return core.Group{icons.pageButton(cx), icons.exportButton(cx, app, wide.Get)}
				}},
				labelled(wide.Get, motion.Action{TestID: "design-implement", Size: ui.SizeSmall, Icon: lucide.ArrowUpRight, LabelFunc: func() string {
					if submitted.Get() {
						return locales.DeliveryReview(cx)
					}
					return locales.DesignImplement(cx)
				},
					Disabled: func() bool { return review.Get() != nil || !ready() || d.Pending.Get() != "" }, OnPress: func() {
						rec := app.NewDelivery(source, g.html.GetUntracked())
						if !rec.Submitted {
							rec.Session = app.SelectedSessionID.GetUntracked()
						}
						review.Set(&rec)
					}}),
			}},
		core.Show{When: icons.missing, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "logo-none", Style: core.Style{Padding: core.Symmetric(6, 12), FlexShrink: core.NoShrink}, Children: []core.Node{
				theme.Textf(func() string { return locales.DesignLogoNone(cx) }, 12, ui.Medium, colors.Muted)}}
		}},
		core.View{Style: core.Style{FlexGrow: 1, Direction: core.Row, MinHeight: core.Pt(0), JustifyContent: core.JustifyCenter}, Children: []core.Node{
			core.Show{When: func() bool { return review.Get() == nil || wide.Get() }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: fill, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), Width: core.Pct(48)} }, Children: []core.Node{
					core.Show{When: icons.shown, Then: func(cx *core.Scope) core.Node { return icons.view(cx, d) }, Else: func(cx *core.Scope) core.Node {
						return core.Show{When: func() bool { return cx.Env().HasWebView() }, Then: func(cx *core.Scope) core.Node {
							page := core.NewMemo(cx, func() string {
								// A failed reload keeps the page that shows.
								if g.html.Get() == "" {
									return ""
								}
								return design.Preview(g.html.Get(), run.Get())
							})
							return core.WebView{TestID: "design-preview", Incognito: true,
								SourceFunc: func() core.WebSource { return core.WebSource{HTML: page.Get()} },
								Style:      core.Style{Width: core.Pct(100), AlignSelf: core.AlignCenter, FlexGrow: 1, MinHeight: core.Pt(0)},
								StyleFunc: func() core.Style {
									if phone.Get() {
										return core.Style{MaxWidth: core.Pt(390)}
									}
									return core.Style{}
								},
								OnMessage: func(data string) {
									if !run.GetUntracked() && d.Source.GetUntracked() == source {
										if data == "picker-ready" {
											pickerReady.Set(true)
											return
										}
										d.Element.Set(design.ElementHint(data))
									}
								}}
						}, Else: func(cx *core.Scope) core.Node {
							return theme.Textf(func() string { return locales.EditorWebPreviewUnavailable(cx) }, 12, ui.Regular, colors.Muted)
						}}
					}},
				}}
			}},
			deliveryPanel(cx, app, review, g.html.Get),
		}},
		core.Show{When: func() bool { return review.Get() == nil }, Then: func(cx *core.Scope) core.Node {
			return core.Group([]core.Node{
				core.Show{When: func() bool { return d.Element.Get() != "" }, Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "design-selection", Style: core.Style{Direction: core.Row, Gap: 6, Padding: core.Symmetric(2, 12), AlignItems: core.AlignCenter},
						Children: []core.Node{
							theme.Icon(lucide.MousePointerClick, 14, colors.Muted),
							core.Text{ContentFunc: d.Element.Get, MaxLines: 1, Style: core.Style{FontSize: 12, FlexGrow: 1, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}},
							motion.IconButton{Icon: lucide.X, Size: 24, LabelFunc: func() string { return locales.DesignClear(cx) }, OnPress: func() { d.Element.Set("") }},
						}}
				}},
				core.View{Style: core.Style{Padding: core.Edges{Top: 8, Right: 12, Left: 12}, FlexShrink: core.NoShrink}, Children: []core.Node{compose(cx, app, d, source, ready)}},
			})
		}},
	}}
}

// labelled shows the action's label beside its icon while there is room, and otherwise the icon alone: an empty text would still take the gap and push the icon off centre.
func labelled(room func() bool, action motion.Action) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		if room() {
			action.TextFunc = action.LabelFunc
		} else {
			action.TextFunc = nil
		}
		return action
	})
}
