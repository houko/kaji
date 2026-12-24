package gitview

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uidiff "github.com/nsgo-dev/nsgo/ui/diff"
)

// maxDiffBytes bounds each side of a compared file; larger files show a
// notice instead of a diff.
const maxDiffBytes = 4 << 20

// filePane lists a set of files as a directory tree beside the chosen one:
// the diff of a changed file, or the contents of a commit's file when the
// pane browses. Git reads run off the engine.
type filePane struct {
	// browse shows files' contents rather than their changes.
	browse bool
	// key names what the files belong to, such as a worktree or commit;
	// another key starts the pane over.
	key string
	// generation discards results of reads that a newer one replaced, and
	// again repeats a read asked for while one ran.
	generation      uint64
	again           func(Git) (Changes, error)
	loading, loaded bool
	err             string
	changes         Changes
	// selected is the tree key of the chosen file (fileKey).
	selected string
	// tree arranges the files by directory, which lists shows by area:
	// AreaAll's lists a commit's or browsed files, and the others a
	// worktree's unstaged and staged ones apart. open holds the open
	// directories, and shown those already seen, which keep the expansion
	// the user chose, while new ones open unless the pane browses.
	tree  changeTree
	lists [3]fileList
	open  map[string]bool
	shown map[string]bool
	// file is the file shown, and before and after its versions the diff
	// compares, which staging its lines picks from; text holds a browsed
	// or conflicted file's contents and preview an image instead; note
	// replaces them for a file that cannot be shown.
	file           FileChange
	before, after  []byte
	text           *string
	compared       bool
	preview        *imagePreview
	path           string
	fileLoading    bool
	note           string
	fileGeneration uint64
	// version counts the versions shown, so the diff follows a reread.
	version int
	// diffRef drives hunk navigation on the active diff view while mounted.
	diffRef *diff.Ref
}

// fileList is a tree of a pane's files. selection holds the rows of an
// area's files that its menus and shortcuts act on while the tree is built.
type fileList struct {
	selection *ui.Selection
	ref       *core.Ref
}

func (v *View) newFilePane(browse bool) *filePane {
	return &filePane{browse: browse, open: map[string]bool{}}
}

// roots are the top rows of area's list.
func (p *filePane) roots(area Area) []string {
	if area == AreaAll {
		return p.tree.roots
	}
	return p.tree.children(areaKeys[area])
}

// rowDir is key's path relative to the worktree when its row is a
// directory, and "" when it is a file.
func (p *filePane) rowDir(key string) string {
	n := p.tree.nodes[key]
	if n == nil || n.children == nil {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(key, areaKeys[keyArea(key)]), "/")
}

// keyArea is the area whose list shows the row of key.
func keyArea(key string) Area {
	for area, prefix := range areaKeys {
		if strings.HasPrefix(key, prefix) {
			return area
		}
	}
	return AreaAll
}

// clearFiles empties the pane and discards its pending reads; reason, when
// set, explains why it shows no files.
func (v *View) clearFiles(p *filePane, reason string) {
	p.generation++
	p.fileGeneration++
	p.again = nil
	p.loading, p.loaded, p.err, p.changes = false, reason != "", reason, Changes{}
	p.selected, p.text, p.compared, p.preview, p.path, p.fileLoading, p.note = "", nil, false, nil, "", false, ""
	p.file, p.before, p.after = FileChange{}, nil, nil
	p.shown = nil
	p.open = map[string]bool{}
	v.arrangeFiles(p)
}

// loadFiles reads the pane's files for key, then the selected file. The
// same key rereads in place, keeping the selection; another starts over.
func (v *View) loadFiles(p *filePane, key string, read func(Git) (Changes, error)) {
	defer v.invalidate()
	if p.key != key {
		v.clearFiles(p, "")
		p.key = key
	} else if p.loading {
		p.again = read
		return
	}
	p.again = nil
	p.generation++
	generation := p.generation
	p.loading = true
	git := v.git
	go func() {
		changes, err := read(git)
		v.dispatch(func() {
			if generation != p.generation || v.closed {
				return
			}
			p.loading, p.loaded = false, true
			if err != nil {
				p.err, p.changes = err.Error(), Changes{}
			} else {
				p.err, p.changes = "", changes
			}
			v.arrangeFiles(p)
			v.loadFile(p)
			if p == v.current && v.seekSection() {
				v.targetChanged()
			}
			if again := p.again; again != nil {
				v.loadFiles(p, key, again)
			}
		})
	}()
}

// arrangeFiles rebuilds the tree (or flat list) from the files and keeps
// the selected one, or chooses the first, revealing it in the tree.
func (v *View) arrangeFiles(p *filePane) {
	if v.state.FileListFlat && !p.browse {
		p.tree = newFlatChangeTree(p.changes.Files)
	} else {
		p.tree = newChangeTree(p.changes.Files)
	}
	shown := map[string]bool{}
	for _, key := range p.tree.directories() {
		if !p.shown[key] && !p.browse {
			p.open[key] = true
		}
		shown[key] = true
	}
	p.shown = shown
	for i := range p.lists {
		if s := p.lists[i].selection; s != nil {
			var kept []any
			for _, key := range s.Keys() {
				if p.tree.nodes[key.(string)] != nil {
					kept = append(kept, key)
				}
			}
			if len(kept) != s.Len() {
				s.Set(kept...)
			}
		}
	}
	selected := keptSelection(p.changes.Files, p.selected)
	if selected == p.selected && p.tree.nodes[selected] != nil {
		return
	}
	p.selected = selected
	for _, key := range p.tree.ancestors(selected) {
		p.open[key] = true
	}
	area := keyArea(selected)
	for i := range p.lists {
		if s := p.lists[i].selection; s != nil {
			if Area(i) == area && selected != "" {
				s.Set(selected)
			} else {
				s.Clear()
			}
		}
	}
}

// keptSelection keeps the selected file's key while it is still listed, or
// follows the file to its other area, as after staging it whole, and
// otherwise chooses the first file.
func keptSelection(files []FileChange, selected string) string {
	moved := ""
	for _, f := range files {
		key := fileKey(f)
		if key == selected {
			return selected
		}
		if moved == "" && f.Area != AreaAll && strings.TrimPrefix(selected, areaKeys[otherArea(f.Area)]) == f.Path {
			moved = key
		}
	}
	if moved != "" {
		return moved
	}
	if len(files) > 0 {
		return fileKey(files[0])
	}
	return ""
}

func otherArea(a Area) Area {
	if a == AreaStaged {
		return AreaUnstaged
	}
	return AreaStaged
}

func (v *View) selectFile(p *filePane, path string) {
	if p.selected == path {
		return
	}
	p.selected = path
	v.loadFile(p)
}

// loadFile reads the selected file's versions. Rereading the file that is
// already shown keeps its place.
func (v *View) loadFile(p *filePane) {
	defer v.invalidate()
	p.fileGeneration++
	var file FileChange
	found := false
	for _, f := range p.changes.Files {
		if fileKey(f) == p.selected {
			file, found = f, true
			break
		}
	}
	if !found {
		p.text, p.compared, p.preview, p.path, p.note, p.fileLoading = nil, false, nil, "", "", false
		p.file, p.before, p.after = FileChange{}, nil, nil
		return
	}
	if fileKey(p.file) != fileKey(file) || p.path == "" {
		p.text, p.compared, p.preview, p.path, p.note = nil, false, nil, file.Path, ""
		p.before, p.after = nil, nil
	}
	p.file = file
	generation, changes, browse := p.fileGeneration, p.changes, p.browse
	p.fileLoading = true
	git := v.git
	go func() {
		var before, after []byte
		var preview *imagePreview
		var err error
		if file.Status == 'U' {
			// A conflicted file has no single indexed version, so show its
			// worktree text with Git's conflict markers.
			after, err = git.WorktreeFile(changes.Top, file.Path)
		} else {
			before, after, err = git.FileVersions(changes, file)
			if err == nil {
				preview, err = imagePreviewFor(file, before, after)
			}
		}
		v.dispatch(func() {
			defer v.invalidate()
			if generation != p.fileGeneration || v.closed {
				return
			}
			p.fileLoading = false
			p.version++
			if file.Status == 'U' {
				p.preview, p.compared, p.before = nil, false, nil
				p.after = after
				if err != nil {
					p.note, p.text = err.Error(), nil
					return
				}
				p.note = ""
				text := string(after)
				p.text = &text
				return
			}
			note := ""
			switch {
			case errors.Is(err, errImageTooLarge):
				note = v.text("file_too_large")
			case err != nil:
				note = err.Error()
			case preview != nil:
				p.text, p.compared, p.preview, p.note = nil, false, preview, ""
				return
			case len(before) > maxDiffBytes || len(after) > maxDiffBytes:
				note = v.text("file_too_large")
			case isBinary(before) || isBinary(after):
				note = v.text("binary_file")
			}
			p.note, p.preview = note, nil
			if note != "" {
				p.text, p.compared = nil, false
				return
			}
			if browse {
				text := string(after)
				p.text, p.compared = &text, false
				return
			}
			p.before, p.after, p.text, p.compared = before, after, nil, true
		})
	}()
}

// filesView shows the pane's tree beside the selected file. empty explains a
// pane without files.
func (v *View) filesView(cx *core.Scope, p *filePane, empty string) core.Node {
	return ui.ResizablePanelGroup{Axis: base.Horizontal, Style: ui.FillRest,
		Panels: []base.ResizablePanel{
			{Size: func() core.Points { return core.Points(v.state.TreeWidth) }, MinSize: 160,
				OnResize: func(size core.Points) {
					v.state.TreeWidth = float32(size)
					v.saveState()
				},
				Style: core.Style{MinHeight: core.Pt(0)}, Children: []core.Node{v.fileTree(cx, p, empty)}},
			{MinSize: 240, Style: core.Style{MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{v.fileContent(cx, p)}},
		}}
}

// toggleFileListFlat switches changed-file panes between directory tree
// and flat path list, persisting the choice.
func (v *View) toggleFileListFlat() {
	v.state.FileListFlat = !v.state.FileListFlat
	for _, pane := range []*filePane{v.current, v.history.changes, v.stashFiles, v.compare.files} {
		if pane != nil {
			v.arrangeFiles(pane)
		}
	}
	v.saveState()
	v.invalidate()
}

// fileListModeButton is the compact toggle switching between directory tree
// and flat path list.
func (v *View) fileListModeButton() core.Node {
	return v.iconButton(v.text("file_list_flat"), lucide.List, 22,
		func() bool { v.track(); return v.state.FileListFlat }, nil, v.toggleFileListFlat, "file-list-mode")
}

// fileTree lists the pane's files. A worktree's unstaged files show above
// its staged ones, which a commit's message follows.
func (v *View) fileTree(cx *core.Scope, p *filePane, empty string) core.Node {
	split := core.NewMemo(cx, func() bool { v.track(); return p == v.current && p.loaded && p.err == "" })
	return core.Dynamic(func(cx *core.Scope) core.Node {
		areas := split.Get()
		var node core.Node
		cx.Untrack(func() {
			if !areas {
				list := v.fileList(cx, p, AreaAll, empty)
				if p.browse {
					node = list
					return
				}
				colors := ui.ColorsOf(cx)
				title := line(v.text("files"), 12, ui.Bold, colors.Muted)
				title.Style.FlexGrow = 1
				count := core.Text{ContentFunc: func() string { v.track(); return strconv.Itoa(len(p.changes.Files)) }, MaxLines: 1,
					Style: core.Style{FontSize: 11.5, FlexShrink: core.NoShrink}, StyleFunc: textStyle(colors.Muted)}
				header := core.View{
					TestID: "files-header",
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6,
						Padding: core.Edges{Top: 6, Right: 10, Bottom: 4, Left: 14}, FlexShrink: core.NoShrink},
					OnContextMenu: v.menuOn(cx, func() []core.MenuItem {
						g := &menuGroups{}
						g.check(v.text("view_as_flat_list"), v.state.FileListFlat, false, v.toggleFileListFlat)
						if !v.state.FileListFlat {
							g.item(v.text("expand_all"), false, func() { v.setFilePaneExpanded(p, AreaAll, true) })
							g.item(v.text("collapse_all"), false, func() { v.setFilePaneExpanded(p, AreaAll, false) })
						}
						if p == v.history.changes && v.history.selected != "" {
							if idx := commitIndex(v.repo.commits, v.history.selected); idx >= 0 {
								c := v.repo.commits[idx]
								g.group()
								g.item(v.text("save_commit_patch"), !v.canSync(), func() { v.saveCommitPatch(c) })
							}
						}
						return g.items
					}),
					Children: []core.Node{title, count, v.fileListModeButton()},
				}
				node = core.View{Style: ui.FillRest, Children: []core.Node{header, list}}
				return
			}
			lists := ui.ResizablePanelGroup{Axis: base.Vertical, Style: ui.FillRest,
				OnResize: func(sizes []core.Points) {
					if len(sizes) == 2 && sizes[0]+sizes[1] > 0 {
						v.state.UnstagedShare = float32(100 * sizes[0] / (sizes[0] + sizes[1]))
						v.saveState()
					}
				},
				Panels: []base.ResizablePanel{
					{Size: func() core.Points { return core.Points(v.state.UnstagedShare) * 10 }, MinSize: areaMinHeight,
						Style: core.Style{MinWidth: core.Pt(0)}, Children: []core.Node{v.areaList(cx, p, AreaUnstaged)}},
					{Size: func() core.Points { return core.Points(100-v.state.UnstagedShare) * 10 }, MinSize: areaMinHeight,
						Style: core.Style{MinWidth: core.Pt(0)}, Children: []core.Node{v.areaList(cx, p, AreaStaged)}},
				}}
			node = core.View{Style: ui.FillRest, Children: []core.Node{lists, hairline(cx), v.commitBox(cx, p)}}
		})
		return node
	})
}

// fileList is the tree of area's files. empty explains a list of a
// commit's or browsed files without any.
func (v *View) fileList(cx *core.Scope, p *filePane, area Area, empty string) core.Node {
	l := &p.lists[area]
	l.selection = ui.NewSelection(cx, area != AreaAll)
	l.ref = &core.Ref{}
	cx.Cleanup(func() { l.selection, l.ref = nil, nil })
	if p.selected != "" && keyArea(p.selected) == area {
		l.selection.Set(p.selected)
	}
	if area != AreaAll {
		v.stagingKeys(cx, p, area)
	}
	message := core.NewMemo(cx, func() string {
		v.track()
		switch {
		case area != AreaAll:
		case !p.loaded:
			return v.text("loading_changes")
		case p.err != "":
			return p.err
		case len(p.changes.Files) == 0:
			return empty
		}
		return ""
	})
	tree := ui.Tree{Label: v.text("files"), Selection: l.selection, Ref: l.ref, TestID: fmt.Sprint("files-", area), EstimatedSize: 26,
		Roots: func() []any {
			v.track()
			var keys []any
			for _, key := range p.roots(area) {
				keys = append(keys, key)
			}
			return keys
		},
		Children: func(key any) []any {
			v.track()
			var keys []any
			for _, k := range p.tree.children(key.(string)) {
				keys = append(keys, k)
			}
			return keys
		},
		Expanded: func(key any) bool { v.track(); return p.open[key.(string)] },
		OnExpand: func(key any, open bool) {
			p.open[key.(string)] = open
			v.invalidate()
		},
		RowLabel: func(key any) string {
			v.track()
			if n := p.tree.nodes[key.(string)]; n != nil {
				return n.name
			}
			return ""
		},
		OnActivate: func(key any) { v.submitFile(p, area, key.(string)) },
		Row: func(cx *core.Scope, item ui.TreeItem) core.Node {
			return v.fileRow(cx, p, area, func() string { k, _ := item.Key().(string); return k })
		},
		Style: ui.FillRest}
	// Choosing a file shows it; the other area's list lets go of its rows.
	cx.Effect(func() {
		key, ok := l.selection.Cursor().(string)
		if !ok || !l.selection.Has(key) {
			return
		}
		cx.Untrack(func() {
			for j := range p.lists {
				if Area(j) != area && p.lists[j].selection != nil {
					p.lists[j].selection.Clear()
				}
			}
			if p.tree.children(key) == nil {
				v.selectFile(p, key)
			}
		})
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		m := message.Get()
		if m != "" {
			return core.View{Style: core.Style{Padding: core.Symmetric(8, 18)}, Children: []core.Node{muted(cx, m, 13)}}
		}
		return tree
	})
}

// fileRow is a file's or directory's row in a pane's tree: a changed file
// with its status and changed lines, a browsed one with its icon.
func (v *View) fileRow(cx *core.Scope, p *filePane, area Area, key func() string) core.Node {
	colors := ui.ColorsOf(cx)
	node := func() *changeNode {
		v.track()
		if n := p.tree.nodes[key()]; n != nil {
			return n
		}
		return &changeNode{}
	}
	look := core.NewMemo(cx, func() string {
		n := node()
		return fmt.Sprint(n.name, "\x00", n.children != nil, "\x00", n.file.Status, n.file.Added, ",", n.file.Deleted, "\x00", n.file.OldPath)
	})
	content := core.Dynamic(func(cx *core.Scope) core.Node {
		look.Get()
		var out core.Node
		cx.Untrack(func() {
			n := node()
			if p.browse && n.children == nil {
				out = row(6, fileIcon(cx, n.name, 14), line(n.name, 13, ui.Regular, colors.Text))
				return
			}
			r := changeTreeRow(cx, n.name, n.file.Status, n.file.Added, n.file.Deleted, n.children != nil)
			if n.file.Status == 'R' {
				out = ui.Tooltip{Text: n.file.OldPath + " → " + n.file.Path, Trigger: r}
				return
			}
			out = r
		})
		return out
	})
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		OnContextMenu: func(e core.ContextMenuEvent) {
			k := key()
			if area != AreaAll {
				v.popup(cx, e.PagePosition, v.filesMenu(cx, p, area, k))
			} else {
				v.popup(cx, e.PagePosition, v.allFilesMenu(cx, p, area, k))
			}
		},
		Children: []core.Node{content}}
}

// fileContent names the selected file above its diff or contents, or says
// why it cannot show one.
func (v *View) fileContent(cx *core.Scope, p *filePane) core.Node {
	state := core.NewMemo(cx, func() string {
		v.track()
		switch {
		case p.compared:
			return fmt.Sprint("diff:", fileKey(p.file))
		case p.text != nil:
			return fmt.Sprint("text:", fileKey(p.file), p.file.Status == 'U')
		case p.preview != nil:
			return fmt.Sprint("preview:", fileKey(p.file), p.version, v.state.ImageDiffSwipe)
		case p.note != "":
			return "note:" + p.note
		case p.fileLoading || p.loading && !p.loaded:
			return "loading"
		case p.loaded && p.err == "" && len(p.changes.Files) > 0:
			return "choose"
		}
		return ""
	})
	header := core.Show{When: func() bool { v.track(); return p.path != "" }, Then: func(cx *core.Scope) core.Node { return v.fileHeader(cx, p) }}
	body := core.Dynamic(func(cx *core.Scope) core.Node {
		s := state.Get()
		var node core.Node
		cx.Untrack(func() {
			switch {
			case strings.HasPrefix(s, "diff:"):
				node = v.diffView(cx, p)
			case strings.HasPrefix(s, "text:"):
				node = v.textView(cx, p)
			case strings.HasPrefix(s, "preview:"):
				node = v.imageComparison(cx, p.preview, !p.browse)
			case strings.HasPrefix(s, "note:"):
				node = centered(muted(cx, p.note, 13))
			case s == "loading":
				node = centered(spinner(24))
			case s == "choose":
				message := v.text("choose_changed_file")
				if p.browse {
					message = v.text("choose_file")
				}
				node = centered(muted(cx, message, 13))
			}
		})
		return node
	})
	return core.View{Style: ui.FillRest, Children: []core.Node{header, body}}
}

// diffView compares the shown file's versions, its changes and selected
// lines staged, unstaged or discarded when it is a worktree's.
func (v *View) diffView(cx *core.Scope, p *filePane) core.Node {
	ref := &diff.Ref{}
	p.diffRef = ref
	cx.Cleanup(func() {
		if p.diffRef == ref {
			p.diffRef = nil
		}
	})
	cx.OnKeyWith("mod+up", core.KeyOptions{When: core.KeyNotEditing}, func() {
		ref.PreviousHunk()
	})
	cx.OnKeyWith("mod+down", core.KeyOptions{When: core.KeyNotEditing}, func() {
		ref.NextHunk()
	})
	view := uidiff.View{Ref: ref, Selectable: true, TestID: "diff", Language: p.file.Path,
		UnifiedFunc: func() bool { v.track(); return !v.state.DiffSideBySide },
		OldValue: func() string {
			v.track()
			if v.state.DiffIgnoreWhitespace {
				return string(ignoreWhitespaceBefore(p.before, p.after))
			}
			return string(p.before)
		},
		NewValue: func() string { v.track(); return string(p.after) },
		Style:    ui.FillRest}
	if p.file.Area != AreaAll {
		view.RenderRegionActions = func(cx *core.Scope, r diff.Region) core.Node { return v.regionActions(cx, p, r) }
	}
	type diffOpts struct {
		wrap    bool
		context int
	}
	opts := core.NewMemo(cx, func() diffOpts {
		v.track()
		return diffOpts{wrap: v.state.DiffWrap, context: v.state.DiffContextLines}
	})
	return core.View{
		TestID:        "diff-pane",
		Style:         ui.FillRest,
		OnContextMenu: v.menuOn(cx, func() []core.MenuItem { return v.diffPaneMenu(cx, p) }),
		Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			o := opts.Get()
			cur := view
			cur.SoftWrap = o.wrap
			if o.context < 0 {
				cur.ExpandAll = true
				cur.ContextLines = 0
			} else {
				cur.ExpandAll = false
				if o.context == 0 {
					cur.ContextLines = 3
				} else {
					cur.ContextLines = o.context
				}
			}
			return cur
		})},
	}
}

// diffPaneMenu builds the context menu for the Diff view, Text view, and File
// Header: file actions, diff view options, and Copy submenu.
func (v *View) diffPaneMenu(cx *core.Scope, p *filePane) []core.MenuItem {
	if p == nil || p.file.Path == "" {
		return nil
	}
	f := p.file
	files := []FileChange{f}
	g := &menuGroups{}
	if !v.opts.ReadOnly && p == v.current && f.Area != AreaAll {
		can := v.canStage()
		if f.Area == AreaStaged {
			g.shortcut(v.text("unstage_change"), "mod+shift+s", !can, func() { v.stageFiles(f.Area, files) })
		} else {
			g.shortcut(v.text("stage_change"), "mod+s", !can, func() { v.stageFiles(f.Area, files) })
			discardLabel := v.text("discard_changes")
			if allUntracked(files) {
				discardLabel = v.textf("delete_untracked", map[string]any{"Count": 1})
			}
			g.shortcut(discardLabel, "mod+shift+d", !can, func() { v.askDiscard(files) })
		}
		g.group()
	}
	v.fileOpenActions(g, p, files, "", false, !p.browse)
	g.group()
	v.fileHistoryActions(g, p, files, "", false)
	if p.compared || p.text != nil {
		g.group()
		if p.compared {
			g.check(v.text("diff_inline"), !v.state.DiffSideBySide, false, func() {
				if v.state.DiffSideBySide {
					v.state.DiffSideBySide = false
					v.saveState()
					v.invalidate()
				}
			})
			g.check(v.text("diff_split"), v.state.DiffSideBySide, false, func() {
				if !v.state.DiffSideBySide {
					v.state.DiffSideBySide = true
					v.saveState()
					v.invalidate()
				}
			})
			g.check(v.text("diff_ignore_whitespace"), v.state.DiffIgnoreWhitespace, false, func() {
				v.state.DiffIgnoreWhitespace = !v.state.DiffIgnoreWhitespace
				v.saveState()
				v.invalidate()
			})
		}
		g.check(v.text("wrap_lines"), v.state.DiffWrap, false, func() {
			v.state.DiffWrap = !v.state.DiffWrap
			v.saveState()
			v.invalidate()
		})
		if p.compared {
			cur := v.state.DiffContextLines
			if cur == 0 {
				cur = 3
			}
			var ctxItems []core.MenuItem
			for _, opt := range []struct {
				lines int
				label string
			}{
				{3, v.text("diff_context_3")},
				{6, v.text("diff_context_6")},
				{12, v.text("diff_context_12")},
				{-1, v.text("diff_context_full")},
			} {
				lines := opt.lines
				ctxItems = append(ctxItems, core.MenuItem{
					Label:     opt.label,
					Checkable: true,
					Checked:   cur == lines,
					OnSelect:  func() { v.setDiffContext(lines) },
				})
			}
			g.submenu(v.text("diff_context"), false, ctxItems)
		}
	}
	g.group()
	v.flatCopyFileActions(cx, g, p, files, "")
	return g.items
}

// textView shows a browsed file's contents, or a conflicted file's with
// Git's markers under a hint.
func (v *View) textView(cx *core.Scope, p *filePane) core.Node {
	colors := ui.ColorsOf(cx)
	text := ""
	if p.text != nil {
		text = *p.text
	}
	view := uidiff.View{OldValue: func() string { return text }, NewValue: func() string { return text }, ExpandAll: true, Unified: true,
		Selectable: true, SoftWrap: v.state.DiffWrap, Language: p.file.Path, TestID: "file-text", Style: ui.FillRest}
	if p.file.Status != 'U' {
		return core.View{
			TestID:        "file-text-pane",
			Style:         ui.FillRest,
			OnContextMenu: v.menuOn(cx, func() []core.MenuItem { return v.diffPaneMenu(cx, p) }),
			Children:      []core.Node{view},
		}
	}
	hintLabel := line(v.text("conflict_hint"), 12, ui.Regular, colors.Muted)
	hintLabel.Style.FlexGrow = 1
	hintChildren := []core.Node{
		hintLabel,
		ui.Button{Text: v.text("resolve_conflicts_btn"), Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "resolve-conflicts-btn",
			Disabled: v.is(func() bool { return !v.canStage() }),
			OnPress:  func() { v.openConflictResolver(p.changes.Top, p.file.Path) }},
	}
	if v.opts.OpenExternalMerge != nil {
		hintChildren = append(hintChildren, ui.Button{
			Text: v.text("open_external_merge"), Icon: lucide.ExternalLink, Variant: ui.ButtonSecondary, Size: ui.SizeSmall,
			TestID: "external-merge-btn",
			OnPress: func() {
				v.launchExternalMerge(p.changes.Top, p.file.Path)
			},
		})
	}
	hint := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8), FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style { return core.Style{Background: ui.Alpha(colors.Warn(), 0.08)} },
		Children:  hintChildren}
	return core.View{
		TestID:        "file-text-pane",
		Style:         ui.FillRest,
		OnContextMenu: v.menuOn(cx, func() []core.MenuItem { return v.diffPaneMenu(cx, p) }),
		Children:      []core.Node{hint, view},
	}
}

// diffContextLabel returns the short label for the active context line setting.
func (v *View) diffContextLabel() string {
	switch v.state.DiffContextLines {
	case -1:
		return v.text("diff_context_all")
	case 6:
		return "6"
	case 12:
		return "12"
	default:
		return "3"
	}
}

// setDiffContext persists the chosen diff context setting.
func (v *View) setDiffContext(lines int) {
	if lines == 3 {
		lines = 0
	}
	if v.state.DiffContextLines == lines {
		return
	}
	v.state.DiffContextLines = lines
	v.saveState()
	v.invalidate()
}

// fileHeader names the selected file, whose path can be selected and
// copied, and offers diff layout, context, whitespace, hunk navigation,
// image comparison and line-wrapping controls.
func (v *View) fileHeader(cx *core.Scope, p *filePane) core.Node {
	colors := ui.ColorsOf(cx)
	name := core.Text{ContentFunc: func() string { v.track(); return p.path }, MaxLines: 1, Selectable: core.SelectableOn,
		Style: core.Style{FontSize: 13, FontWeight: ui.Bold, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: textStyle(colors.Text)}
	diffControls := core.Show{When: func() bool { v.track(); return p.compared }, Then: func(cx *core.Scope) core.Node {
		prevHunk := v.iconButton(v.text("diff_prev_hunk"), lucide.ChevronUp, 26, nil, nil, func() {
			if p.diffRef != nil {
				p.diffRef.PreviousHunk()
			}
		}, "diff-prev-hunk")
		nextHunk := v.iconButton(v.text("diff_next_hunk"), lucide.ChevronDown, 26, nil, nil, func() {
			if p.diffRef != nil {
				p.diffRef.NextHunk()
			}
		}, "diff-next-hunk")
		contextBtn := base.Button{Label: v.text("diff_context"), TestID: "diff-context",
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3, Height: core.Pt(26),
				Padding: core.Symmetric(0, 7), CornerRadius: 6, BorderWidth: 1, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				return core.Style{BorderColor: colors.Border(), Hover: &core.Style{Background: colors.Hover()}, Active: &core.Style{Background: colors.Pressed()}}
			},
			OnPress: func(e core.PressEvent) {
				cur := v.state.DiffContextLines
				if cur == 0 {
					cur = 3
				}
				g := &menuGroups{}
				for _, opt := range []struct {
					lines int
					label string
				}{
					{3, v.text("diff_context_3")},
					{6, v.text("diff_context_6")},
					{12, v.text("diff_context_12")},
					{-1, v.text("diff_context_full")},
				} {
					lines := opt.lines
					g.check(opt.label, cur == lines, false, func() { v.setDiffContext(lines) })
				}
				v.popup(cx, e.PagePosition, g.items)
			},
			Children: []core.Node{
				tintedIcon(lucide.UnfoldVertical, 13, colors.Muted),
				core.Text{ContentFunc: func() string { v.track(); return v.diffContextLabel() }, MaxLines: 1,
					Style: core.Style{FontSize: 11.5}, StyleFunc: textStyle(colors.Text)},
			}}
		ignoreWS := v.iconButton(v.text("diff_ignore_whitespace"), lucide.Space, 26,
			func() bool { v.track(); return v.state.DiffIgnoreWhitespace }, nil, func() {
				v.state.DiffIgnoreWhitespace = !v.state.DiffIgnoreWhitespace
				v.saveState()
				v.invalidate()
			}, "diff-ignore-ws")
		inlineBtn := v.iconButton(v.text("diff_inline"), lucide.Rows2, 26,
			func() bool { v.track(); return !v.state.DiffSideBySide }, nil, func() {
				if v.state.DiffSideBySide {
					v.state.DiffSideBySide = false
					v.saveState()
					v.invalidate()
				}
			}, "diff-inline")
		splitBtn := v.iconButton(v.text("diff_split"), lucide.Columns2, 26,
			func() bool { v.track(); return v.state.DiffSideBySide }, nil, func() {
				if !v.state.DiffSideBySide {
					v.state.DiffSideBySide = true
					v.saveState()
					v.invalidate()
				}
			}, "diff-split")
		controls := []core.Node{prevHunk, nextHunk, contextBtn, ignoreWS, inlineBtn, splitBtn}
		if v.opts.OpenExternalDiff != nil {
			controls = append(controls, v.iconButton(v.text("open_external_diff"), lucide.ExternalLink, 26, nil, nil, func() {
				v.launchExternalDiff(p, p.file)
			}, "diff-external"))
		}
		r := row(2, controls...)
		r.Style.FlexShrink = core.NoShrink
		return r
	}}
	imageControls := core.Show{When: func() bool { v.track(); return !p.browse && p.preview != nil && p.preview.hasBoth() }, Then: func(cx *core.Scope) core.Node {
		sideBtn := v.iconButton(v.text("image_side_by_side"), lucide.Columns2, 26,
			func() bool { v.track(); return !v.state.ImageDiffSwipe }, nil, func() {
				if v.state.ImageDiffSwipe {
					v.state.ImageDiffSwipe = false
					v.saveState()
					v.invalidate()
				}
			}, "image-side-by-side")
		swipeBtn := v.iconButton(v.text("image_swipe"), lucide.SlidersHorizontal, 26,
			func() bool { v.track(); return v.state.ImageDiffSwipe }, nil, func() {
				if !v.state.ImageDiffSwipe {
					v.state.ImageDiffSwipe = true
					v.saveState()
					v.invalidate()
				}
			}, "image-swipe")
		r := row(2, sideBtn, swipeBtn)
		r.Style.FlexShrink = core.NoShrink
		return r
	}}
	wrap := core.Show{When: func() bool { v.track(); return p.compared || p.text != nil }, Then: func(cx *core.Scope) core.Node {
		return v.iconButton(v.text("wrap_lines"), lucide.TextWrap, 26, func() bool { v.track(); return v.state.DiffWrap }, nil, func() {
			v.state.DiffWrap = !v.state.DiffWrap
			v.saveState()
			v.invalidate()
		}, "wrap-lines")
	}}
	bar := row(6, name, diffControls, imageControls, wrap)
	bar.TestID = "file-header"
	bar.OnContextMenu = v.menuOn(cx, func() []core.MenuItem { return v.diffPaneMenu(cx, p) })
	bar.Style.Height, bar.Style.FlexShrink, bar.Style.Padding = core.Pt(36), core.NoShrink, core.Edges{Left: 12, Right: 8}
	return core.Group{bar, hairline(cx)}
}

// imageComparison shows an image's versions side by side or with a draggable
// swipe curtain when both versions exist and Swipe mode is enabled.
func (v *View) imageComparison(cx *core.Scope, p *imagePreview, labels bool) core.Node {
	colors := ui.ColorsOf(cx)
	pictureOf := func(side previewImage, label string) core.Node {
		if side.svg != nil {
			return core.Icon{SVG: side.svg, Label: label, Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)}}
		}
		return core.Image{Source: core.ImageSource{Data: side.data}, ResizeMode: core.Contain, Label: label,
			Style: core.Style{Width: core.Pct(100), Height: core.Pct(100), MaxWidth: core.Pt(core.Points(side.width)), MaxHeight: core.Pt(core.Points(side.height))}}
	}
	if labels && p.hasBoth() && v.state.ImageDiffSwipe {
		pos := core.NewSignal[float32](cx, 50)
		w := max(p.before.width, p.after.width)
		h := max(p.before.height, p.after.height)
		ratio := float32(3.0 / 2)
		if w > 0 && h > 0 {
			ratio = min(max(float32(w)/float32(h), 0.3), 4.0)
		}
		sideFrame := func(side previewImage, label string) core.Node {
			return core.View{Style: core.Style{Width: core.Pct(100), Height: core.Pct(100), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(8)},
				StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} },
				Children:  []core.Node{pictureOf(side, label)}}
		}
		compare := ui.ImageCompare{
			Before:      sideFrame(p.before, v.text("image_before")),
			After:       sideFrame(p.after, v.text("image_after")),
			Position:    pos.Get,
			OnChange:    pos.Set,
			BeforeLabel: v.text("image_before"),
			AfterLabel:  v.text("image_after"),
			Label:       v.text("image_swipe"),
			AspectRatio: ratio,
			TestID:      "image-compare",
			Style:       core.Style{Width: core.Pct(100), MaxHeight: core.Pct(100)},
		}
		return core.View{Style: ui.FillRest.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(12)}), Children: []core.Node{compare}}
	}
	var sides []core.Node
	for _, side := range []struct {
		label string
		image previewImage
	}{{v.text("image_before"), p.before}, {v.text("image_after"), p.after}} {
		if side.image.data == nil && side.image.svg == nil {
			continue
		}
		var title core.Node = core.Spacer()
		if labels {
			t := line(side.label, 12, ui.Bold, colors.Text)
			t.Style.FlexGrow = 1
			title = t
		}
		size := line(fmt.Sprintf("%d × %d", side.image.width, side.image.height), 12, ui.Regular, colors.Muted)
		size.Style.FlexShrink = core.NoShrink
		picture := pictureOf(side.image, side.label)
		frame := core.View{Style: ui.FillRest.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(8), CornerRadius: 8}),
			StyleFunc: func() core.Style { return core.Style{Background: ui.Alpha(colors.Text(), 0.04)} },
			Children:  []core.Node{picture}}
		sides = append(sides, core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), MinHeight: core.Pt(0), Gap: 4},
			Children: []core.Node{row(8, title, size), frame}})
	}
	return core.View{Style: ui.FillRest.Merge(core.Style{Direction: core.Row, Gap: 12, Padding: core.All(12)}), Children: sides}
}

// chosenKeys lists the keys of the rows of area's list that a menu or
// shortcut acts on: the chosen rows when key is one of them or empty, and
// otherwise key's row.
func (p *filePane) chosenKeys(area Area, key string) []string {
	s := p.lists[area].selection
	if key != "" && (s == nil || !s.Has(key)) {
		return []string{key}
	}
	var keys []string
	if s != nil {
		for _, k := range s.Keys() {
			keys = append(keys, k.(string))
		}
	}
	if len(keys) == 0 && key != "" {
		keys = []string{key}
	}
	return keys
}

// chosenFiles lists the files of the rows of area's list that a menu or
// shortcut acts on, a directory's with it.
func (p *filePane) chosenFiles(area Area, key string) []FileChange {
	var files []FileChange
	seen := map[string]bool{}
	var add func(string)
	add = func(key string) {
		n := p.tree.nodes[key]
		switch {
		case n == nil:
		case n.children != nil:
			for _, child := range n.children {
				add(child)
			}
		case !seen[key]:
			seen[key] = true
			files = append(files, n.file)
		}
	}
	for _, key := range p.chosenKeys(area, key) {
		add(key)
	}
	slices.SortFunc(files, func(a, b FileChange) int { return strings.Compare(a.Path, b.Path) })
	return files
}
