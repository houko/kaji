package design

import (
	"path"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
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
		style := fill
		style.Animated = motion.Swap(cx, func() { d.Source.Get() })
		motion.Reflow(cx, func() { d.Pending.Get(); d.Element.Get() })
		return core.View{TestID: "design-pane", Style: style, Children: []core.Node{
			core.Show{When: func() bool { return g.problem.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return theme.Textf(g.problem.Get, 12, ui.Medium, ui.ColorsOf(cx).Muted)
			}},
			core.Show{When: func() bool { return d.Pending.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, Gap: 6, Padding: core.Symmetric(4, 12), AlignItems: core.AlignCenter},
					Children: []core.Node{
						theme.Textf(func() string { return locales.DesignWaiting(cx) }, 12, ui.Medium, ui.ColorsOf(cx).Muted),
						core.Text{TestID: "design-target", ContentFunc: d.Pending.Get, MaxLines: 1, Style: core.Style{FontSize: 11, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
						motion.IconButton{TestID: "design-dismiss", Size: 24, Icon: lucide.X, LabelFunc: func() string { return locales.ActionCancel(cx) }, OnPress: func() {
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
				return start(cx, app, d, g)
			}),
		}}
	})
}

// The gallery stays available in the editor, including when the open file disappears on disk.
func galleryMenu(cx *core.Scope, d *state.DesignDraft, g gallery) core.Node {
	colors := ui.ColorsOf(cx)
	open := core.NewSignal(cx, false)
	label := func() string {
		if file := d.Source.Get(); file != "" {
			return path.Base(file)
		}
		return locales.DesignGallery(cx)
	}
	return motion.Menu{
		Open:         open.Get,
		OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
		LabelFunc:    label,
		// The toolkit wraps Face in the trigger's own view, which has to shrink too or a long file name runs over the toolbar.
		Trigger: ui.Button{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
		Face: motion.MenuFace{
			TestID: "design-gallery",
			Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(6, 4), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
			Children: []core.Node{
				theme.Icon(lucide.FolderOpen, 15, colors.Muted),
				core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Medium, FlexShrink: core.Shrink(1), MaxWidth: core.Pt(190)}, StyleFunc: theme.Colored(colors.Text)},
				theme.Icon(lucide.ChevronDown, 12, colors.Muted),
			},
		},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				if len(g.paths.Get()) == 0 {
					return motion.MenuItem{TextFunc: func() string { return locales.DesignNoFiles(cx) }, Disabled: func() bool { return true }}
				}
				var rows []core.Node
				for _, file := range g.paths.Get() {
					rows = append(rows, motion.MenuItem{TestID: "design-file-" + file, Text: file, Icon: lucide.FileCode,
						Checked:  func() bool { return d.Source.Get() == file },
						OnSelect: func() { open.Set(false); d.ChangeSource(file) },
					})
				}
				return core.Group(rows)
			}),
		},
	}
}

func refreshButton(cx *core.Scope, g gallery) core.Node {
	return motion.IconButton{TestID: "design-refresh", Disabled: g.refreshing.Get, Icon: lucide.RefreshCw, Size: 28, LabelFunc: func() string { return locales.DesignReload(cx) }, OnPress: g.refresh}
}
