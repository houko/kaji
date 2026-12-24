package gitview

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// Git writes of the history rows' menus and the tag menu.
const (
	opReset      = "reset"
	opCherryPick = "cherry-pick"
	opRevert     = "revert"
	opPushTag    = "push-tag"
)

// resetDialog asks how to move the checked out branch to a revision.
type resetDialog struct {
	open   bool
	target refTarget
	mode   ResetMode
}

// openReset asks how to reset the checked out branch to t.
func (v *View) openReset(t refTarget) {
	if v.canSync() {
		v.reset = resetDialog{open: true, target: t, mode: ResetMixed}
		v.invalidate()
	}
}

// resetDialogView asks for the reset type and runs the reset.
func (v *View) resetDialogView(cx *core.Scope) core.Node {
	d := &v.reset
	run := func() {
		target, mode := d.target, d.mode
		d.open = false
		v.run(opReset, v.text("ref_reset_failed"), func(git Git, path string) error {
			return git.Reset(path, target.rev(), mode)
		})
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 440, testID: "reset-dialog",
		title: func() string {
			if v.checkedOutBranch() == "" {
				return v.text("ref_reset_head_title")
			}
			return v.text("ref_reset_title")
		},
		description: func() string {
			if v.checkedOutBranch() == "" {
				return v.text("ref_reset_head_description")
			}
			return v.textf("ref_reset_description", map[string]any{"Name": d.target.name, "Current": v.checkedOutName()})
		},
		body: func(cx *core.Scope) []core.Node {
			colors := ui.ColorsOf(cx)
			return []core.Node{
				formField(cx, refLabelWidth, v.text("ref_reset_source"), nil, v.checkedOutChoice(cx)),
				formField(cx, refLabelWidth, v.text("ref_reset_destination"), nil, v.targetChoice(cx, d.target)),
				formField(cx, refLabelWidth, v.text("ref_reset_mode"), nil, radios(v, &d.mode, v.text("ref_reset_mode"), []radioChoice[ResetMode]{
					{ResetSoft, v.text("ref_reset_soft")}, {ResetMixed, v.text("ref_reset_mixed")}, {ResetHard, v.text("ref_reset_hard")},
				}, nil)),
				core.Show{When: func() bool { v.watch(); return d.mode == ResetHard }, Then: func(cx *core.Scope) core.Node {
					return dialogNote(v.text("ref_reset_hard_hint"), 13, colors.Warn)
				}},
			}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("ref_reset_confirm"), v.canSync, run, "confirm")}
		},
		confirm: func() {
			if v.canSync() {
				run()
			}
		}})
}

// cherryPickDialog asks how to apply a commit to the checked out branch.
type cherryPickDialog struct {
	open                        bool
	commit                      Commit
	parent                      int
	commitChanges, appendOrigin bool
}

// openCherryPick asks how to apply commit.
func (v *View) openCherryPick(commit Commit) {
	if !v.canSync() {
		return
	}
	d := cherryPickDialog{open: true, commit: commit, commitChanges: true, appendOrigin: v.state.CherryPickAppend}
	if len(commit.Parents) > 1 {
		d.parent = 1
	}
	v.cherryPick = d
	v.invalidate()
}

// cherryPickDialogView asks for the parent of a merge commit and whether to
// record a commit, then cherry-picks it.
func (v *View) cherryPickDialogView(cx *core.Scope) core.Node {
	d := &v.cherryPick
	run := func() {
		commit, parent := d.commit, d.parent
		o := CherryPickOptions{Commit: d.commitChanges, AppendOrigin: d.appendOrigin && d.commitChanges, Parent: parent}
		d.open = false
		v.state.CherryPickAppend = o.AppendOrigin
		v.saveState()
		v.run(opCherryPick, v.text("ref_cherry_pick_failed"), func(git Git, path string) error {
			return git.CherryPick(path, commit.Hash, o)
		})
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 440, testID: "cherry-pick-dialog",
		title:       func() string { return v.text("ref_cherry_pick_title") },
		description: func() string { return v.text("ref_cherry_pick_description") },
		body: func(cx *core.Scope) []core.Node {
			return []core.Node{
				formField(cx, refLabelWidth, v.text("ref_cherry_pick_commit"), nil, v.targetChoice(cx, commitTarget(d.commit))),
				v.parentField(cx, d.commit, &d.parent),
				v.formOption(refLabelWidth, &d.commitChanges, v.text("ref_commit_changes"), v.invalidate),
				core.Show{When: func() bool { v.watch(); return d.commitChanges }, Then: func(cx *core.Scope) core.Node {
					return v.formOption(refLabelWidth, &d.appendOrigin, v.text("ref_append_origin"), nil)
				}},
			}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("ref_cherry_pick_confirm"), v.canSync, run, "confirm")}
		},
		confirm: func() {
			if v.canSync() {
				run()
			}
		}})
}

// revertDialog asks how to undo a commit in the checked out branch.
type revertDialog struct {
	open         bool
	commit       Commit
	parent       int
	commitChange bool
}

// openRevert asks how to revert commit.
func (v *View) openRevert(commit Commit) {
	if !v.canSync() {
		return
	}
	d := revertDialog{open: true, commit: commit, commitChange: true}
	if len(commit.Parents) > 1 {
		d.parent = 1
	}
	v.revert = d
	v.invalidate()
}

// revertDialogView asks for the parent of a merge commit and whether to
// record a commit, then reverts it.
func (v *View) revertDialogView(cx *core.Scope) core.Node {
	d := &v.revert
	run := func() {
		commit, parent := d.commit, d.parent
		o := RevertOptions{Commit: d.commitChange, Parent: parent}
		d.open = false
		v.run(opRevert, v.text("ref_revert_failed"), func(git Git, path string) error {
			return git.Revert(path, commit.Hash, o)
		})
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 440, testID: "revert-dialog",
		title:       func() string { return v.text("ref_revert_title") },
		description: func() string { return v.text("ref_revert_description") },
		body: func(cx *core.Scope) []core.Node {
			return []core.Node{
				formField(cx, refLabelWidth, v.text("ref_revert_commit"), nil, v.targetChoice(cx, commitTarget(d.commit))),
				v.parentField(cx, d.commit, &d.parent),
				v.formOption(refLabelWidth, &d.commitChange, v.text("ref_commit_changes"), nil),
			}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("ref_revert_confirm"), v.canSync, run, "confirm")}
		},
		confirm: func() {
			if v.canSync() {
				run()
			}
		}})
}

// parentField chooses the parent of a merge commit to act relative to, or
// is nil for another commit.
func (v *View) parentField(cx *core.Scope, commit Commit, parent *int) core.Node {
	if len(commit.Parents) < 2 {
		return nil
	}
	*parent = min(max(*parent, 1), len(commit.Parents))
	var options []ui.Option[int]
	for i, hash := range commit.Parents {
		options = append(options, ui.Option[int]{Value: i + 1, Label: v.commitLabel(hash)})
	}
	return formField(cx, syncLabelWidth, v.text("ref_parent"), nil, selectField(v, parent, v.text("ref_parent"), options, nil, "parent"))
}

// commitLabel names a commit by its short hash and subject when the history
// read holds it.
func (v *View) commitLabel(hash string) string {
	if i := commitIndex(v.repo.commits, hash); i >= 0 {
		commit := v.repo.commits[i]
		return commit.Short + " " + commit.Subject
	}
	return hash[:min(len(hash), 10)]
}

// pushTagDialog sends a tag to a remote.
type pushTagDialog struct {
	open        bool
	tag, remote string
}

// openPushTag asks for the remote to send tag to.
func (v *View) openPushTag(tag, remote string) {
	if !v.canSync() {
		return
	}
	v.pushTag = pushTagDialog{open: true, tag: tag, remote: remote}
	v.invalidate()
}

// pushTagDialogView chooses the remote and pushes the tag.
func (v *View) pushTagDialogView(cx *core.Scope) core.Node {
	d := &v.pushTag
	ready := func() bool { return v.canSync() && d.remote != "" }
	run := func() {
		tag, remote := d.tag, d.remote
		d.open = false
		v.syncRepository(opPushTag, v.text("ref_push_tag_failed"), func(git Git, path string) error {
			return git.PushTag(path, remote, tag)
		})
	}
	return v.dialogNode(cx, dialogSpec{open: &d.open, width: 400, testID: "push-tag-dialog",
		title:       func() string { return v.text("ref_push_tag_title") },
		description: func() string { return v.text("ref_push_tag_description") },
		body: func(cx *core.Scope) []core.Node {
			remotes := v.remotes()
			var options []ui.Option[string]
			for _, remote := range remotes {
				options = append(options, ui.Option[string]{Value: remote, Label: remote, Leading: tintedIcon(remoteIcon(v.repo.github, remote), 14, inheritedColor)})
			}
			nodes := []core.Node{formField(cx, refLabelWidth, v.text("ref_push_tag_tag"), nil, v.targetChoice(cx, refTarget{group: "tags", name: d.tag}))}
			if len(remotes) == 0 {
				nodes = append(nodes, muted(cx, v.text("no_remotes"), 13))
			}
			disabled := func() bool { return len(remotes) == 0 }
			return append(nodes, formField(cx, refLabelWidth, v.text("sync_remote"), disabled, selectField(v, &d.remote, v.text("sync_remote"), options, nil, "push-tag-remote")))
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("push"), ready, run, "confirm")}
		},
		confirm: func() {
			if ready() {
				run()
			}
		}})
}

// checkedOutChoice names the branch the worktree has checked out, or HEAD.
func (v *View) checkedOutChoice(cx *core.Scope) core.Node {
	icon := lucide.GitBranch
	if v.checkedOutBranch() == "" {
		icon = lucide.CircleDot
	}
	return choice(cx, icon, v.checkedOutName())
}

// saveCommitPatch writes a commit's patch to a file the user chooses.
func (v *View) saveCommitPatch(commit Commit) {
	path, git := v.path, v.git
	title, failed := v.text("ref_save_patch_title"), v.text("ref_save_patch_failed")
	go func() {
		data, err := git.CommitPatch(path, commit.Hash)
		if err == nil {
			_, err = v.saveFile(title, commit.Short+".patch", data)
		}
		if err != nil {
			v.dispatch(func() { v.toast(failed, err) })
		}
	}()
}

// saveCommitsPatch writes concatenated patches for commits (oldest first).
func (v *View) saveCommitsPatch(commits []Commit) {
	if len(commits) == 0 {
		return
	}
	hashes := make([]string, len(commits))
	for i, c := range commits {
		hashes[i] = c.Hash
	}
	name := fmt.Sprintf("%s-%d-commits.patch", commits[0].Short, len(commits))
	path, git := v.path, v.git
	title, failed := v.text("ref_save_patch_title"), v.text("ref_save_patch_failed")
	go func() {
		data, err := git.CommitsPatch(path, hashes)
		if err == nil {
			_, err = v.saveFile(title, name, data)
		}
		if err != nil {
			v.dispatch(func() { v.toast(failed, err) })
		}
	}()
}

// rewordDialog edits HEAD's commit message via git commit --amend --only.
type rewordDialog struct {
	open    bool
	commit  Commit
	message string
}

func (v *View) openRewordHead(commit Commit) {
	if !v.canSync() {
		return
	}
	v.rewordDialog = rewordDialog{open: true, commit: commit, message: fullMessage(commit)}
	v.invalidate()
}

func (v *View) rewordDialogView(cx *core.Scope) core.Node {
	d := &v.rewordDialog
	ready := func() bool {
		msg := strings.TrimSpace(d.message)
		return msg != "" && msg != strings.TrimSpace(fullMessage(d.commit)) && v.canSync()
	}
	run := func() {
		msg := strings.TrimSpace(d.message)
		if msg == "" {
			return
		}
		d.open = false
		v.run(opCommit, v.text("edit_commit_message_failed"), func(git Git, path string) error {
			return git.AmendMessage(path, msg)
		})
	}
	return v.dialogNode(cx, dialogSpec{
		open:        &d.open,
		width:       480,
		testID:      "reword-dialog",
		title:       func() string { return v.text("edit_commit_message_title") },
		description: func() string { return v.text("edit_commit_message_description") },
		body: func(cx *core.Scope) []core.Node {
			return []core.Node{
				ui.Input{
					Multiline: true,
					Label:     v.text("commit_message_label"),
					TestID:    "reword-head-message",
					Value:     func() string { v.watch(); return d.message },
					OnChange:  func(s string) { d.message = s; v.edited() },
					Style:     core.Style{FontSize: 13, Height: core.Pt(120)},
				},
			}
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(v.text("save"), ready, run, "confirm")}
		},
	})
}

type multiCommitOp int

const (
	multiOpCherryPick multiCommitOp = iota
	multiOpRevert
)

// multiCommitDialog confirms cherry-picking or reverting multiple commits.
type multiCommitDialog struct {
	open          bool
	op            multiCommitOp
	commits       []Commit
	commitChanges bool
	appendOrigin  bool
}

func (v *View) openMultiCommit(op multiCommitOp, commits []Commit) {
	if !v.canSync() || len(commits) == 0 {
		return
	}
	v.multiCommit = multiCommitDialog{
		open:          true,
		op:            op,
		commits:       append([]Commit(nil), commits...),
		commitChanges: true,
		appendOrigin:  v.state.CherryPickAppend,
	}
	v.invalidate()
}

func (v *View) multiCommitDialogView(cx *core.Scope) core.Node {
	d := &v.multiCommit
	run := func() {
		commits := append([]Commit(nil), d.commits...)
		op := d.op
		commitChanges, appendOrigin := d.commitChanges, d.appendOrigin && d.commitChanges
		d.open = false
		if op == multiOpCherryPick {
			v.state.CherryPickAppend = appendOrigin
			v.saveState()
			v.run(opCherryPick, v.text("ref_cherry_pick_failed"), func(git Git, path string) error {
				for _, c := range commits {
					o := CherryPickOptions{Commit: commitChanges, AppendOrigin: appendOrigin}
					if len(c.Parents) > 1 {
						o.Parent = 1
					}
					if err := git.CherryPick(path, c.Hash, o); err != nil {
						return err
					}
				}
				return nil
			})
			return
		}
		v.run(opRevert, v.text("ref_revert_failed"), func(git Git, path string) error {
			// Revert newest first to minimize conflicts.
			for i := len(commits) - 1; i >= 0; i-- {
				c := commits[i]
				o := RevertOptions{Commit: commitChanges}
				if len(c.Parents) > 1 {
					o.Parent = 1
				}
				if err := git.Revert(path, c.Hash, o); err != nil {
					return err
				}
			}
			return nil
		})
	}
	return v.dialogNode(cx, dialogSpec{
		open:   &d.open,
		width:  440,
		testID: "multi-commit-dialog",
		title: func() string {
			args := map[string]any{"Count": len(d.commits)}
			if d.op == multiOpCherryPick {
				return v.textf("cherry_pick_multi_title", args)
			}
			return v.textf("revert_multi_title", args)
		},
		description: func() string {
			if d.op == multiOpCherryPick {
				return v.text("ref_cherry_pick_description")
			}
			return v.text("ref_revert_description")
		},
		body: func(cx *core.Scope) []core.Node {
			var nodes []core.Node
			for _, c := range d.commits {
				nodes = append(nodes, v.targetChoice(cx, commitTarget(c)))
			}
			list := ui.ScrollView{Style: core.Style{MaxHeight: core.Pt(160)}, ContentStyle: core.Style{Gap: 4}, Children: nodes}
			out := []core.Node{list, v.formOption(refLabelWidth, &d.commitChanges, v.text("ref_commit_changes"), v.invalidate)}
			if d.op == multiOpCherryPick {
				out = append(out, core.Show{When: func() bool { v.watch(); return d.commitChanges }, Then: func(cx *core.Scope) core.Node {
					return v.formOption(refLabelWidth, &d.appendOrigin, v.text("ref_append_origin"), nil)
				}})
			}
			return out
		},
		actions: func(cx *core.Scope) []core.Node {
			label := v.text("ref_revert_confirm")
			if d.op == multiOpCherryPick {
				label = v.text("ref_cherry_pick_confirm")
			}
			return []core.Node{v.cancelButton(&d.open), v.confirmButton(label, v.canSync, run, "confirm")}
		},
	})
}

// saveFile asks where to write data and writes it there. It runs off the
// engine and waits for the user.
func (v *View) saveFile(title, name string, data []byte) (string, error) {
	if v.opts.saveFile != nil {
		return v.opts.saveFile(title, name, data)
	}
	type saved struct {
		path string
		err  error
	}
	done := make(chan saved, 1)
	v.dispatch(func() {
		if v.cx == nil {
			done <- saved{}
			return
		}
		v.cx.SaveFile(core.SaveOptions{Name: name, Data: data}, func(ok bool, path string, err error) {
			if !ok {
				path = ""
			}
			done <- saved{path, err}
		})
	})
	s := <-done
	return s.path, s.err
}

// remotes lists the repository's remotes by name.
func (v *View) remotes() []string {
	return slices.Sorted(maps.Keys(v.repo.github))
}
