package workspace

import (
	"context"
	"slices"

	"github.com/nsgo-dev/nsgo-deployer/deployview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DeployPane plans and makes deploys of the selected workspace and shows what runs, on every client. What it shows of a target lives in state.DeployState, so an apply goes on without it.
func DeployPane(cx *core.Scope, app *state.AppState) core.Node {
	place := core.NewMemo(cx, app.Deploys.Place)
	return core.View{TestID: "pane-deploy", Style: ui.FillRest, Children: []core.Node{
		// Another workspace has another project file, and nothing of the last one may show for it.
		core.Dynamic(func(cx *core.Scope) core.Node { return deployPlace(cx, app, place.Get()) }),
	}}
}

// deployFileKey is when to read the project file again: a session or the user may just have written it.
type deployFileKey struct {
	connected uint64
	version   protocol.FileVersion
}

func deployPlace(cx *core.Scope, app *state.AppState, place state.DeployPlace) core.Node {
	deploys := app.Deploys
	// While the connection is away nobody knows what the daemon can do.
	refused := func() bool { return app.ConnStatus.Get() == "connected" && !app.DeployPaneAvailable() }
	version := core.NewSignal(cx, protocol.FileVersion{})
	cwd := core.NewMemo(cx, func() string {
		if ws := app.SelectedWorkspace(); ws != nil {
			return ws.Cwd
		}
		return ""
	})
	unwatch := func() {}
	cx.Cleanup(func() { unwatch() })
	cx.Effect(func() {
		app.ConnGen.Get()
		dir := cwd.Get()
		unwatch()
		unwatch = func() {}
		if cl := app.HostClient(place.HostID); cl != nil && dir != "" {
			unwatch = app.WatchFile(cl, dir, protocol.DeployFile, version.Set)
		}
	})
	key := core.NewMemo(cx, func() deployFileKey { return deployFileKey{app.ConnGen.Get(), version.Get()} })
	project := core.NewResource(cx, func() (deployFileKey, bool) { return key.Get(), !refused() }, func(ctx context.Context, _ deployFileKey, _ core.ResourceInfo) (protocol.DeployProject, error) {
		return deploys.Project(ctx, place)
	})
	// The daemon goes on with a deploy while the app is closed, and others deploy as well.
	cx.Effect(func() {
		if p, read := project.Get(); read && p.Found && project.Err() == nil && !project.Loading() {
			cx.Untrack(func() { deploys.Follow(place, p) })
		}
	})
	// A target that is another one by now has to be picked again: its name alone does not say where the credentials go.
	cx.Effect(func() {
		p, read := project.Get()
		v := deploys.Shown()
		if !read || project.Err() != nil || project.Loading() || v == nil || v.Model.Applying() {
			return
		}
		if p.AppName(v.Choice.DeployTarget) != v.Choice.App || !slices.Contains(p.Targets, v.Choice.DeployTarget) {
			deploys.Leave()
		}
	})

	return core.Dynamic(func(cx *core.Scope) core.Node {
		if v := deploys.Shown(); v != nil {
			return core.View{Style: ui.FillRest, Children: []core.Node{deployBar(cx, v, func() { deploys.Leave(); project.Refetch() }), deployview.Panel{Model: v.Model}}}
		}
		if refused() {
			return deployMessage(cx, "deploy-unavailable", func() string { return locales.DeployUnavailable(cx) }, nil)
		}
		if err := project.Err(); err != nil {
			return deployMessage(cx, "deploy-file-failed", func() string { return locales.DeployFileFailed(cx) }, err.Error,
				motion.Action{TestID: "deploy-reload", TextFunc: func() string { return locales.GitReadRetry(cx) }, Variant: ui.ButtonOutline, OnPress: project.Refetch})
		}
		p, read := project.Get()
		switch {
		case !read:
			return PaneLoading("deploy-loading", ui.ColorsOf(cx).Muted, func() string { return locales.DeployLoading(cx) })
		case !p.Found:
			return deployEmpty(cx, app)
		}
		return deployTargets(cx, app, p)
	})
}

// deployBar says where the panel under it deploys to, and leads back to the targets. leave reads them again, as the cluster of a target can depend on more than the project file.
func deployBar(cx *core.Scope, v *state.DeployView, leave func()) core.Node {
	colors := ui.ColorsOf(cx)
	return motion.Button{
		TestID: "deploy-change-target",
		LabelFunc: func() string {
			return locales.DeployChangeTarget(cx) + ", " + v.Choice.Name + ", " + v.Choice.Destination
		},
		OnPress:   func(core.PressEvent) { leave() },
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(44), Padding: core.Symmetric(8, 24), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
		Children: []core.Node{
			core.Text{Content: v.Choice.Name, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: ui.Medium, MaxWidth: core.Pct(50), FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(colors.Text)},
			core.Text{Content: v.Choice.Destination, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted)},
			theme.Icon(lucide.ChevronsUpDown, 14, colors.Muted),
		},
	}
}

// deployTargets lists the targets of the project file. None is asked for anything before the user picks it; one that is still being deployed to shows its state.
func deployTargets(cx *core.Scope, app *state.AppState, p protocol.DeployProject) core.Node {
	colors := ui.ColorsOf(cx)
	rows := make([]core.Node, 0, len(p.Targets))
	for i, t := range p.Targets {
		name, detail := p.AppName(t), t.Destination
		if name != p.App {
			detail = name + " · " + detail
		}
		rows = append(rows, motion.Button{
			TestID:    "deploy-target-" + t.Name,
			LabelFunc: func() string { return t.Name + ", " + detail },
			OnPress:   func(core.PressEvent) { app.Deploys.Choose(name, t) },
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinHeight: core.Pt(56), Padding: core.Symmetric(10, 14)},
			StyleFunc: func() core.Style {
				if i == 0 {
					return core.Style{}
				}
				return core.Style{Borders: core.Edges{Top: 1}, BorderColors: core.EdgeColors{Top: colors.Line()}}
			},
			Children: []core.Node{
				core.View{Style: core.Style{Gap: 2, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
					core.Text{Content: t.Name, Style: core.Style{FontSize: 14, FontWeight: ui.Medium}, StyleFunc: theme.Colored(colors.Text)},
					core.Text{Content: detail, Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(colors.Muted)},
				}},
				core.Dynamic(func(*core.Scope) core.Node {
					if v := app.Deploys.Connected(name, t); v != nil {
						return deployview.Dot{Model: v.Model}
					}
					return core.Group{}
				}),
				theme.Icon(lucide.ChevronRight, 16, colors.Faint),
			},
		})
	}
	return core.Scroll{TestID: "deploy-targets", Style: ui.FillRest, Children: []core.Node{
		core.View{Style: core.Style{Padding: core.All(24), Gap: 12, Width: core.Pct(100), MaxWidth: core.Pt(560), AlignSelf: core.AlignCenter}, Children: []core.Node{
			core.Text{Role: core.RoleHeader, ContentFunc: func() string {
				if p.App == "" { // each target names it
					return locales.DeployChooseTargetUnnamed(cx)
				}
				return locales.DeployChooseTarget(cx, p.App)
			}, Style: core.Style{FontSize: 16, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)},
			core.View{Style: core.Style{BorderWidth: 1, CornerRadius: 10, Overflow: core.Hidden}, StyleFunc: func() core.Style { return core.Style{Background: colors.Surface(), BorderColor: colors.Border()} }, Children: rows},
		}},
	}}
}

// deployEmpty stands in for the targets of a workspace without a project file: what the file is for, a session that writes it, and one to start from.
func deployEmpty(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Scroll{TestID: "deploy-empty", Style: ui.FillRest, Children: []core.Node{
		core.View{Style: core.Style{Padding: core.All(24), Gap: 12, Width: core.Pct(100), MaxWidth: core.Pt(560), AlignSelf: core.AlignCenter}, Children: []core.Node{
			core.Text{Role: core.RoleHeader, ContentFunc: func() string { return locales.DeployEmptyTitle(cx, protocol.DeployFile) }, Style: core.Style{FontSize: 16, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)},
			core.Text{ContentFunc: func() string { return locales.DeployEmptyDetail(cx) }, Style: core.Style{FontSize: 13.5}, StyleFunc: theme.Colored(colors.Muted)},
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: []core.Node{
				motion.Action{TestID: "deploy-configure", TextFunc: func() string { return locales.DeployConfigure(cx) }, Icon: lucide.Sparkles, OnPress: app.ConfigureDeploy},
				motion.Action{TestID: "deploy-copy-example", TextFunc: func() string { return locales.DeployCopyExample(cx) }, Icon: lucide.Copy, Variant: ui.ButtonOutline, OnPress: func() { cx.SetClipboard(state.DeployExample) }},
			}},
			core.Scroll{Horizontal: true, Style: core.Style{CornerRadius: 10, BorderWidth: 1}, StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Border()} }, Children: []core.Node{
				core.Text{TestID: "deploy-example", Content: state.DeployExample, Selectable: core.SelectableOn, Style: core.Style{FontFamily: ui.Mono, FontSize: 12, Padding: core.Symmetric(12, 14)}, StyleFunc: theme.Colored(colors.Text)},
			}},
		}},
	}}
}

// deployMessage says in the middle of the pane why there is nothing to deploy with.
func deployMessage(cx *core.Scope, id string, title, detail func() string, actions ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	children := []core.Node{
		theme.Icon(lucide.CloudUpload, 24, colors.Muted),
		core.Text{ContentFunc: title, Style: core.Style{FontSize: 14, FontWeight: ui.Medium, TextAlign: core.TextAlignCenter}, StyleFunc: theme.Colored(colors.Text)},
	}
	if detail != nil {
		children = append(children, core.Text{ContentFunc: detail, Selectable: core.SelectableOn, Style: core.Style{FontSize: 13, MaxWidth: core.Pt(520), TextAlign: core.TextAlignCenter}, StyleFunc: theme.Colored(colors.Muted)})
	}
	return core.View{TestID: id, Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 10, Padding: core.All(24)}, Children: append(children, actions...)}
}
