package explorer

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// dropPlace is what files are being dragged over: the view, and the folder that takes them. moving says that they are the workspace's own.
type dropPlace struct {
	on        bool
	moving    bool
	view, dir string
}

// fileDrop follows files that are dragged over the panel.
type fileDrop struct {
	over *core.Signal[dropPlace]
	add  func(uris []string, dirs ...string)
	move func(rel, dir string)
}

// into returns the handlers of a view that hands files to the last of dirs, or to the workspace itself without one.
func (d fileDrop) into(view string, dirs ...string) (enter, leave func(), drop func([]string)) {
	enter = func() { d.over.Set(dropPlace{on: true, view: view, dir: lastDir(dirs)}) }
	leave = func() {
		// The next view may have said so first.
		if d.over.GetUntracked().view == view {
			d.over.Set(dropPlace{})
		}
	}
	return enter, leave, func(uris []string) {
		d.over.Set(dropPlace{})
		d.add(uris, dirs...)
	}
}

// moveTarget lets view take entries of the tree into dir. It takes hold of an entry that cannot go there too, or the view around it would.
func (d fileDrop) moveTarget(view core.View, name, dir string) core.Node {
	return dragdrop.Target{
		View: view,
		OnEnter: func(e dragdrop.Event) {
			rel, _ := e.Data.(string)
			d.over.Set(dropPlace{on: state.CanMoveFile(rel, dir), moving: true, view: name, dir: dir})
		},
		OnLeave: func(dragdrop.Event) {
			if d.over.GetUntracked().view == name {
				d.over.Set(dropPlace{})
			}
		},
		OnDrop: func(e dragdrop.Event) {
			d.over.Set(dropPlace{})
			if rel, _ := e.Data.(string); state.CanMoveFile(rel, dir) {
				d.move(rel, dir)
			}
		},
	}
}

// moveSource lets the entry that view shows be dragged within the tree.
func moveSource(view core.Node, e protocol.FileEntry) core.Node {
	icon := lucide.FileText
	if e.IsDir {
		icon = lucide.Folder
	}
	return dragdrop.Source{
		View: core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{view}},
		Data: func() any { return e.Path },
		Preview: func(any) core.Node {
			return core.Func(func(cx *core.Scope) core.Node {
				colors := ui.ColorsOf(cx)
				return core.View{
					TestID:    "explorer-drag-preview",
					Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(4, 9), CornerRadius: 999, BorderWidth: 1},
					StyleFunc: func() core.Style { return core.Style{Background: colors.Surface(), BorderColor: colors.Border()} },
					Children: []core.Node{
						theme.Icon(icon, 12, colors.Muted),
						core.Text{Content: path.Base(e.Path), MaxLines: 1, EllipsizeMode: core.EllipsizeMiddle, Style: core.Style{FontSize: 12, MaxWidth: core.Pt(220)}, StyleFunc: theme.Colored(colors.Text)},
					},
				}
			})
		},
	}
}

func lastDir(dirs []string) string {
	if len(dirs) == 0 {
		return ""
	}
	return dirs[len(dirs)-1]
}

// dropDirs lists the folders a drop on the row of e goes into, outermost first: a folder takes it itself, a file leaves it to its folder.
func dropDirs(e protocol.FileEntry) []string {
	if e.IsDir {
		return rowDirs(e)
	}
	if dir := parentDir(e.Path); dir != "" {
		return []string{dir}
	}
	return nil
}

// dropHint names the folder that takes what is being dragged.
func dropHint(cx *core.Scope, app *state.AppState, over func() dropPlace) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return over().on },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "explorer-drop-hint",
				Style:  core.Style{Position: core.Absolute, Left: core.Pt(10), Right: core.Pt(10), Bottom: core.Pt(10), ZIndex: 30, Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(9, 12), CornerRadius: 10, BorderWidth: 1},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Raised(), BorderColor: colors.Accent()}
				},
				Children: []core.Node{
					core.Dynamic(func(*core.Scope) core.Node {
						if over().moving {
							return theme.Icon(lucide.FolderInput, 15, colors.Accent)
						}
						return theme.Icon(lucide.Upload, 15, colors.Accent)
					}),
					core.Text{
						ContentFunc: func() string {
							dir := over().dir
							if ws := app.SelectedWorkspace(); dir == "" && ws != nil {
								dir = path.Base(strings.ReplaceAll(ws.Cwd, `\`, "/"))
							}
							if over().moving {
								return locales.ExplorerMoveTo(cx, dir)
							}
							return locales.ExplorerDropHint(cx, dir)
						},
						MaxLines: 1, EllipsizeMode: core.EllipsizeMiddle,
						Style:     core.Style{FontSize: 12.5, FontWeight: ui.Medium, FlexShrink: core.Shrink(1)},
						StyleFunc: theme.Colored(colors.Text),
					},
				},
			}
		},
	}
}

// cutStrip names the entry that waits for the folder it is to be moved to.
func cutStrip(cx *core.Scope, cut *core.Signal[string], move func(rel, dir string)) core.Node {
	return core.Show{
		When: func() bool { return cut.Get() != "" },
		Then: func(cx *core.Scope) core.Node {
			colors := ui.ColorsOf(cx)
			return core.View{
				TestID: "explorer-cut",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Edges{Left: 8}},
				Children: []core.Node{
					theme.Icon(lucide.Scissors, 13, colors.Muted),
					core.Text{ContentFunc: func() string { return path.Base(cut.Get()) }, MaxLines: 1, EllipsizeMode: core.EllipsizeMiddle, Style: core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
					core.Show{When: func() bool { return parentDir(cut.Get()) != "" }, Then: func(cx *core.Scope) core.Node {
						return motion.Action{TestID: "explorer-cut-top", TextFunc: func() string { return locales.ExplorerMoveToTop(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { move(cut.GetUntracked(), "") }}
					}},
					motion.IconButton{TestID: "explorer-cut-cancel", Icon: lucide.X, Size: 22, LabelFunc: func() string { return locales.ActionCancel(cx) }, OnPress: func() { cut.Set("") }},
				},
			}
		},
	}
}

// fileCopies shows what is on its way into the workspace on screen, and what did not arrive.
func fileCopies(cx *core.Scope, app *state.AppState) core.Node {
	here := core.NewMemoFunc(cx, func() []state.FileCopy {
		var out []state.FileCopy
		for _, c := range app.FileCopies.Get() {
			if c.HostID == app.ActiveHostID.Get() && c.WorkspaceID == app.SelectedWorkspaceID.Get() {
				out = append(out, c)
			}
		}
		return out
	}, nil)
	return core.Each(here.Get, func(c state.FileCopy) string { return fmt.Sprint(c.ID, c.Ended) }, func(cx *core.Scope, c func() state.FileCopy, _ func() int) core.Node {
		colors := ui.ColorsOf(cx)
		card := core.View{
			TestID: "explorer-copy",
			Style:  core.Style{Gap: 6, Padding: core.Edges{Top: 6, Bottom: 8, Left: 12, Right: 6}, Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
			},
		}
		if core.Untracked(cx, c).Ended {
			card.Children = copyFailures(cx, app, c)
		} else {
			card.Children = copyProgress(cx, app, c)
		}
		return card
	})
}

func copyProgress(cx *core.Scope, app *state.AppState, c func() state.FileCopy) []core.Node {
	colors := ui.ColorsOf(cx)
	text := func() string {
		if c().Name == "" {
			return locales.ExplorerAddPreparing(cx)
		}
		return locales.ExplorerAddProgress(cx, c().Name, strconv.Itoa(min(c().Done+len(c().Failed)+1, c().Files)), strconv.Itoa(c().Files))
	}
	return []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
			theme.Icon(lucide.Upload, 13, colors.Muted),
			core.Text{TestID: "explorer-copy-name", ContentFunc: text, MaxLines: 1, EllipsizeMode: core.EllipsizeMiddle, Style: core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
			motion.IconButton{TestID: "explorer-copy-stop", Icon: lucide.X, Size: 22, LabelFunc: func() string { return locales.ExplorerAddStop(cx) }, OnPress: func() { app.CancelFileCopy(core.Untracked(cx, c).ID) }},
		}},
		core.View{Style: core.Style{Padding: core.Edges{Right: 6}}, Children: []core.Node{ui.Progress{
			TestID: "explorer-copy-bar",
			Value: func() float32 {
				if c().Bytes <= 0 {
					return 0
				}
				return float32(100 * float64(c().Sent) / float64(c().Bytes))
			},
			Indeterminate: func() bool { return c().Name == "" },
			LabelFunc:     text,
		}}},
	}
}

// failuresShown is how many of the files that did not arrive are named.
const failuresShown = 3

func copyFailures(cx *core.Scope, app *state.AppState, c func() state.FileCopy) []core.Node {
	colors := ui.ColorsOf(cx)
	failed := core.Untracked(cx, c)
	title := locales.ExplorerAddFailed(cx, len(failed.Failed))
	nodes := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
		theme.Icon(lucide.CircleAlert, 13, colors.Danger),
		core.Text{TestID: "explorer-copy-failed", ContentFunc: func() string { return locales.ExplorerAddFailed(cx, len(failed.Failed)) }, Style: core.Style{FontSize: 12, FontWeight: ui.Medium, FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
		core.Show{When: failed.CanRetry, Then: func(cx *core.Scope) core.Node {
			return motion.IconButton{TestID: "explorer-copy-retry", Icon: lucide.RotateCcw, Size: 22, LabelFunc: func() string { return locales.ExplorerAddRetry(cx) + ", " + title }, Tooltip: func() string { return locales.ExplorerAddRetry(cx) }, OnPress: func() { app.RetryFileCopy(failed.ID) }}
		}},
		motion.IconButton{TestID: "explorer-copy-dismiss", Icon: lucide.X, Size: 22, LabelFunc: func() string { return locales.ExplorerAddDismiss(cx) }, OnPress: func() { app.CancelFileCopy(failed.ID) }},
	}}}
	line := func(text func() string) core.Node {
		return core.View{Style: core.Style{Padding: core.Edges{Left: 21, Right: 6}}, Children: []core.Node{theme.Textf(text, 11.5, ui.Regular, colors.Muted)}}
	}
	for i, f := range failed.Failed {
		if left := len(failed.Failed) - i; i == failuresShown && left > 1 {
			nodes = append(nodes, line(func() string { return locales.ExplorerAddFailedMore(cx, left) }))
			break
		}
		nodes = append(nodes, line(func() string { return f.Name + ": " + f.Reason }))
	}
	return nodes
}
