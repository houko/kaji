package gitview

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// submoduleAddDialog asks for a repository URL and optional path to add a
// submodule.
type submoduleAddDialog struct {
	open    bool
	url     string
	relPath string
}

// submoduleRemoveDialog confirms removing a submodule.
type submoduleRemoveDialog struct {
	open    bool
	relPath string
}

// filterSubmodules keeps submodules whose path or URL contains query.
func filterSubmodules(list []Submodule, query string) []Submodule {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return list
	}
	var kept []Submodule
	for _, s := range list {
		if strings.Contains(strings.ToLower(s.Path), query) || strings.Contains(strings.ToLower(s.URL), query) {
			kept = append(kept, s)
		}
	}
	return kept
}

// submoduleGroupMenu is the Submodules heading's context menu.
func (v *View) submoduleGroupMenu() []core.MenuItem {
	if v.opts.ReadOnly {
		return nil
	}
	can := v.canSync()
	g := &menuGroups{}
	g.item(v.text("submodule_add"), !can, v.openAddSubmodule)
	g.group()
	g.item(v.text("submodule_init_all"), !can, func() { v.initSubmodule("") })
	g.item(v.text("submodule_update_all"), !can, func() { v.updateSubmodule("") })
	g.item(v.text("submodule_sync_all"), !can, func() { v.syncSubmodule("") })
	return g.items
}

// submoduleRows renders rows for the repository's submodules in the Refs pane.
func (v *View) submoduleRows(cx *core.Scope, list []Submodule) []core.Node {
	var rows []core.Node
	for _, s := range list {
		sub := s
		id := "submodules/" + sub.Path
		label := sub.Path
		switch sub.State {
		case SubmoduleUninitialized:
			label += " (−)"
		case SubmoduleModified:
			label += " (+)"
		case SubmoduleConflict:
			label += " (!)"
		}
		tip := sub.Path
		if sub.URL != "" {
			tip += "\n" + sub.URL
		}
		if sub.Commit != "" {
			short := sub.Commit
			if len(short) > 7 {
				short = short[:7]
			}
			tip += "\n" + short
		}
		fullPath := v.git.join(v.path, sub.Path)
		openRepo := func() {
			if v.opts.OpenRepository != nil {
				v.opts.OpenRepository(fullPath)
			}
		}
		menu := func() []core.MenuItem { return v.submoduleMenu(cx, sub, fullPath) }
		rows = append(rows, v.treeItem(cx, label, tip, 0,
			func() bool { return false }, nil, nil, openRepo, menu, "ref-"+id))
	}
	return rows
}

// submoduleMenu is a submodule row's context menu.
func (v *View) submoduleMenu(cx *core.Scope, sub Submodule, fullPath string) []core.MenuItem {
	can := v.canSync()
	uninit := sub.State == SubmoduleUninitialized
	g := &menuGroups{}
	if v.opts.OpenRepository != nil {
		g.item(v.text("submodule_open"), uninit, func() { v.opts.OpenRepository(fullPath) })
	}
	if v.opts.OpenFile != nil {
		g.item(v.text("open_folder"), false, func() {
			go func() {
				if err := v.opts.OpenFile(fullPath); err != nil {
					v.showFileActionError(v.text("open_folder_failed"), err)
				}
			}()
		})
	}
	if v.opts.RevealFile != nil {
		g.item(v.text("show_in_file_manager"), false, func() { go v.opts.RevealFile(fullPath) })
	}
	if v.opts.OpenInTerminal != nil {
		g.item(v.text("open_in_terminal"), false, func() { go v.opts.OpenInTerminal(fullPath) })
	}
	if v.opts.OpenInEditor != nil {
		g.item(v.text("open_in_editor"), false, func() { go v.opts.OpenInEditor(fullPath) })
	}
	if repo, ok := hostingRepoForURL(sub.URL); ok {
		g.group()
		g.item(v.viewOnProviderLabel(repo), false, func() { v.openURL(cx, repo.HomeURL()) })
	}
	if !v.opts.ReadOnly {
		g.group()
		g.item(v.text("submodule_init"), !can, func() { v.initSubmodule(sub.Path) })
		g.item(v.text("submodule_update"), !can, func() { v.updateSubmodule(sub.Path) })
		g.item(v.text("submodule_sync"), !can, func() { v.syncSubmodule(sub.Path) })
		g.group()
		g.item(v.text("submodule_remove"), !can, func() { v.openRemoveSubmodule(sub.Path) })
	}
	g.group()
	copyItems := []core.MenuItem{
		{Label: v.text("submodule_copy_path"), OnSelect: func() { cx.SetClipboard(sub.Path) }},
		{Label: v.text("copy_full_path"), OnSelect: func() { cx.SetClipboard(fullPath) }},
	}
	if sub.URL != "" {
		copyItems = append(copyItems, core.MenuItem{Label: v.text("remote_copy"), OnSelect: func() { cx.SetClipboard(sub.URL) }})
	}
	if sub.Commit != "" {
		copyItems = append(copyItems, core.MenuItem{Label: v.text("copy_commit_sha"), OnSelect: func() { cx.SetClipboard(sub.Commit) }})
	}
	g.submenu(v.text("copy_menu"), false, copyItems)
	return g.items
}

func (v *View) openAddSubmodule() {
	if !v.canSync() {
		return
	}
	v.submoduleAdd = submoduleAddDialog{open: true}
	v.invalidate()
}

func (v *View) openRemoveSubmodule(relPath string) {
	if !v.canSync() {
		return
	}
	v.submoduleRemove = submoduleRemoveDialog{open: true, relPath: relPath}
	v.invalidate()
}

func (v *View) initSubmodule(relPath string) {
	v.run(opSubmodule, v.text("submodule_failed"), func(git Git, path string) error {
		return git.SubmoduleInit(path, relPath)
	})
}

func (v *View) updateSubmodule(relPath string) {
	v.run(opSubmodule, v.text("submodule_failed"), func(git Git, path string) error {
		return git.SubmoduleUpdate(path, relPath)
	})
}

func (v *View) syncSubmodule(relPath string) {
	v.run(opSubmodule, v.text("submodule_failed"), func(git Git, path string) error {
		return git.SubmoduleSync(path, relPath)
	})
}

// submoduleAddDialogView asks for URL and path and runs git submodule add.
func (v *View) submoduleAddDialogView(cx *core.Scope) core.Node {
	d := &v.submoduleAdd
	ready := func() bool { return v.canSync() && strings.TrimSpace(d.url) != "" }
	run := func() {
		url, rel := strings.TrimSpace(d.url), strings.TrimSpace(d.relPath)
		if url == "" {
			return
		}
		d.open = false
		v.run(opSubmodule, v.text("submodule_add_failed"), func(git Git, path string) error {
			return git.SubmoduleAdd(path, url, rel)
		})
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 460, testID: "submodule-add-dialog",
		title:       func() string { return v.text("submodule_add_title") },
		description: func() string { return v.text("submodule_add_description") },
		body: func(cx *core.Scope) []core.Node {
			return []core.Node{
				formField(cx, remoteLabelWidth, v.text("submodule_url"), nil,
					v.textField(&d.url, v.text("submodule_url"), "https://github.com/owner/repo.git", true, nil, "submodule-url")),
				formField(cx, remoteLabelWidth, v.text("submodule_path"), nil,
					v.textField(&d.relPath, v.text("submodule_path"), v.text("submodule_path_placeholder"), false, func() {
						if ready() {
							run()
						}
					}, "submodule-path")),
			}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("submodule_add_confirm"), ready, run, "confirm")}
		},
		confirm: func() {
			if ready() {
				run()
			}
		}})
}

// submoduleRemoveDialogView confirms deinitializing and removing a submodule.
func (v *View) submoduleRemoveDialogView(cx *core.Scope) core.Node {
	d := &v.submoduleRemove
	run := func() {
		rel := d.relPath
		d.open = false
		v.run(opSubmodule, v.text("submodule_remove_failed"), func(git Git, path string) error {
			return git.SubmoduleRemove(path, rel)
		})
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, alert: true, testID: "submodule-remove-dialog",
		title:       func() string { return v.textf("submodule_remove_title", map[string]any{"Path": d.relPath}) },
		description: func() string { return v.text("submodule_remove_message") },
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("submodule_remove_confirm"), v.canSync, run, "confirm")}
		}})
}
