package gitview

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-onegit/gitview/host"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// OpWorktree is the Git write adding a worktree, or removing one with its
// branch, after which the host should reread the repository's worktrees.
const OpWorktree = "worktree"

// Git writes of the refs' menus, besides opSwitch, OpWorktree and deletion.
const (
	opCheckout    = "checkout"
	opMerge       = "merge"
	opRebase      = "rebase"
	opBranch      = "branch"
	opTag         = "tag"
	opFastForward = "fast-forward"
	opTrack       = "track"
	opRename      = "rename"
)

// refTarget is what a menu of the refs pane or the history acts on: a ref of
// the refs pane's group, "branches", "remotes" or "tags", or a commit, whose
// group is "commit", name its short hash and subject its message's.
type refTarget struct {
	group, name, hash, subject string
	upstream                   RemoteBranch
}

func nodeTarget(group string, n *refNode) refTarget {
	return refTarget{group: group, name: n.path, hash: n.hash, upstream: n.upstream}
}

func commitTarget(c Commit) refTarget {
	return refTarget{group: "commit", name: c.Short, hash: c.Hash, subject: c.Subject}
}

// rev names the target to Git unambiguously.
func (t refTarget) rev() string {
	switch t.group {
	case "branches":
		return "refs/heads/" + t.name
	case "remotes":
		return "refs/remotes/" + t.name
	case "tags":
		return "refs/tags/" + t.name
	}
	return t.hash
}

// mergeChoice is how a merge records its result.
type mergeChoice int

const (
	mergeDefault mergeChoice = iota
	mergeNoFF
	mergeSquash
	mergeNoCommit
)

// refAction is the dialog of a refs menu's write, op, on target: a checkout
// or new worktree, a merge, or a new branch or tag. name is the new branch
// or tag, path the new worktree's directory and message an annotated tag's;
// suggested is the directory offered for path while not edited. checkout
// also checks out a new branch, changes is what a checkout does with
// uncommitted changes, and options tell a merge how.
type refAction struct {
	open                           bool
	op                             string
	target                         refTarget
	name, path, suggested, message string
	checkout                       bool
	changes                        LocalChanges
	merge                          mergeChoice
	options                        IntegrateOptions
}

// refLeaves lists the refs of a ref tree, leaving out its folders.
func refLeaves(nodes []*refNode) []*refNode {
	var refs []*refNode
	for _, n := range nodes {
		if n.children != nil {
			refs = append(refs, refLeaves(n.children)...)
		} else {
			refs = append(refs, n)
		}
	}
	return refs
}

// hasRef reports whether a ref tree has a ref named name.
func hasRef(nodes []*refNode, name string) bool {
	return slices.ContainsFunc(refLeaves(nodes), func(n *refNode) bool { return n.path == name })
}

// checkedOut reports whether a worktree has the local branch checked out.
func (v *View) checkedOut(branch string) bool {
	return slices.ContainsFunc(v.repo.checkouts, func(c Checkout) bool { return c.Branch == branch })
}

// checkedOutBranch names the branch checked out in the shown worktree, or empty
// when HEAD is detached. It prefers the tracking read and falls back to the
// repository's worktree list while tracking is still loading.
func (v *View) checkedOutBranch() string {
	if v.tracking.Branch != "" {
		return v.tracking.Branch
	}
	for _, c := range v.repo.checkouts {
		if samePath(v.git.os(), c.Path, v.path) {
			return c.Branch
		}
	}
	return ""
}

// checkedOutName names the checked out branch, or HEAD when detached.
func (v *View) checkedOutName() string {
	if branch := v.checkedOutBranch(); branch != "" {
		return branch
	}
	return "HEAD"
}

// refMenu is the context menu of a local branch, remote branch or tag, kept
// concise and aligned with Fork.
func (v *View) refMenu(cx *core.Scope, t refTarget, n *refNode) []core.MenuItem {
	can := v.canSync()
	args := map[string]any{"Name": t.name, "Current": v.checkedOutName()}
	g := &menuGroups{}
	checkout := v.checkoutTarget(t)

	switch t.group {
	case "branches":
		branch := v.checkedOutBranch()
		own := branch != "" && t.name == branch
		// 1. Checkout / Open Worktree / Checkout as Worktree.
		if other := v.otherCheckout(checkout); other != "" && v.opts.OpenWorktree != nil {
			g.item(v.textf("ref_open_worktree", map[string]any{"Worktree": v.worktreeName(other)}), false, func() { v.opts.OpenWorktree(other) })
		} else if !v.opts.ReadOnly {
			if v.canCheckout(checkout) {
				g.item(v.text("ref_checkout"), !can, func() { v.openRefAction(opCheckout, checkout) })
			}
			if !v.checkedOut(checkout.name) {
				g.item(v.text("ref_worktree"), !can, func() { v.openRefAction(OpWorktree, t) })
			}
		}
		if w, ok := v.otherWorktree(t.name); ok {
			v.worktreeMenu(cx, g, w)
		}
		if !v.opts.ReadOnly {
			// 2. Sync (Fast-Forward when behind, Pull, Push).
			g.group()
			if n != nil {
				v.remoteItems(g, n)
			}
			// 3. Integrate (Merge, Rebase, Interactive Rebase).
			if !own {
				g.group()
				same := t.hash != "" && t.hash == v.repo.head
				g.item(v.textf("ref_merge", args), !can, func() { v.openRefAction(opMerge, t) })
				if v.repo.head != "" {
					g.item(v.textf("ref_rebase", args), !can, func() { v.openRebase(t) })
					g.item(v.textf("ref_rebase_interactive", args), !can || same || t.hash == "" || v.isHeadDescendant(t.hash), func() { v.openInteractiveRebase(t.hash) })
				}
			}
			// 4. Create refs.
			g.group()
			g.item(v.text("ref_new_branch"), !can, func() { v.openRefAction(opBranch, t) })
			g.item(v.text("ref_new_tag"), !can, func() { v.openRefAction(opTag, t) })
		}
		// 5. Manage ref.
		if n != nil {
			g.group()
			if !v.opts.ReadOnly {
				v.trackingMenu(g, n)
				g.item(v.text("ref_rename"), !can, func() { v.openRefAction(opRename, t) })
			}
			v.refPinFilterDeleteItems(g, t, n, args, can)
		}
		// 6. Flat copy.
		g.group()
		g.item(v.text("ref_copy_branches"), false, func() { cx.SetClipboard(t.name) })
		v.customCommandItems(g, []string{"branch", "ref"}, CustomCommandContext{
			WorktreePath: v.path,
			Branch:       branch,
			SHA:          t.hash,
			ShortSHA:     t.hash[:min(len(t.hash), 7)],
			RefName:      t.name,
		})

	case "remotes":
		branch := v.checkedOutBranch()
		label := v.text("ref_checkout")
		if checkout.name != t.name {
			label = v.textf("ref_checkout_branch", map[string]any{"Name": checkout.name})
		}
		// 1. Checkout / Open Worktree / Checkout as Worktree.
		if other := v.otherCheckout(checkout); other != "" && v.opts.OpenWorktree != nil {
			g.item(v.textf("ref_open_worktree", map[string]any{"Worktree": v.worktreeName(other)}), false, func() { v.opts.OpenWorktree(other) })
		} else if !v.opts.ReadOnly {
			if v.canCheckout(checkout) {
				g.item(label, !can, func() { v.openRefAction(opCheckout, checkout) })
			}
			if checkout.group != "branches" || !v.checkedOut(checkout.name) {
				g.item(v.text("ref_worktree"), !can, func() { v.openRefAction(OpWorktree, t) })
			}
		}
		remoteName := refRemote(v.repo.github, t.name)
		if !v.opts.ReadOnly {
			// 2. Pull / Merge / Rebase / Interactive Rebase.
			g.group()
			same := t.hash != "" && t.hash == v.repo.head
			if branch != "" {
				g.item(v.textf("ref_pull", args), !v.canPull(), func() { v.openPull(t.name) })
			}
			g.item(v.textf("ref_merge", args), !can || same, func() { v.openRefAction(opMerge, t) })
			if v.repo.head != "" {
				g.item(v.textf("ref_rebase", args), !can || same, func() { v.openRebase(t) })
				g.item(v.textf("ref_rebase_interactive", args), !can || same || t.hash == "" || v.isHeadDescendant(t.hash), func() { v.openInteractiveRebase(t.hash) })
			}
			// 3. Create refs.
			g.group()
			g.item(v.text("ref_new_branch"), !can, func() { v.openRefAction(opBranch, t) })
			g.item(v.text("ref_new_tag"), !can, func() { v.openRefAction(opTag, t) })
			// 4. Fetch.
			g.group()
			if remoteName != "" {
				remoteBranch := t.name[len(remoteName)+1:]
				g.item(v.textf("ref_fetch_branch", args), !can, func() {
					v.run(opFetch, v.text("fetch_failed"), func(git Git, path string) error {
						return git.FetchBranch(path, remoteName, remoteBranch)
					})
				})
			}
		}
		if n != nil {
			if v.opts.ReadOnly {
				g.group()
			}
			v.refPinFilterDeleteItems(g, t, n, args, can)
		}
		// 5. Flat copy.
		g.group()
		g.item(v.text("ref_copy_remotes"), false, func() { cx.SetClipboard(t.name) })
		v.customCommandItems(g, []string{"branch", "ref"}, CustomCommandContext{
			WorktreePath: v.path,
			Branch:       branch,
			SHA:          t.hash,
			ShortSHA:     t.hash[:min(len(t.hash), 7)],
			RefName:      t.name,
			RemoteName:   remoteName,
		})

	case "tags":
		if !v.opts.ReadOnly {
			// 1. Checkout tag.
			if v.canCheckout(checkout) {
				g.item(v.text("ref_checkout_tags"), !can, func() { v.openRefAction(opCheckout, checkout) })
			}
			// 2. Push / Delete.
			g.group()
			v.tagPushItems(g, t.name)
			if n != nil {
				if d, ok := v.newRefDeletion(t.group, n); ok {
					g.item(v.textf("delete_ref_named", args), !can, func() { v.openRefDeletion(d) })
				}
			}
		}
		if n != nil {
			// 3. Pin / Filter.
			g.group()
			pin := v.text("ref_pin")
			if v.isPinned(t.group, t.name) {
				pin = v.text("ref_unpin")
			}
			g.item(pin, false, func() { v.togglePinned(t.group, t.name) })
			g.check(v.text("ref_filter_commits"), v.isRefFiltered(t.group, t.name), false, func() { v.toggleRefFilter(t.group, t.name) })
		}
		// 4. Flat copy.
		g.group()
		g.item(v.text("ref_copy_tags"), false, func() { cx.SetClipboard(t.name) })
		v.customCommandItems(g, []string{"tag", "ref"}, CustomCommandContext{
			WorktreePath: v.path,
			Branch:       v.checkedOutBranch(),
			SHA:          t.hash,
			ShortSHA:     t.hash[:min(len(t.hash), 7)],
			RefName:      t.name,
		})
	}
	return g.items
}

// refPinFilterDeleteItems appends Pin, Filter Commits, and Delete items for n.
func (v *View) refPinFilterDeleteItems(g *menuGroups, t refTarget, n *refNode, args map[string]any, can bool) {
	pin := v.text("ref_pin")
	if v.isPinned(t.group, t.name) {
		pin = v.text("ref_unpin")
	}
	g.item(pin, false, func() { v.togglePinned(t.group, t.name) })
	g.check(v.text("ref_filter_commits"), v.isRefFiltered(t.group, t.name), false, func() { v.toggleRefFilter(t.group, t.name) })
	if !v.opts.ReadOnly {
		if d, ok := v.newRefDeletion(t.group, n); ok {
			g.item(v.textf("delete_ref_named", args), !can, func() { v.openRefDeletion(d) })
		}
	}
}

// commitRef is a branch, remote branch or tag pointing at a commit, with
// the node it has in the refs pane.
type commitRef struct {
	group string
	node  *refNode
}

// refsAt lists the refs pointing at a commit, the way Fork lists them at
// the top of a commit's menu: its branches, a local branch before the
// remote branch it tracks, then its tags.
func (v *View) refsAt(hash string) []commitRef {
	var branches, tags []commitRef
	for _, group := range []struct {
		key   string
		nodes []*refNode
	}{
		{"branches", v.repo.refTrees.branches},
		{"remotes", v.repo.refTrees.remotes},
		{"tags", v.repo.refTrees.tags},
	} {
		for _, n := range refLeaves(group.nodes) {
			if n.hash != hash {
				continue
			}
			r := commitRef{group: group.key, node: n}
			if group.key == "tags" {
				tags = append(tags, r)
			} else {
				branches = append(branches, r)
			}
		}
	}
	slices.SortStableFunc(branches, v.compareBranchesAt)
	slices.SortFunc(tags, func(a, b commitRef) int { return cmp.Compare(a.node.path, b.node.path) })
	return append(branches, tags...)
}

// compareBranchesAt orders branches at a commit by name, comparing a local
// branch through the remote branch it tracks so the two stay together, and
// the local branch first.
func (v *View) compareBranchesAt(a, b commitRef) int {
	if c := cmp.Compare(v.branchSortName(a), v.branchSortName(b)); c != 0 {
		return c
	}
	if a.group != b.group {
		if a.group == "branches" {
			return -1
		}
		return 1
	}
	return cmp.Compare(a.node.path, b.node.path)
}

// branchSortName names a branch at a commit for sorting: the branch part of
// a remote branch, the branch it tracks for a local branch that tracks one,
// else its name.
func (v *View) branchSortName(r commitRef) string {
	if r.group == "remotes" {
		if remote := refRemote(v.repo.github, r.node.path); remote != "" {
			return r.node.path[len(remote)+1:]
		}
		return r.node.path
	}
	if up := r.node.upstream; up.Remote != "" {
		return up.Branch
	}
	return r.node.path
}

// commitRefsItems adds a submenu for each ref pointing at commit, filled
// with the menu the refs pane gives that ref: its branches, then its tags.
func (v *View) commitRefsItems(cx *core.Scope, g *menuGroups, commit Commit) {
	tags := false
	for _, r := range v.refsAt(commit.Hash) {
		if r.group == "tags" && !tags {
			tags = true
			g.group()
		}
		t, n := nodeTarget(r.group, r.node), r.node
		g.submenu(n.path, false, v.refMenu(cx, t, n))
	}
}

// isHeadAncestor reports whether hash is HEAD or an ancestor of HEAD using the
// precomputed ancestry set (O(1), zero I/O or allocation).
func (v *View) isHeadAncestor(hash string) bool {
	if hash == "" || v.repo.head == "" {
		return false
	}
	if hash == v.repo.head {
		return true
	}
	return v.repo.headAncestors[hash]
}

// isHeadDescendant reports whether hash is a strict descendant of HEAD using
// the precomputed descendant set (O(1), zero I/O or allocation).
func (v *View) isHeadDescendant(hash string) bool {
	if hash == "" || v.repo.head == "" || hash == v.repo.head {
		return false
	}
	return v.repo.headDescendants[hash]
}

// commitFullInfo formats full commit info (SHA, author, date, and message).
func commitFullInfo(c Commit) string {
	var b strings.Builder
	b.WriteString(c.Hash)
	b.WriteByte('\n')
	if c.Author != "" {
		b.WriteString(c.Author)
		if c.AuthorEmail != "" {
			b.WriteString(" <" + c.AuthorEmail + ">")
		}
		b.WriteByte('\n')
	}
	if !c.AuthorDate.IsZero() {
		b.WriteString(c.AuthorDate.Local().Format("2006-01-02 15:04:05 -0700"))
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	b.WriteString(fullMessage(c))
	return b.String()
}

// commitMenu is a history row's context menu for a single commit, aligned 1-to-1
// with Fork 2.25.0: strictly contextual (11 top-level items plus leading ref
// submenus when refs point at the commit).
func (v *View) commitMenu(cx *core.Scope, commit Commit) []core.MenuItem {
	t := commitTarget(commit)
	can := v.canSync()
	hasHead := v.repo.head != ""
	args := map[string]any{"Name": commit.Short, "Current": v.checkedOutName()}
	head := commit.Hash == v.repo.head
	g := &menuGroups{}
	// 1. Leading ref submenu(s) when branches/tags point at this commit.
	v.commitRefsItems(cx, g, commit)
	if !v.opts.ReadOnly {
		g.group()
		// 2-3. Create refs.
		g.shortcut(v.text("ref_new_branch"), "mod+shift+b", !can, func() { v.openRefAction(opBranch, t) })
		g.shortcut(v.text("ref_new_tag"), "mod+shift+g", !can, func() { v.openRefAction(opTag, t) })
		g.group()
		// 5. Contextual branching: ancestor of HEAD shows Interactive Rebase submenu;
		// non-ancestor shows Merge, Rebase & Interactive Rebase onto Here. Followed
		// by Reset whenever HEAD exists (including detached HEAD).
		if hasHead {
			if v.isHeadAncestor(commit.Hash) {
				rebaseBase := rebaseRoot
				if len(commit.Parents) > 0 {
					rebaseBase = commit.Parents[0]
				}
				canSquash := len(commit.Parents) == 1
				squashBase := ""
				if canSquash {
					parent := commit.Parents[0]
					if pi := commitIndex(v.repo.commits, parent); pi >= 0 {
						switch len(v.repo.commits[pi].Parents) {
						case 0:
							squashBase = rebaseRoot
						case 1:
							squashBase = v.repo.commits[pi].Parents[0]
						default:
							canSquash = false
						}
					} else {
						squashBase = parent + "^"
					}
				}
				rewordFn := func() {
					if head {
						v.openRewordHead(commit)
						return
					}
					v.openInteractiveRebaseWithActions(rebaseBase, map[string]RebaseAction{commit.Hash: RebaseReword})
				}
				irItems := []core.MenuItem{
					{
						Label:    v.textf("ref_rebase_interactive_here", args),
						Disabled: !can,
						OnSelect: func() { v.openInteractiveRebase(rebaseBase) },
					},
					{Separator: true},
					{Label: v.text("rebase_quick_actions"), Disabled: true},
					{Label: v.text("reword_commit"), Disabled: !can, OnSelect: rewordFn},
					{
						Label:    v.text("edit_commit"),
						Disabled: !can,
						OnSelect: func() {
							v.openInteractiveRebaseWithActions(rebaseBase, map[string]RebaseAction{commit.Hash: RebaseEdit})
						},
					},
					{
						Label:    v.text("squash_with_parent"),
						Disabled: !can || !canSquash,
						OnSelect: func() {
							v.openInteractiveRebaseWithActions(squashBase, map[string]RebaseAction{commit.Hash: RebaseSquash})
						},
					},
					{
						Label:    v.text("fixup_with_parent"),
						Disabled: !can || !canSquash,
						OnSelect: func() {
							v.openInteractiveRebaseWithActions(squashBase, map[string]RebaseAction{commit.Hash: RebaseFixup})
						},
					},
					{
						Label:    v.text("drop_commit"),
						Disabled: !can,
						OnSelect: func() {
							v.openInteractiveRebaseWithActions(rebaseBase, map[string]RebaseAction{commit.Hash: RebaseDrop})
						},
					},
				}
				g.submenu(v.text("interactive_rebase_menu"), !can, irItems)
			} else {
				g.item(v.textf("ref_merge_here", args), !can || head, func() { v.openRefAction(opMerge, t) })
				g.item(v.textf("ref_rebase_here", args), !can || head, func() { v.openRebase(t) })
				g.item(v.textf("ref_rebase_interactive_onto_here", args), !can || head || v.isHeadDescendant(commit.Hash), func() { v.openInteractiveRebase(commit.Hash) })
			}
			g.item(v.textf("ref_reset_here", args), !can || head, func() { v.openReset(t) })
		}
		g.group()
		// 7-10. Commit actions.
		g.item(v.text("ref_checkout_commit"), !can || head, func() { v.openRefAction(opCheckout, t) })
	} else {
		g.group()
	}
	// Another worktree with its HEAD detached here has no pill to open it from.
	for _, w := range v.repo.checkouts {
		if w.Branch == "" && w.Head == commit.Hash && !samePath(v.git.os(), w.Path, v.path) {
			if v.opts.OpenWorktree != nil {
				g.item(v.textf("ref_open_worktree", map[string]any{"Worktree": v.worktreeName(w.Path)}), false, func() { v.opts.OpenWorktree(w.Path) })
			}
			v.worktreeMenu(cx, g, w)
		}
	}
	if !v.opts.ReadOnly {
		g.item(v.text("ref_cherry_pick"), !can || head, func() { v.openCherryPick(commit) })
		g.item(v.text("ref_revert"), !can, func() { v.openRevert(commit) })
	}
	g.item(v.text("ref_save_patch"), !can, func() { v.saveCommitPatch(commit) })
	g.group()
	// 12. Compare to local changes.
	g.item(v.text("compare_worktree"), false, func() { v.openCompare(commit.Hash, "") })
	// Bisect submenu appears ONLY while a bisect session is active.
	if !v.opts.ReadOnly && (v.repo.operation.Kind == OperationBisect || v.repo.bisect.Active) {
		v.bisectItems(g, commit)
	}
	g.group()
	// 14-15. Flat Copy items directly at top level.
	g.shortcut(v.text("copy_commit_sha"), "mod+c", false, func() { cx.SetClipboard(commit.Hash) })
	g.shortcut(v.text("ref_copy_info"), "mod+shift+c", false, func() { cx.SetClipboard(commitFullInfo(commit)) })
	// Custom Commands ONLY when enabled commit-targeted commands exist.
	v.customCommandItems(g, []string{"commit"}, CustomCommandContext{
		WorktreePath: v.path,
		Branch:       v.checkedOutBranch(),
		SHA:          commit.Hash,
		ShortSHA:     commit.Short,
	})
	return g.items
}

// contiguousOnHead reports whether commits (oldest-first) form an unbroken
// single-parent chain on HEAD with a parent commit below the oldest commit,
// returning that base parent hash.
func (v *View) contiguousOnHead(commits []Commit) (base string, ok bool) {
	if len(commits) < 2 || v.repo.head == "" || !v.isHeadAncestor(commits[len(commits)-1].Hash) {
		return "", false
	}
	if len(commits[0].Parents) != 1 {
		return "", false
	}
	for i := 1; i < len(commits); i++ {
		if len(commits[i].Parents) != 1 || commits[i].Parents[0] != commits[i-1].Hash {
			return "", false
		}
	}
	return commits[0].Parents[0], true
}

// multiCommitMenu is the dedicated context menu when 2 or more commits are
// selected in the history graph (commits is oldest-first).
func (v *View) multiCommitMenu(cx *core.Scope, commits []Commit) []core.MenuItem {
	can := v.canSync()
	n := len(commits)
	args := map[string]any{"Count": n}
	g := &menuGroups{}
	if n == 2 {
		g.item(v.text("compare_selected_multi"), false, func() { v.openCompare(commits[0].Hash, commits[1].Hash) })
		g.group()
	}
	if !v.opts.ReadOnly {
		g.item(v.textf("cherry_pick_multi", args), !can, func() { v.openMultiCommit(multiOpCherryPick, commits) })
		g.item(v.textf("revert_multi", args), !can, func() { v.openMultiCommit(multiOpRevert, commits) })
		if base, ok := v.contiguousOnHead(commits); ok {
			actions := make(map[string]RebaseAction, len(commits)-1)
			for _, c := range commits[1:] {
				actions[c.Hash] = RebaseSquash
			}
			g.item(v.textf("squash_multi", args), !can, func() {
				v.openInteractiveRebaseWithActions(base, actions)
			})
		}
	}
	g.item(v.textf("save_patch_multi", args), !can, func() { v.saveCommitsPatch(commits) })
	g.group()
	g.submenu(v.text("copy_menu"), false, []core.MenuItem{
		{Label: v.text("copy_commit_shas"), OnSelect: func() {
			out := make([]string, len(commits))
			for i, c := range commits {
				out[i] = c.Hash
			}
			cx.SetClipboard(strings.Join(out, "\n"))
		}},
		{Label: v.text("copy_short_shas"), OnSelect: func() {
			out := make([]string, len(commits))
			for i, c := range commits {
				out[i] = c.Short
			}
			cx.SetClipboard(strings.Join(out, "\n"))
		}},
		{Label: v.text("copy_commit_messages"), OnSelect: func() {
			out := make([]string, len(commits))
			for i, c := range commits {
				out[i] = fullMessage(c)
			}
			cx.SetClipboard(strings.Join(out, "\n\n"))
		}},
		{Label: v.text("copy_full_commit_info"), OnSelect: func() {
			out := make([]string, len(commits))
			for i, c := range commits {
				out[i] = commitFullInfo(c)
			}
			cx.SetClipboard(strings.Join(out, "\n---\n"))
		}},
	})
	last := commits[len(commits)-1]
	v.customCommandItems(g, []string{"commit"}, CustomCommandContext{
		WorktreePath: v.path,
		Branch:       v.checkedOutBranch(),
		SHA:          last.Hash,
		ShortSHA:     last.Short,
	})
	return g.items
}

// tagPushItems add pushing a tag to the repository's remotes, a single one
// directly and several in a submenu.
func (v *View) tagPushItems(g *menuGroups, tag string) {
	remotes := slices.Sorted(maps.Keys(v.repo.github))
	can := v.canSync()
	switch len(remotes) {
	case 0:
		return
	case 1:
		name := remotes[0]
		g.item(v.textf("ref_push_tag", map[string]any{"Remote": name}), !can, func() { v.openPushTag(tag, name) })
	default:
		var items []core.MenuItem
		for _, name := range remotes {
			items = append(items, core.MenuItem{Label: v.textf("ref_push_tag", map[string]any{"Remote": name}), Disabled: !can,
				OnSelect: func() { v.openPushTag(tag, name) }})
		}
		g.submenu(v.text("ref_push_tag_multiple"), false, items)
	}
}

// remoteItems add a local branch's fast-forward to its upstream (when behind
// and not diverged), its pull while it is checked out, and its push to its
// upstream's remote or the fallback remote.
func (v *View) remoteItems(g *menuGroups, n *refNode) {
	can := v.canSync()
	branch := v.checkedOutBranch()
	if up := n.upstream; up.Remote != "" {
		name := up.Remote + "/" + up.Branch
		if n.behind > 0 && n.ahead == 0 {
			g.item(v.textf("ref_fast_forward", map[string]any{"Upstream": name}), !can, func() {
				worktree := ""
				if i := slices.IndexFunc(v.repo.checkouts, func(c Checkout) bool { return c.Branch == n.path }); i >= 0 {
					worktree = v.repo.checkouts[i].Path
				}
				branch, rev := n.path, "refs/remotes/"+name
				v.run(opFastForward, v.text("ref_fast_forward_failed"), func(git Git, path string) error {
					return git.FastForward(path, worktree, branch, rev)
				})
			})
		}
		if branch != "" && n.path == branch {
			g.item(v.textf("ref_pull_upstream", map[string]any{"Upstream": name}), !v.canPull(), func() { v.openPullBranch(up) })
		}
	} else if branch != "" && n.path == branch {
		g.item(v.text("pull_menu"), !v.canPull(), v.openPullDialog)
	}
	remote := n.upstream.Remote
	if remote == "" {
		names := slices.Sorted(maps.Keys(v.repo.github))
		if remote = (Remotes{Names: names}).DefaultRemote(); remote == "" && len(names) > 0 {
			remote = names[0]
		}
	}
	if remote != "" {
		g.item(v.textf("ref_push", map[string]any{"Remote": remote}), !can, func() { v.openPush(n.path) })
	}
}

// trackingMenu chooses the remote branch a local branch tracks, or none.
func (v *View) trackingMenu(g *menuGroups, n *refNode) {
	can := v.canSync()
	current := ""
	if n.upstream.Remote != "" {
		current = n.upstream.Remote + "/" + n.upstream.Branch
	}
	branch := n.path
	track := func(upstream string) {
		v.run(opTrack, v.text("ref_tracking_failed"), func(git Git, path string) error {
			return git.SetUpstream(path, branch, upstream)
		})
	}
	var items []core.MenuItem
	for _, r := range refLeaves(v.repo.refTrees.remotes) {
		items = append(items, core.MenuItem{Label: r.path, Checkable: true, Checked: r.path == current, Disabled: !can, OnSelect: func() {
			if r.path != current {
				track(r.path)
			}
		}})
	}
	items = append(items, core.MenuItem{Separator: true}, core.MenuItem{Label: v.text("ref_tracking_none"), Checkable: true, Checked: current == "",
		Disabled: !can, OnSelect: func() {
			if current != "" {
				track("")
			}
		}})
	g.submenu(v.text("ref_tracking"), false, items)
}

// checkoutTarget is what checking out t switches to: the local branch
// tracking a remote branch when there is one, else t.
func (v *View) checkoutTarget(t refTarget) refTarget {
	if t.group != "remotes" {
		return t
	}
	for _, n := range refLeaves(v.repo.refTrees.branches) {
		if n.upstream.Remote != "" && n.upstream.Remote+"/"+n.upstream.Branch == t.name {
			return nodeTarget("branches", n)
		}
	}
	return t
}

// canCheckout reports whether checking out t changes the worktree: a local
// branch no worktree has checked out, or a tag or commit other than the
// detached HEAD's.
func (v *View) canCheckout(t refTarget) bool {
	switch t.group {
	case "branches":
		return !v.checkedOut(t.name)
	case "remotes":
		return true
	}
	return v.checkedOutBranch() != "" || t.hash != v.repo.head
}

// openCheckout checks out t, as a double click does: a local branch
// another worktree has checked out opens that worktree, one switches at once
// when the worktree was read without changes, and anything else asks first.
// It does nothing when that would change nothing or a write may not start.
func (v *View) openCheckout(t refTarget) {
	t = v.checkoutTarget(t)
	if path := v.otherCheckout(t); path != "" && v.opts.OpenWorktree != nil {
		v.opts.OpenWorktree(path)
		return
	}
	if v.opts.ReadOnly || !v.canSync() || !v.canCheckout(t) {
		return
	}
	if t.group == "branches" && v.current.loaded && !v.hasCurrentChanges() {
		v.switchBranch(t.name)
		return
	}
	v.openRefAction(opCheckout, t)
}

// otherCheckout is the path of the worktree other than the shown one that
// has the local branch t checked out, or empty.
func (v *View) otherCheckout(t refTarget) string {
	if t.group != "branches" {
		return ""
	}
	c, _ := v.otherWorktree(t.name)
	return c.Path
}

// switchBranch checks out a local branch in the worktree.
func (v *View) switchBranch(branch string) {
	v.run(opSwitch, v.text("switch_failed"), func(git Git, path string) error {
		return git.Checkout(path, CheckoutOptions{Branch: branch})
	})
}

// openRefAction opens the dialog of op on t, suggesting a new branch named
// after a remote branch and a worktree beside the main one named after its
// branch. A rebase uses its own dialog, which reads what it moves first.
func (v *View) openRefAction(op string, t refTarget) {
	if op == opRebase {
		v.openRebase(t)
		return
	}
	a := refAction{open: true, op: op, target: t, checkout: true}
	if op == opMerge {
		a.merge = mergeChoice(v.state.MergeChoice)
		if a.merge < mergeDefault || a.merge > mergeNoCommit {
			a.merge = mergeDefault
		}
	}
	if t.group == "remotes" && (op == opCheckout || op == OpWorktree) {
		if remote := refRemote(v.repo.github, t.name); remote != "" {
			a.name = t.name[len(remote)+1:]
		} else {
			_, a.name, _ = strings.Cut(t.name, "/")
		}
	}
	if op == opRename {
		a.name = t.name
	}
	if op == OpWorktree {
		a.suggested = v.suggestedPath(t, a.name)
		a.path = a.suggested
	}
	v.action = a
	v.invalidate()
}

// suggestedPath is a directory for a new worktree checking out t, or a new
// branch name at it, beside the main worktree and named after both.
func (v *View) suggestedPath(t refTarget, name string) string {
	main := v.path
	if len(v.repo.checkouts) > 0 {
		main = v.repo.checkouts[0].Path
	}
	if t.group == "branches" || name == "" {
		name = t.name
	}
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\: `, r) {
			return '-'
		}
		return r
	}, name)
	goos := v.git.os()
	return host.Join(goos, host.Dir(goos, main), host.Base(goos, main)+"-"+name)
}

// actionReady reports whether the dialog's write can run as filled in,
// with the problem to show when a name is taken.
func (v *View) actionReady() (ready bool, problem string) {
	a := v.action
	name := strings.TrimSpace(a.name)
	switch {
	case (a.op == opBranch || a.op == opTag || a.op == opRename) && name == "", a.op == OpWorktree && strings.TrimSpace(a.path) == "",
		a.op == opRename && name == a.target.name:
		return false, ""
	case a.op == opTag && hasRef(v.repo.refTrees.tags, name):
		return false, v.textf("ref_tag_exists", map[string]any{"Name": name})
	case a.op != opTag && name != "" && hasRef(v.repo.refTrees.branches, name):
		return false, v.textf("ref_branch_exists", map[string]any{"Name": name})
	}
	return true, ""
}

// refActionDialog asks for what a refs menu's write needs before running
// it.
func (v *View) refActionDialog(cx *core.Scope) core.Node {
	a := &v.action
	args := func() map[string]any { return map[string]any{"Name": a.target.name, "Current": v.checkedOutName()} }
	// A checkout's text depends on what it checks out.
	key := func() string {
		k := "ref_" + a.op
		if a.op == opCheckout {
			k += "_" + a.target.group
		}
		return k
	}
	ready := func() bool {
		ok, _ := v.actionReady()
		return ok && v.canSync()
	}
	run := func() {
		a.open = false
		v.runRefAction()
	}
	return v.dialogNode(cx, dialogSpec{open: &a.open, width: 440, testID: "ref-action-dialog",
		title:       func() string { return v.textf(key()+"_title", args()) },
		description: func() string { return v.textf(key()+"_description", args()) },
		body: func(cx *core.Scope) []core.Node {
			colors := ui.ColorsOf(cx)
			field := func(label string, value *string, placeholder string, focus bool, changed func()) core.Node {
				input := v.textField(value, label, placeholder, focus, func() {
					if ready() {
						run()
					}
				}, "field-"+label)
				if changed != nil {
					in := input.(ui.Input)
					in.OnChange = func(s string) {
						*value = s
						changed()
						v.edited()
					}
					input = in
				}
				return formField(cx, refLabelWidth, label, nil, input)
			}
			var nodes []core.Node
			switch a.op {
			case opCheckout:
				nodes = append(nodes, formField(cx, refLabelWidth, v.text("ref_checkout_target_"+a.target.group), nil, v.targetChoice(cx, a.target)))
				if a.target.group == "remotes" {
					nodes = append(nodes, field(v.text("ref_branch_name"), &a.name, v.text("ref_detached"), true, nil))
				}
				nodes = append(nodes, formField(cx, refLabelWidth, v.text("ref_local_changes"), nil, radios(v, &a.changes, v.text("ref_local_changes"), []radioChoice[LocalChanges]{
					{KeepChanges, v.text("ref_keep_changes")}, {StashChanges, v.text("ref_stash_changes")}, {DiscardChanges, v.text("ref_discard_changes")},
				}, nil)))
			case OpWorktree:
				if a.target.group == "branches" {
					nodes = append(nodes, formField(cx, refLabelWidth, v.text("sync_branch"), nil, branchChoice(cx, a.target.name)))
				} else {
					// The suggested directory follows the name until edited.
					nodes = append(nodes, field(v.text("ref_branch_name"), &a.name, v.text("ref_detached"), true, func() {
						if a.path == a.suggested {
							a.suggested = v.suggestedPath(a.target, a.name)
							a.path = a.suggested
						}
					}))
				}
				nodes = append(nodes, field(v.text("ref_path"), &a.path, "", a.target.group == "branches", nil))
			case opRename:
				nodes = append(nodes, field(v.text("ref_branch_name"), &a.name, "", true, nil))
			case opBranch:
				nodes = append(nodes, field(v.text("ref_branch_name"), &a.name, "", true, nil),
					v.formOption(refLabelWidth, &a.checkout, v.text("ref_checkout_created"), nil))
			case opTag:
				nodes = append(nodes, field(v.text("ref_tag_name"), &a.name, "", true, nil),
					field(v.text("ref_tag_message"), &a.message, v.text("ref_tag_lightweight"), false, nil))
			case opMerge:
				nodes = append(nodes, formField(cx, refLabelWidth, v.text("ref_merge_type"), nil, radios(v, &a.merge, v.text("ref_merge_type"), []radioChoice[mergeChoice]{
					{mergeDefault, v.text("ref_merge_default")}, {mergeNoFF, v.text("ref_no_ff")},
					{mergeSquash, v.text("ref_merge_squash")}, {mergeNoCommit, v.text("ref_merge_no_commit")},
				}, func() {
					v.state.MergeChoice = int(a.merge)
					v.saveState()
				})), v.formOption(refLabelWidth, &a.options.Stash, v.text("pull_stash"), nil))
			}
			problem := core.Text{ContentFunc: func() string {
				v.watch()
				_, p := v.actionReady()
				return p
			}, Style: core.Style{FontSize: 13}, StyleFunc: textStyle(colors.Danger)}
			return append(nodes, problem)
		},
		actions: func(cx *core.Scope) []core.Node {
			return []core.Node{v.cancelButton(&a.open), v.confirmButton(v.text("ref_"+a.op+"_confirm"), ready, run, "confirm")}
		},
		confirm: func() {
			if ready() {
				run()
			}
		}})
}

// runRefAction runs the dialog's write.
func (v *View) runRefAction() {
	a := v.action
	t, name := a.target, strings.TrimSpace(a.name)
	checkout := CheckoutOptions{Branch: name, Start: t.rev(), Track: t.group == "remotes" && name != ""}
	switch a.op {
	case opCheckout:
		op := opCheckout
		switch t.group {
		case "branches":
			op, checkout = opSwitch, CheckoutOptions{Branch: t.name}
		case "tags", "commit":
			checkout = CheckoutOptions{Start: t.rev()}
		}
		checkout.Changes = a.changes
		v.run(op, v.text("ref_checkout_failed"), func(git Git, path string) error { return git.Checkout(path, checkout) })
	case OpWorktree:
		if t.group == "branches" {
			checkout = CheckoutOptions{Branch: t.name}
		}
		dir := strings.TrimSpace(a.path)
		v.run(OpWorktree, v.text("ref_worktree_failed"), func(git Git, path string) error { return git.AddWorktree(path, dir, checkout) })
	case opMerge:
		o := a.options
		o.NoFastForward = a.merge == mergeNoFF
		o.Squash = a.merge == mergeSquash
		o.NoCommit = a.merge == mergeNoCommit
		v.run(opMerge, v.text("ref_merge_failed"), func(git Git, path string) error { return git.Merge(path, t.rev(), o) })
	case opBranch:
		v.run(opBranch, v.text("ref_branch_failed"), func(git Git, path string) error {
			if a.checkout {
				return git.Checkout(path, CheckoutOptions{Branch: name, Start: t.rev()})
			}
			return git.CreateBranch(path, name, t.rev())
		})
	case opRename:
		v.run(opRename, v.text("ref_rename_failed"), func(git Git, path string) error { return git.RenameBranch(path, t.name, name) })
	case opTag:
		v.run(opTag, v.text("ref_tag_failed"), func(git Git, path string) error { return git.CreateTag(path, name, t.rev(), a.message) })
	}
}

// targetChoice shows what a dialog acts on: a commit's short hash and
// subject, or a ref's name with its group's mark.
func (v *View) targetChoice(cx *core.Scope, t refTarget) core.Node {
	colors := ui.ColorsOf(cx)
	icon := lucide.GitBranch
	switch t.group {
	case "commit":
		hash := line(t.name, 13, ui.Regular, colors.Muted)
		hash.Style.FlexShrink = core.NoShrink
		return row(8, tintedIcon(lucide.GitCommitVertical, 14, colors.Muted), hash, line(t.subject, 13, ui.Regular, colors.Text))
	case "remotes":
		icon = remoteIcon(v.repo.github, refRemote(v.repo.github, t.name))
	case "tags":
		icon = lucide.Tag
	}
	return choice(cx, icon, t.name)
}
