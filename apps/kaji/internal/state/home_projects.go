package state

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type HomeProject struct {
	Project       protocol.Project
	Pinned, Draft bool
	Branch, Owner string
	Latest        time.Time
	Checkout      *protocol.CheckoutStatus
}

// ProjectChoices ranks projects by activity, but only reports changes from
// the project's own checkout. A task's worktree can be on another branch.
func (h *HomeState) ProjectChoices(query string) []HomeProject {
	host, b := h.app.ActiveHostID.Get(), h.dispatches.Get()
	latest := map[string]time.Time{}
	bases := map[string]protocol.Workspace{}
	for _, w := range h.app.Workspaces.Get() {
		if w.Archived {
			continue
		}
		if w.UpdatedAt.After(latest[w.ProjectID]) {
			latest[w.ProjectID] = w.UpdatedAt
		}
		if w.Kind != protocol.WorkspaceKindWorktree && w.ArenaGroupID == "" {
			path := filepath.Clean(w.Cwd)
			if old, ok := bases[path]; !ok || w.UpdatedAt.After(old.UpdatedAt) {
				bases[path] = w
			}
		}
	}
	var list []HomeProject
	terms := strings.Fields(strings.ToLower(query))
	for _, p := range h.app.Projects.Get() {
		key := homeKey(host, &p)
		w := bases[filepath.Clean(p.Path)]
		entry := HomeProject{Project: p, Pinned: b.Pinned[key], Draft: b.Drafts[key] != "" || len(b.Attachments[key]) > 0,
			Branch: cmp.Or(b.Branches[key], p.DefaultBranch), Latest: latest[p.ID], Checkout: w.CheckoutStatus}
		repo, _ := ParseRepoRef(p.RemoteURL)
		entry.Owner, _, _ = strings.Cut(repo, "/")
		haystack := strings.ToLower(p.Name + " " + p.Path + " " + entry.Branch + " " + repo)
		if !slices.ContainsFunc(terms, func(term string) bool { return !strings.Contains(haystack, term) }) {
			list = append(list, entry)
		}
	}
	slices.SortStableFunc(list, func(a, b HomeProject) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		return cmp.Or(b.Latest.Compare(a.Latest), strings.Compare(a.Project.Name, b.Project.Name), strings.Compare(a.Project.Path, b.Project.Path))
	})
	return list
}

func (h *HomeState) ToggleProjectPin(p protocol.Project) {
	key := homeKey(h.app.ActiveHostID.GetUntracked(), &p)
	b := h.dispatches.GetUntracked().copy()
	if b.Pinned[key] {
		delete(b.Pinned, key)
	} else {
		b.Pinned[key] = true
	}
	h.save(b)
}

func (h *HomeState) BaseBranch() string {
	p := h.Project()
	if p == nil || !p.IsGitRepo {
		return ""
	}
	return cmp.Or(h.dispatches.Get().Branches[homeKey(h.app.ActiveHostID.Get(), p)], p.DefaultBranch)
}

func (h *HomeState) SetBaseBranch(branch string) {
	p := core.Untracked(h.app.Scope, h.Project)
	if p == nil || !p.IsGitRepo {
		return
	}
	host := h.app.ActiveHostID.GetUntracked()
	key := homeKey(host, p)
	b := h.dispatches.GetUntracked().copy()
	b.Selected[host] = p.ID
	if branch == "" {
		delete(b.Branches, key)
	} else {
		b.Branches[key] = branch
	}
	if h.save(b) {
		h.project.Set(p.ID)
		h.interaction++
	}
}

// LoadBranches requests the selected checkout, independent of the last open workspace.
func (h *HomeState) LoadBranches(cx *core.Scope, done func([]string, error)) {
	s := h.app
	p, cl := core.Untracked(s.Scope, h.Project), s.Client()
	if p == nil || cl == nil {
		done(nil, errors.New(locales.DaemonNotConnected(s.Scope)))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	cx.Cleanup(cancel)
	go func() {
		defer cancel()
		branches, err := cl.CheckoutBranches(ctx, p.Path)
		cx.Post(func() {
			if cl != s.Client() {
				done(nil, errors.New(locales.DaemonNotConnected(cx)))
				return
			}
			done(branches, err)
		})
	}()
}

// OpenProjectPane targets the checkout selected in the dispatch bar, even
// when the last workspace was a different worktree.
func (h *HomeState) OpenProjectPane(pane PaneKind) {
	s := h.app
	p := core.Untracked(s.Scope, h.Project)
	if p == nil || s.Client() == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	if id := projectBaseWorkspace(s.Workspaces.GetUntracked(), p.Path); id != "" {
		s.OpenWorkspacePane(id, pane)
		return
	}
	req := protocol.CreateWorkspaceRequest{ProjectID: p.ID, Cwd: p.Path}
	if pane == PaneTerminal {
		s.CreateWorkspaceWithTerminal(req, "", nil)
		return
	}
	s.CreateWorkspaceInPane(req, pane, nil)
}

type projectLayout struct {
	Grouped bool
	Order   []string
}

type HomeProjectGroup struct {
	Key, Owner string
	Items      []HomeProject
}

func (h *HomeState) GroupByOwner() bool {
	return h.dispatches.Get().Layouts[h.app.ActiveHostID.Get()].Grouped
}

func (h *HomeState) ToggleOwnerGroups() {
	host := h.app.ActiveHostID.GetUntracked()
	b := h.dispatches.GetUntracked().copy()
	layout := b.Layouts[host]
	layout.Grouped = !layout.Grouped
	b.Layouts[host] = layout
	h.save(b)
}

// ProjectGroups keeps pins separate. Search stays flat so Return always
// selects the first visible result, regardless of the saved group order.
func (h *HomeState) ProjectGroups(query string) []HomeProjectGroup {
	layout := h.dispatches.Get().Layouts[h.app.ActiveHostID.Get()]
	grouped := layout.Grouped && strings.TrimSpace(query) == ""
	var groups []HomeProjectGroup
	index := map[string]int{}
	for _, item := range h.ProjectChoices(query) {
		key, owner := "all", ""
		if item.Pinned {
			key = "pinned"
		} else if grouped {
			owner = item.Owner
			key = "owner-" + owner
		}
		i, ok := index[key]
		if !ok {
			i = len(groups)
			index[key] = i
			groups = append(groups, HomeProjectGroup{Key: key, Owner: owner})
		}
		groups[i].Items = append(groups[i].Items, item)
	}
	if grouped {
		ranks := map[string]int{}
		for i, owner := range layout.Order {
			ranks[owner] = i + 1
		}
		rank := func(g HomeProjectGroup) int {
			if g.Key == "pinned" {
				return 0
			}
			if i := ranks[g.Owner]; i != 0 {
				return i
			}
			if g.Owner == "" {
				return len(layout.Order) + 2
			}
			return len(layout.Order) + 1
		}
		slices.SortStableFunc(groups, func(a, b HomeProjectGroup) int {
			return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a.Owner, b.Owner))
		})
	}
	return groups
}

func (h *HomeState) MoveOwner(owner string, delta int) {
	var order []string
	for _, g := range h.ProjectGroups("") {
		if strings.HasPrefix(g.Key, "owner-") {
			order = append(order, g.Owner)
		}
	}
	i := slices.Index(order, owner)
	if i < 0 || i+delta < 0 || i+delta >= len(order) {
		return
	}
	order[i], order[i+delta] = order[i+delta], order[i]
	host := h.app.ActiveHostID.GetUntracked()
	b := h.dispatches.GetUntracked().copy()
	b.Layouts[host] = projectLayout{Grouped: true, Order: order}
	h.save(b)
}
