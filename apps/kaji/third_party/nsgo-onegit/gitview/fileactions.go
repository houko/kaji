package gitview

import (
	"errors"
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo-onegit/gitview/host"
	"github.com/nsgo-dev/nsgo/core"
)

// opRestore is the Git write resetting a file to a commit's version.
const opRestore = "restore"

// isUntrackedFile reports whether f has no Git history yet (untracked in
// working tree or an untracked addition inside a stash).
func (v *View) isUntrackedFile(p *filePane, f FileChange) bool {
	if f.Status == 'A' && p.changes.To == "" && f.Area == AreaUnstaged {
		return true
	}
	if p == v.stashFiles && f.Status == 'A' && f.Commit != "" {
		return true
	}
	return false
}

// fileOpenActions adds Open File/Folder, Show in File Manager, optional Save as…,
// and configured external Editor / Diff / Terminal actions.
func (v *View) fileOpenActions(g *menuGroups, p *filePane, files []FileChange, dir string, includeSaveAs, includeExternalDiff bool) {
	one := len(files) == 1 && dir == ""
	openable := dir != "" || one
	if v.opts.OpenFile != nil {
		label := v.text("open_file")
		if dir != "" {
			label = v.text("open_folder")
		}
		g.item(label, !openable, func() {
			if dir == "" {
				v.openFile(p, files[0])
			} else {
				v.openFolder(p, dir)
			}
		})
	}
	if v.opts.RevealFile != nil {
		g.item(v.text("show_in_file_manager"), !openable, func() {
			if dir == "" {
				v.revealPath(p.changes.Top, files[0].Path)
			} else {
				v.revealPath(p.changes.Top, dir)
			}
		})
	}
	if includeSaveAs && one {
		g.item(v.text("save_file_as"), false, func() { v.saveFileChange(p, files[0]) })
	}
	if v.opts.OpenInEditor != nil {
		g.item(v.text("open_in_editor"), !openable, func() {
			if dir == "" {
				v.openFileInEditor(p, files[0])
			} else {
				git, top := v.git, p.changes.Top
				go func() { v.opts.OpenInEditor(git.worktreePath(top, dir)) }()
			}
		})
	}
	if includeExternalDiff && one && v.opts.OpenExternalDiff != nil && files[0].Status != 'U' {
		g.item(v.text("open_external_diff"), false, func() { v.launchExternalDiff(p, files[0]) })
	}
	if dir != "" && v.opts.OpenInTerminal != nil {
		g.item(v.text("open_in_terminal"), false, func() {
			git, top := v.git, p.changes.Top
			go func() { v.opts.OpenInTerminal(git.worktreePath(top, dir)) }()
		})
	}
}

// fileHistoryActions adds optional Show in Files, File History…, Blame…, or
// Folder History… for the row the menu opened on.
func (v *View) fileHistoryActions(g *menuGroups, p *filePane, files []FileChange, dir string, includeShowInFiles bool) {
	one := len(files) == 1 && dir == ""
	if one {
		untracked := v.isUntrackedFile(p, files[0])
		if includeShowInFiles && files[0].Status != 'D' {
			g.item(v.text("show_in_files"), false, func() { v.showInFiles(files[0].Path) })
		}
		g.item(v.text("file_history"), untracked, func() { v.openFileHistory(p, files[0]) })
		blame := files[0].Status != 'D' && !untracked && (files[0].Status != 'A' || p.changes.To != "")
		g.item(v.text("blame"), !blame, func() { v.openBlame(p, files[0]) })
	} else if dir != "" {
		g.item(v.text("folder_history"), false, func() { v.openFolderHistory(dir) })
	}
}

// flatCopyFileActions adds flat Copy Relative Path / Copy Full Path items for
// files or a directory (copying the directory's own path, not its children).
func (v *View) flatCopyFileActions(cx *core.Scope, g *menuGroups, p *filePane, files []FileChange, dir string) {
	top := p.changes.Top
	if top == "" {
		top = v.path
	}
	if dir != "" {
		cleanDir := strings.TrimSuffix(dir, "/")
		g.item(v.text("copy_relative_path"), false, func() { cx.SetClipboard(cleanDir) })
		g.item(v.text("copy_full_path"), false, func() { cx.SetClipboard(v.git.join(top, cleanDir)) })
		return
	}
	if len(files) == 0 {
		return
	}
	args := map[string]any{"Count": len(files)}
	g.item(v.textf("copy_relative_paths", args), false, func() {
		out := make([]string, len(files))
		for i, f := range files {
			out[i] = f.Path
		}
		cx.SetClipboard(strings.Join(out, "\n"))
	})
	g.item(v.textf("copy_full_paths", args), false, func() {
		out := make([]string, len(files))
		for i, f := range files {
			out[i] = v.git.join(top, f.Path)
		}
		cx.SetClipboard(strings.Join(out, "\n"))
	})
}

// setFilePaneExpanded expands or collapses every directory node in p for area.
func (v *View) setFilePaneExpanded(p *filePane, area Area, open bool) {
	if p == nil {
		return
	}
	prefix := areaKeys[area]
	for k, n := range p.tree.nodes {
		if n.children != nil && strings.HasPrefix(k, prefix) {
			p.open[k] = open
		}
	}
	v.invalidate()
}

// allFilesMenu is the menu of a file or folder in a commit's, stash's,
// compare's or browsed set of files, kept crisp and Fork-aligned.
func (v *View) allFilesMenu(cx *core.Scope, p *filePane, area Area, key string) []core.MenuItem {
	files, dir := p.chosenFiles(area, key), p.rowDir(key)
	one := len(files) == 1 && dir == ""
	g := &menuGroups{}
	// 1. Open / Reveal / Save as… / External tools.
	v.fileOpenActions(g, p, files, dir, true, !p.browse)
	// 2. Reset File to / Apply File from Stash.
	if !v.opts.ReadOnly {
		switch p {
		case v.history.changes:
			g.group()
			v.restoreItems(g, v.history.selected, files, dir, false)
		case v.history.files:
			g.group()
			v.restoreItems(g, v.history.selected, files, dir, true)
		case v.stashFiles:
			if one && v.stash != "" {
				f := files[0]
				g.group()
				g.item(v.text("stash_apply_file"), !v.canSync(), func() { v.applyStashFile(v.stash, f) })
			}
		case v.compare.files:
			g.group()
			v.compareRestoreItems(g, files, dir)
		}
	}
	// 3. Show in Files (Changes only) / File History… / Blame….
	g.group()
	v.fileHistoryActions(g, p, files, dir, p == v.history.changes)
	// 4. LFS lock/unlock when repo uses LFS.
	if !v.opts.ReadOnly && one && dir == "" && v.repo.usesLFS {
		g.group()
		g.item(v.text("lfs_lock_file"), !v.canSync(), func() { v.lfsLockFile(files[0].Path) })
		g.item(v.text("lfs_unlock_file"), !v.canSync(), func() { v.lfsUnlockFile(files[0].Path, false) })
	}
	// 5. Flat Copy + Custom Commands.
	if len(files) > 0 || dir != "" {
		g.group()
		v.flatCopyFileActions(cx, g, p, files, dir)
		if len(files) > 0 {
			v.customFileCommandItems(g, files)
		}
	}
	return g.items
}

// restoreItems adds a submenu (or direct item on Files tab) resetting one or
// more files or a directory to its state at or before commit.
func (v *View) restoreItems(g *menuGroups, commit string, files []FileChange, dir string, browse bool) {
	if len(files) == 0 && dir == "" {
		return
	}
	i := commitIndex(v.repo.commits, commit)
	if i < 0 {
		return
	}
	c := v.repo.commits[i]
	can := v.canSync()
	var paths []string
	if dir != "" {
		paths = []string{dir}
	} else {
		paths = make([]string, len(files))
		for idx, f := range files {
			paths[idx] = f.Path
		}
	}
	if browse {
		g.item(v.text("restore_file_this_commit"), !can, func() { v.openRestoreFiles(c.Hash, c.Short, paths, false) })
		return
	}
	allDeleted := dir == "" && len(files) > 0
	allAdded := dir == "" && len(files) > 0
	for _, f := range files {
		if f.Status != 'D' {
			allDeleted = false
		}
		if f.Status != 'A' {
			allAdded = false
		}
	}
	items := []core.MenuItem{{
		Label:    v.text("restore_file_state"),
		Disabled: !can || allDeleted,
		OnSelect: func() { v.openRestoreFiles(c.Hash, c.Short, paths, false) },
	}}
	if len(c.Parents) > 0 {
		items = append(items, core.MenuItem{
			Label:    v.text("restore_file_before"),
			Disabled: !can || allAdded,
			OnSelect: func() { v.openRestoreFiles(c.Hash, c.Short, paths, true) },
		})
	}
	label := v.text("restore_file")
	if len(paths) > 1 {
		label = v.text("restore_files")
	}
	g.submenu(label, !can || (allDeleted && (len(c.Parents) == 0 || allAdded)), items)
}

// compareRestoreItems adds resetting chosen compare files to the From or To side.
func (v *View) compareRestoreItems(g *menuGroups, files []FileChange, dir string) {
	if (len(files) == 0 && dir == "") || v.compare.from == "" {
		return
	}
	can := v.canSync()
	var paths []string
	if dir != "" {
		paths = []string{dir}
	} else {
		paths = make([]string, len(files))
		for i, f := range files {
			paths[i] = f.Path
		}
	}
	allAdded := dir == "" && len(files) > 0
	allDeleted := dir == "" && len(files) > 0
	for _, f := range files {
		if f.Status != 'A' {
			allAdded = false
		}
		if f.Status != 'D' {
			allDeleted = false
		}
	}
	fromLabel := v.commitLabel(v.compare.from)
	g.item(v.textf("restore_file_to_rev", map[string]any{"Rev": fromLabel}), !can || allAdded, func() {
		v.openRestoreFiles(v.compare.from, fromLabel, paths, false)
	})
	if v.compare.to != "" {
		toLabel := v.commitLabel(v.compare.to)
		g.item(v.textf("restore_file_to_rev", map[string]any{"Rev": toLabel}), !can || allDeleted, func() {
			v.openRestoreFiles(v.compare.to, toLabel, paths, false)
		})
	}
}

// applyStashFile restores a single file from stash hash into the worktree.
func (v *View) applyStashFile(hash string, f FileChange) {
	if !v.canSync() || hash == "" {
		return
	}
	v.syncRepository(opApplyStash, v.text("stash_apply_failed"), func(git Git, path string) error {
		return git.ApplyStashFile(path, hash, f)
	})
}

// openFileInEditor opens f in the configured external editor (using the
// worktree file directly when available, or a temporary copy for commit/stash).
func (v *View) openFileInEditor(p *filePane, f FileChange) {
	if v.opts.OpenInEditor == nil {
		return
	}
	title, changes, current, git := v.text("open_file_failed"), p.changes, p == v.current, v.git
	go func() {
		if current {
			full := git.join(changes.Top, f.Path)
			if git.exists(full) {
				v.opts.OpenInEditor(full)
				return
			}
		}
		before, after, err := git.FileVersions(changes, f)
		if err == nil {
			data := after
			if f.Status == 'D' || data == nil {
				data = before
			}
			var file string
			if file, err = v.writeTempFile(f.Path, data); err == nil {
				v.opts.OpenInEditor(file)
				return
			}
		}
		if err != nil {
			v.showFileActionError(title, err)
		}
	}()
}

// restoring confirms resetting one or more files to the version a commit holds.
type restoring struct {
	open          bool
	commit, short string
	paths         []string
	// before resets to the commit's first parent instead of the commit.
	before bool
}

// openRestoreFile asks whether to reset path to commit's version, or its
// first parent's.
func (v *View) openRestoreFile(commit, short, p string, before bool) {
	v.openRestoreFiles(commit, short, []string{p}, before)
}

// openRestoreFiles asks whether to reset paths to commit's version, or its
// first parent's.
func (v *View) openRestoreFiles(commit, short string, paths []string, before bool) {
	if v.canSync() && len(paths) > 0 {
		v.restoring = restoring{open: true, commit: commit, short: short, paths: append([]string(nil), paths...), before: before}
		v.invalidate()
	}
}

// restoreFileDialog asks before resetting files, whose changes cannot be undone.
func (v *View) restoreFileDialog(cx *core.Scope) core.Node {
	d := &v.restoring
	run := func() {
		d.open = false
		commit, files, before := d.commit, append([]string(nil), d.paths...), d.before
		v.syncRepository(opRestore, v.text("restore_file_failed"), func(git Git, path string) error {
			top, err := git.Top(path)
			if err != nil {
				return err
			}
			if before {
				commit += "^"
			}
			var errs []error
			for _, file := range files {
				if err := git.RestoreFile(top, commit, file); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", file, err))
				}
			}
			return errors.Join(errs...)
		})
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, alert: true, testID: "restore-dialog",
		title: func() string {
			name := ""
			if len(d.paths) > 0 {
				name = d.paths[0]
			}
			args := map[string]any{"Path": name, "Count": len(d.paths), "Commit": d.short}
			if len(d.paths) > 1 {
				if d.before {
					return v.textf("restore_files_before_title", args)
				}
				return v.textf("restore_files_title", args)
			}
			if d.before {
				return v.textf("restore_file_before_title", args)
			}
			return v.textf("restore_file_title", args)
		},
		description: func() string { return v.text("restore_file_message") },
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("restore_file_confirm"), v.canSync, run, "confirm")}
		}})
}

// showInFiles shows a commit's Files tab with path selected.
func (v *View) showInFiles(file string) {
	h := &v.history
	if h.selected == "" {
		return
	}
	h.detail = detailFiles
	v.selectCommit(h.selected)
	// A read started above arranges the files after it finishes, keeping
	// this selection; an already read tree needs the row revealed here.
	h.files.selected = fileKey(FileChange{Path: file})
	if !h.files.loading && h.files.loaded && h.files.key == h.selected {
		v.revealPaneFile(h.files, file)
	}
}

// revealPaneFile selects path in p, opening the directories that hide it and
// scrolling it into view.
func (v *View) revealPaneFile(p *filePane, file string) {
	key := fileKey(FileChange{Path: file})
	if n := p.tree.nodes[key]; n == nil || n.children != nil {
		return
	}
	for _, dir := range p.tree.ancestors(key) {
		p.open[dir] = true
	}
	p.selected = key
	if s := p.lists[keyArea(key)].selection; s != nil {
		s.Set(key)
	}
	if fileKey(p.file) != key {
		v.loadFile(p)
	}
	v.invalidate()
}

// openFile opens f's version with the default application: the worktree's
// own file for its changes, or a temporary copy of the version a commit or
// stash holds.
func (v *View) openFile(p *filePane, f FileChange) {
	if v.opts.OpenFile == nil {
		return
	}
	title, changes, current, git := v.text("open_file_failed"), p.changes, p == v.current, v.git
	go func() {
		if current {
			full := git.join(changes.Top, f.Path)
			if git.exists(full) {
				if err := v.opts.OpenFile(full); err != nil {
					v.showFileActionError(title, err)
				}
				return
			}
		}
		before, after, err := git.FileVersions(changes, f)
		if err == nil {
			data := after
			if f.Status == 'D' || data == nil {
				data = before
			}
			var file string
			if file, err = v.writeTempFile(f.Path, data); err == nil {
				err = v.opts.OpenFile(file)
			}
		}
		if err != nil {
			v.showFileActionError(title, err)
		}
	}()
}

// writeTempFile writes data as name in a temporary directory, which Close
// removes.
func (v *View) writeTempFile(name string, data []byte) (string, error) {
	dir, err := os.MkdirTemp("", "onegit-*")
	if err != nil {
		return "", err
	}
	v.tempMu.Lock()
	v.tempDirs = append(v.tempDirs, dir)
	v.tempMu.Unlock()
	path := filepath.Join(dir, pathpkg.Base(name))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// removeTempDirs deletes the temporary directories of files opened from
// commits or stashes.
func (v *View) removeTempDirs() {
	v.tempMu.Lock()
	dirs := v.tempDirs
	v.tempDirs = nil
	v.tempMu.Unlock()
	for _, dir := range dirs {
		os.RemoveAll(dir)
	}
}

// openFolder opens dir, a directory row's path relative to the worktree's
// top, in the file manager, which shows its files.
func (v *View) openFolder(p *filePane, dir string) {
	if v.opts.OpenFile == nil {
		return
	}
	title, top, git := v.text("open_folder_failed"), p.changes.Top, v.git
	go func() {
		if err := v.opts.OpenFile(git.worktreePath(top, dir)); err != nil {
			v.showFileActionError(title, err)
		}
	}()
}

// revealPath shows rel, a file's or directory's path relative to the
// worktree's top, in the file manager, falling back to its nearest
// directory or the top when the version shown is not there.
func (v *View) revealPath(top, rel string) {
	if v.opts.RevealFile == nil {
		return
	}
	git := v.git
	go func() { v.opts.RevealFile(git.worktreePath(top, rel)) }()
}

// worktreePath returns rel, a path relative to the worktree at top, as a
// path in the worktree: its own when it is there, else its nearest
// directory's, else the top.
func (g Git) worktreePath(top, rel string) string {
	full := g.join(top, rel)
	if g.exists(full) {
		return full
	}
	goos := g.os()
	for dir := host.Dir(goos, full); dir != top && dir != host.Dir(goos, dir); dir = host.Dir(goos, dir) {
		if g.exists(dir) {
			return dir
		}
	}
	return top
}

// saveFileChange asks where to save f's version and writes it there.
func (v *View) saveFileChange(p *filePane, f FileChange) {
	title, name, changes, git := v.text("save_file_title"), pathpkg.Base(f.Path), p.changes, v.git
	failed := v.text("save_file_failed")
	go func() {
		before, after, err := git.FileVersions(changes, f)
		if err == nil {
			data := after
			if f.Status == 'D' || data == nil {
				data = before
			}
			_, err = v.saveFile(title, name, data)
		}
		if err != nil {
			v.showFileActionError(failed, err)
		}
	}()
}

// showFileActionError reports a file action's failure as a toast.
func (v *View) showFileActionError(title string, err error) {
	v.dispatch(func() {
		if !v.closed {
			v.toast(title, err)
		}
	})
}
