package gitview

import (
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// Git writes for ignoring files, stopping tracking and applying patches.
const (
	opIgnore       = "ignore"
	opStopTracking = "stop-tracking"
	opApplyPatch   = "apply-patch"
)

// ignoreDialog appends a custom pattern to the repository's .gitignore.
type ignoreDialog struct {
	open    bool
	pattern string
}

// stopTrackingDialog confirms removing tracked files from the Git index
// while keeping them on disk.
type stopTrackingDialog struct {
	open  bool
	files []FileChange
}

// applyPatchDialog applies a patch from a file, clipboard or pasted text,
// showing a live git apply --check dry-run status.
type applyPatchDialog struct {
	open            bool
	name            string
	text            string
	threeWay        bool
	checking        bool
	checked         bool
	checkErr        string
	checkGeneration uint64
}

// ignoreItems adds the Ignore submenu for the chosen files or directory in
// Changes.
func (v *View) ignoreItems(g *menuGroups, files []FileChange, dir string) {
	if len(files) == 0 && dir == "" {
		return
	}
	disabled := !v.canStage()
	var items []core.MenuItem
	if dir != "" {
		pattern := strings.TrimSuffix(dir, "/") + "/"
		items = append(items, core.MenuItem{
			Label:    v.textf("ignore_pattern", map[string]any{"Pattern": pattern}),
			Disabled: disabled,
			OnSelect: func() { v.addToGitignore(pattern) },
		})
	} else if len(files) == 1 {
		f := files[0]
		items = append(items, core.MenuItem{
			Label:    v.textf("ignore_pattern", map[string]any{"Pattern": f.Path}),
			Disabled: disabled,
			OnSelect: func() { v.addToGitignore(f.Path) },
		})
		if base := path.Base(f.Path); base != "" && base != f.Path {
			items = append(items, core.MenuItem{
				Label:    v.textf("ignore_pattern", map[string]any{"Pattern": base}),
				Disabled: disabled,
				OnSelect: func() { v.addToGitignore(base) },
			})
		}
		if ext := path.Ext(f.Path); ext != "" {
			pat := "*" + ext
			items = append(items, core.MenuItem{
				Label:    v.textf("ignore_extension", map[string]any{"Pattern": pat}),
				Disabled: disabled,
				OnSelect: func() { v.addToGitignore(pat) },
			})
		}
		if parent := path.Dir(f.Path); parent != "." && parent != "" && parent != "/" {
			pat := parent + "/"
			items = append(items, core.MenuItem{
				Label:    v.textf("ignore_folder", map[string]any{"Pattern": pat}),
				Disabled: disabled,
				OnSelect: func() { v.addToGitignore(pat) },
			})
		}
	} else {
		patterns := make([]string, 0, len(files))
		for _, f := range files {
			patterns = append(patterns, f.Path)
		}
		items = append(items, core.MenuItem{
			Label:    v.textf("ignore_selected", map[string]any{"Count": len(files)}),
			Disabled: disabled,
			OnSelect: func() { v.addToGitignore(patterns...) },
		})
	}
	defaultPattern := ""
	if dir != "" {
		defaultPattern = strings.TrimSuffix(dir, "/") + "/"
	} else if len(files) > 0 {
		defaultPattern = files[0].Path
	}
	items = append(items,
		core.MenuItem{Separator: true},
		core.MenuItem{
			Label:    v.text("ignore_custom"),
			Disabled: disabled,
			OnSelect: func() { v.openIgnoreDialog(defaultPattern) },
		},
	)
	if v.opts.OpenInEditor != nil || v.opts.OpenFile != nil {
		items = append(items, core.MenuItem{
			Label:    v.text("edit_gitignore"),
			Disabled: disabled,
			OnSelect: v.editGitignore,
		})
	}
	g.submenu(v.text("ignore_menu"), disabled, items)
}

// editGitignore opens the repository's .gitignore in the configured editor or
// default application, creating an empty file if it does not exist yet.
func (v *View) editGitignore() {
	top := v.current.changes.Top
	if top == "" {
		top = v.path
	}
	if top == "" {
		return
	}
	file := v.git.join(top, ".gitignore")
	title := v.text("open_file_failed")
	go func() {
		if _, err := v.git.lstat(file); errors.Is(err, fs.ErrNotExist) {
			if err := v.git.writeFile(file, nil, 0o644); err != nil {
				v.showFileActionError(title, err)
				return
			}
		}
		if v.opts.OpenInEditor != nil {
			v.opts.OpenInEditor(file)
			return
		}
		if v.opts.OpenFile != nil {
			if err := v.opts.OpenFile(file); err != nil {
				v.showFileActionError(title, err)
			}
		}
	}()
}

// addToGitignore appends patterns to the worktree's .gitignore and reloads.
func (v *View) addToGitignore(patterns ...string) {
	if !v.canStage() || len(patterns) == 0 {
		return
	}
	v.syncRepository(opIgnore, v.text("ignore_failed"), func(git Git, path string) error {
		top, err := git.Top(path)
		if err != nil {
			return err
		}
		return git.AddToGitignore(top, patterns...)
	})
}

func (v *View) openIgnoreDialog(pattern string) {
	if !v.canStage() {
		return
	}
	v.ignoreDialog = ignoreDialog{open: true, pattern: pattern}
	v.invalidate()
}

// ignoreDialogView lets the user edit a .gitignore pattern before adding it.
func (v *View) ignoreDialogView(cx *core.Scope) core.Node {
	d := &v.ignoreDialog
	ready := func() bool { return v.canStage() && strings.TrimSpace(d.pattern) != "" }
	run := func() {
		pattern := strings.TrimSpace(d.pattern)
		if pattern == "" {
			return
		}
		d.open = false
		v.addToGitignore(pattern)
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 420, testID: "ignore-dialog",
		title:       func() string { return v.text("ignore_dialog_title") },
		description: func() string { return v.text("ignore_dialog_description") },
		body: func(cx *core.Scope) []core.Node {
			return []core.Node{
				formField(cx, remoteLabelWidth, v.text("ignore_pattern_label"), nil,
					v.textField(&d.pattern, v.text("ignore_pattern_label"), "*.log", true, func() {
						if ready() {
							run()
						}
					}, "ignore-pattern")),
			}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("ignore_confirm"), ready, run, "confirm")}
		},
		confirm: func() {
			if ready() {
				run()
			}
		}})
}

// trackedFiles filters files to those tracked by Git (excluding untracked
// unstaged additions).
func trackedFiles(files []FileChange) []FileChange {
	var kept []FileChange
	for _, f := range files {
		if f.Area == AreaUnstaged && f.Status == 'A' {
			continue
		}
		kept = append(kept, f)
	}
	return kept
}

func (v *View) askStopTracking(files []FileChange) {
	files = trackedFiles(files)
	if len(files) == 0 || !v.canStage() {
		return
	}
	v.stopTracking = stopTrackingDialog{open: true, files: files}
	v.invalidate()
}

// stopTrackingDialogView asks before running git rm --cached on tracked files.
func (v *View) stopTrackingDialogView(cx *core.Scope) core.Node {
	d := &v.stopTracking
	run := func() {
		d.open = false
		paths := make([]string, 0, len(d.files))
		for _, f := range d.files {
			paths = append(paths, f.Path)
		}
		v.syncRepository(opStopTracking, v.text("stop_tracking_failed"), func(git Git, path string) error {
			top, err := git.Top(path)
			if err != nil {
				return err
			}
			return git.StopTracking(top, paths...)
		})
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, alert: true, testID: "stop-tracking-dialog",
		title: func() string {
			args := map[string]any{"Count": len(d.files)}
			if len(d.files) > 0 {
				args["Name"] = path.Base(d.files[0].Path)
			}
			return v.textf("stop_tracking_title", args)
		},
		description: func() string { return v.text("stop_tracking_message") },
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("stop_tracking_confirm"), v.canStage, run, "confirm")}
		}})
}

// openApplyPatch opens the Apply Patch dialog.
func (v *View) openApplyPatch() {
	if !v.canSync() {
		return
	}
	v.applyPatch = applyPatchDialog{open: true, checkGeneration: v.applyPatch.checkGeneration + 1}
	v.invalidate()
}

// checkPatchDryRun runs git apply --check off the engine goroutine and
// updates the dialog's status.
func (v *View) checkPatchDryRun() {
	d := &v.applyPatch
	d.checkGeneration++
	gen := d.checkGeneration
	text := d.text
	threeWay := d.threeWay
	if strings.TrimSpace(text) == "" {
		d.checking, d.checked, d.checkErr = false, false, ""
		v.edited()
		v.invalidate()
		return
	}
	d.checking, d.checked, d.checkErr = true, false, ""
	v.edited()
	v.invalidate()
	worktree, git := v.path, v.git
	go func() {
		var err error
		top, topErr := git.Top(worktree)
		if topErr != nil {
			err = topErr
		} else {
			err = git.CheckPatch(top, []byte(text), threeWay)
		}
		v.dispatch(func() {
			if gen != v.applyPatch.checkGeneration || v.closed {
				return
			}
			v.applyPatch.checking = false
			v.applyPatch.checked = true
			if err != nil {
				v.applyPatch.checkErr = err.Error()
			} else {
				v.applyPatch.checkErr = ""
			}
			v.edited()
			v.invalidate()
		})
	}()
}

// pickPatchFile chooses a .patch file through Options.OpenPatchFile or the
// platform file picker and loads its contents into the dialog.
func (v *View) pickPatchFile(cx *core.Scope) {
	if v.opts.OpenPatchFile != nil {
		fn := v.opts.OpenPatchFile
		go func() {
			name, data, err := fn()
			v.dispatch(func() {
				if v.closed || !v.applyPatch.open {
					return
				}
				if err != nil {
					v.toast(v.text("apply_patch_read_failed"), err)
					return
				}
				if name == "" && len(data) == 0 {
					return
				}
				v.applyPatch.name = name
				v.applyPatch.text = string(data)
				v.checkPatchDryRun()
			})
		}()
		return
	}
	cx.PickFiles(core.PickFilesOptions{
		Title:     v.text("apply_patch_pick_title"),
		Types:     []string{".patch", ".diff"},
		TypesName: v.text("apply_patch_file_type"),
	}, func(files []core.File, err error) {
		if err != nil {
			v.toast(v.text("apply_patch_read_failed"), err)
			return
		}
		if len(files) == 0 {
			return
		}
		f := files[0]
		go func() {
			rc, openErr := f.Open()
			var data []byte
			if openErr == nil {
				data, openErr = io.ReadAll(rc)
				rc.Close()
			}
			v.dispatch(func() {
				if v.closed || !v.applyPatch.open {
					return
				}
				if openErr != nil {
					v.toast(v.text("apply_patch_read_failed"), openErr)
					return
				}
				v.applyPatch.name = f.Name
				v.applyPatch.text = string(data)
				v.checkPatchDryRun()
			})
		}()
	})
}

// applyPatchDialogView lets the user apply a patch from a file, clipboard
// or pasted text, with live dry-run check feedback.
func (v *View) applyPatchDialogView(cx *core.Scope) core.Node {
	d := &v.applyPatch
	ready := func() bool { return v.canSync() && strings.TrimSpace(d.text) != "" }
	run := func() {
		patchText, threeWay := d.text, d.threeWay
		if strings.TrimSpace(patchText) == "" {
			return
		}
		d.open = false
		v.syncRepository(opApplyPatch, v.text("apply_patch_failed"), func(git Git, path string) error {
			top, err := git.Top(path)
			if err != nil {
				return err
			}
			return git.ApplyPatch(top, []byte(patchText), threeWay)
		})
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 520, testID: "apply-patch-dialog",
		title:       func() string { return v.text("apply_patch_title") },
		description: func() string { return v.text("apply_patch_description") },
		body: func(cx *core.Scope) []core.Node {
			colors := ui.ColorsOf(cx)
			sourceRow := row(8,
				ui.Button{Text: v.text("apply_patch_choose_file"), Icon: lucide.FolderOpen, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "patch-choose-file",
					OnPress: func() { v.pickPatchFile(cx) }},
				ui.Button{Text: v.text("apply_patch_from_clipboard"), Icon: lucide.Clipboard, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, TestID: "patch-from-clipboard",
					OnPress: func() {
						cx.ReadClipboard(func(text string) {
							if !v.applyPatch.open || strings.TrimSpace(text) == "" {
								return
							}
							v.applyPatch.name = ""
							v.applyPatch.text = text
							v.checkPatchDryRun()
						})
					}},
				core.Spacer(),
				core.Text{ContentFunc: func() string { v.watch(); return d.name }, MaxLines: 1,
					Style: core.Style{FontSize: 12, FlexShrink: core.Shrink(1)}, StyleFunc: textStyle(colors.Muted)},
			)
			patchInput := ui.Input{Multiline: true, Label: v.text("apply_patch_text_label"), Placeholder: v.text("apply_patch_placeholder"),
				TestID: "patch-text",
				Value:  func() string { v.watch(); return d.text },
				OnChange: func(s string) {
					d.text = s
					v.checkPatchDryRun()
				},
				Style: core.Style{FontFamily: ui.Mono, FontSize: 12, Height: core.Pt(180)}}
			threeWay := ui.Checkbox{Text: v.text("apply_patch_threeway"), TestID: "patch-threeway",
				Checked: func() bool { v.watch(); return d.threeWay },
				OnChange: func(on bool) {
					d.threeWay = on
					v.checkPatchDryRun()
				}}
			status := v.dynamic(func(cx *core.Scope) core.Node {
				v.watch()
				if d.checking {
					return busyNote(cx, v.text("apply_patch_checking"))
				}
				if !d.checked {
					return nil
				}
				if d.checkErr != "" {
					return core.View{TestID: "patch-check-status", Children: []core.Node{dialogNote(d.checkErr, 12, colors.Danger)}}
				}
				return core.View{TestID: "patch-check-status", Children: []core.Node{dialogNote(v.text("apply_patch_clean"), 12, colors.Up)}}
			})
			return []core.Node{sourceRow, patchInput, threeWay, status}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("apply_patch_confirm"), ready, run, "confirm")}
		}})
}
