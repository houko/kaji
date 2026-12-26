package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// browserDownloads lists under the page what pages gave to keep, until the user takes it off the list.
func browserDownloads(cx *core.Scope, app *state.AppState) core.Node {
	colors, br := ui.ColorsOf(cx), app.Browser
	return core.Show{When: func() bool { return len(br.Downloads.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Scroll{
			TestID: "browser-downloads",
			Style:  core.Style{MaxHeight: core.Pt(116), FlexShrink: core.NoShrink, Borders: core.Edges{Top: 1}},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
			},
			Children: []core.Node{core.View{Style: core.Style{Padding: core.Symmetric(4, 10)}, Children: []core.Node{
				core.Each(br.Downloads.Get, func(d state.BrowserDownload) string { return d.TabID + d.ID }, func(cx *core.Scope, d func() state.BrowserDownload, _ func() int) core.Node {
					return browserDownloadRow(cx, app, d)
				}),
			}}},
		}
	}}
}

func browserDownloadRow(cx *core.Scope, app *state.AppState, d func() state.BrowserDownload) core.Node {
	colors, br := ui.ColorsOf(cx), app.Browser
	id := core.Untracked(cx, d).ID
	is := func(s core.WebDownloadState) func() bool { return func() bool { return d().State == s } }
	detail := func() string {
		switch d().State {
		case core.WebDownloadFinished:
			return state.FormatBytes(uint64(d().Bytes))
		case core.WebDownloadFailed:
			return locales.BrowserDownloadEnded(cx)
		}
		return locales.BrowserDownloading(cx)
	}
	return core.View{
		TestID: "browser-download-" + id,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinHeight: core.Pt(34)},
		Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(16), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: []core.Node{
				core.Show{When: is(core.WebDownloadStarted), Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 12} }},
				core.Show{When: is(core.WebDownloadFinished), Then: func(cx *core.Scope) core.Node { return theme.Icon(lucide.Download, 14, colors.Muted) }},
				core.Show{When: is(core.WebDownloadFailed), Then: func(cx *core.Scope) core.Node {
					return theme.Icon(lucide.CircleAlert, 14, func() core.Color { return theme.TextDanger(cx.Dark()) })
				}},
			}},
			core.Text{
				ContentFunc: func() string { return d().Name },
				MaxLines:    1,
				Style:       core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
			},
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.NoShrink}, Children: []core.Node{theme.Textf(detail, 11.5, ui.Regular, colors.Muted)}},
			core.Show{When: is(core.WebDownloadFinished), Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "browser-download-take-" + id, TextFunc: func() string { return br.DownloadAction(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { br.TakeDownload(core.Untracked(cx, d)) }}
			}},
			core.Show{When: func() bool { return d().State != core.WebDownloadStarted }, Then: func(cx *core.Scope) core.Node {
				return motion.IconButton{TestID: "browser-download-remove-" + id, Icon: lucide.X, Size: 22, LabelFunc: func() string { return locales.BrowserDownloadRemove(cx) }, OnPress: func() { br.ForgetDownload(core.Untracked(cx, d)) }}
			}},
		},
	}
}
