package state

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Only persist explicit composer selections. Provider credentials and environment overrides never belong in a draft.
type HomeDispatch struct {
	Rules                                                     []protocol.AppliedRule
	Attachments                                               []protocol.SessionAttachment
	Key, HostID, HostName, ProjectID, ProjectName, Path, Text string
	Provider, Model, Mode, Thinking                           string
	Worktree                                                  bool
	Automatic                                                 bool
	Count                                                     int
	BaseWorkspaceID, BaseBranch, BaseTitle                    string
	Revision                                                  int
	Stage                                                     protocol.CreationStage
	// Failed is set once the daemon says that the creation failed in Stage and left nothing behind. A dispatch whose answer was lost has an Error without it: it may have started.
	Failed   bool
	Error    string
	Failures []protocol.ArenaLaneFailure
}

type dispatchBook struct {
	Layouts     map[string]projectLayout
	Pinned      map[string]bool
	Branches    map[string]string
	Arenas      map[string]protocol.ArenaLaunchRequest
	Selected    map[string]string
	Drafts      map[string]string
	Attachments map[string][]protocol.SessionAttachment
	Records     []HomeDispatch
	Restored    map[string]HomeDispatch
}

func (b dispatchBook) copy() dispatchBook {
	b.Layouts = maps.Clone(b.Layouts)
	if b.Layouts == nil {
		b.Layouts = map[string]projectLayout{}
	}
	b.Pinned = maps.Clone(b.Pinned)
	if b.Pinned == nil {
		b.Pinned = map[string]bool{}
	}
	b.Branches = maps.Clone(b.Branches)
	if b.Branches == nil {
		b.Branches = map[string]string{}
	}
	b.Arenas = maps.Clone(b.Arenas)
	if b.Arenas == nil {
		b.Arenas = make(map[string]protocol.ArenaLaunchRequest)
	}
	b.Attachments = maps.Clone(b.Attachments)
	if b.Attachments == nil {
		b.Attachments = map[string][]protocol.SessionAttachment{}
	}
	b.Selected = maps.Clone(b.Selected)
	b.Drafts = maps.Clone(b.Drafts)
	b.Records = slices.Clone(b.Records)
	b.Restored = maps.Clone(b.Restored)
	if b.Selected == nil {
		b.Selected = map[string]string{}
	}
	if b.Drafts == nil {
		b.Drafts = map[string]string{}
	}
	if b.Restored == nil {
		b.Restored = map[string]HomeDispatch{}
	}
	return b
}

func (h *HomeState) save(b dispatchBook) bool {
	if err := h.dispatches.Set(b); err != nil {
		h.app.NotifyError(err.Error())
		return false
	}
	return true
}

func homeKey(host string, p *protocol.Project) string {
	if p == nil {
		return hostDraftKey(host, "home:unassigned")
	}
	return hostDraftKey(host, "home:"+p.ID+"\x00"+p.Path)
}

func (h *HomeState) Draft() string {
	p := h.Project()
	return h.dispatches.Get().Drafts[homeKey(h.app.ActiveHostID.Get(), p)]
}

func (h *HomeState) SetDraft(text string) {
	p := core.Untracked(h.app.Scope, h.Project)
	host := h.app.ActiveHostID.GetUntracked()
	key := homeKey(host, p)
	b := h.dispatches.GetUntracked().copy()
	if b.Drafts[key] == text {
		return
	}
	h.interaction++
	if text == "" {
		delete(b.Drafts, key)
	} else {
		b.Drafts[key] = text
		if p != nil {
			b.Selected[host] = p.ID
		}
	}
	if h.save(b) && text != "" && p != nil {
		h.project.Set(p.ID)
	}
}

func (h *HomeState) takeDispatch() (HomeDispatch, bool) {
	s := h.app
	p := core.Untracked(s.Scope, h.Project)
	if p == nil {
		return HomeDispatch{}, false
	}
	host := s.ActiveHostID.GetUntracked()
	key := homeKey(host, p)
	b := h.dispatches.GetUntracked().copy()
	text := b.Drafts[key]
	if strings.TrimSpace(text) == "" || h.uploading.GetUntracked()[key] > 0 {
		return HomeDispatch{}, false
	}
	cfg := h.Config.GetUntracked()
	r := HomeDispatch{Rules: s.taskRules(p.ID), Attachments: b.Attachments[key], Key: newIdempotencyKey(protocol.CreationKindWorkspace), HostID: host, HostName: core.Untracked(s.Scope, s.ActiveHostName), ProjectID: p.ID, ProjectName: p.Name, Path: p.Path, Text: text, Provider: cfg.Provider, Model: cfg.Model, Mode: cfg.Mode, Thinking: cfg.ThinkingOption, Count: h.Count.GetUntracked(), Worktree: h.Worktree.GetUntracked(), Automatic: core.Untracked(s.Scope, h.Placed), Stage: protocol.CreationStageWorkspace}
	if p.IsGitRepo && (r.Worktree || r.Count > 1) {
		r.BaseBranch = cmp.Or(b.Branches[key], p.DefaultBranch)
	}
	if r.Count > 1 {
		all := s.Workspaces.GetUntracked()
		r.BaseWorkspaceID = projectBaseWorkspace(all, p.Path)
		for _, w := range all {
			if w.ID == r.BaseWorkspaceID {
				r.BaseBranch = cmp.Or(r.BaseBranch, w.BaseBranch)
				r.BaseTitle = w.Title
				break
			}
		}
	}
	// Sending an unedited recovery must replay its receipt, including after a lost response.
	if prev, ok := b.Restored[key]; ok && prev.matchesDraft(r, b.Branches[key]) {
		r = prev
		r.Text, r.Failed = text, false
	}
	delete(b.Restored, key)
	delete(b.Attachments, key)
	delete(b.Drafts, key)
	b.Records = append(b.Records, r)
	h.interaction++
	return r, h.save(b)
}

func (prev HomeDispatch) matchesDraft(r HomeDispatch, selectedBranch string) bool {
	// Receipts from before the branch picker left the base to the daemon.
	sameBranch := prev.BaseBranch == r.BaseBranch || (prev.BaseBranch == "" && selectedBranch == "")
	return sameBranch && prev.Count == r.Count && prev.Worktree == r.Worktree && prev.Automatic == r.Automatic &&
		prev.Provider == r.Provider && prev.Model == r.Model && prev.Mode == r.Mode && prev.Thinking == r.Thinking &&
		strings.TrimSpace(prev.Text) == strings.TrimSpace(r.Text) && slices.Equal(prev.Attachments, r.Attachments)
}

func (h *HomeState) Dispatches() []HomeDispatch {
	host := h.app.ActiveHostID.Get()
	var rows []HomeDispatch
	for _, r := range h.dispatches.Get().Records {
		if r.HostID == host {
			rows = append(rows, r)
		}
	}
	return rows
}

// AllDispatches are the records of every host, where Dispatches has the active host's alone.
func (h *HomeState) AllDispatches() []HomeDispatch { return h.dispatches.Get().Records }

func (h *HomeState) Running(key string) bool { return h.running.Get()[key] }

func (h *HomeState) CanDispatch(r HomeDispatch) bool {
	p := h.Project()
	return !h.Running(r.Key) && r.HostID == h.app.ActiveHostID.Get() && p != nil && p.ID == r.ProjectID && p.Path == r.Path
}

func (h *HomeState) lookup(key string) (dispatchBook, int) {
	b := h.dispatches.GetUntracked().copy()
	return b, slices.IndexFunc(b.Records, func(r HomeDispatch) bool { return r.Key == key })
}

func (h *HomeState) RestoreDispatch(key string) bool {
	b, i := h.lookup(key)
	if i < 0 || !h.CanDispatch(b.Records[i]) || h.Draft() != "" || len(h.Attachments()) > 0 || h.Uploading() {
		return false
	}
	r := b.Records[i]
	k := homeKey(r.HostID, h.Project())
	b.Attachments[k] = r.Attachments
	b.Drafts[k] = r.Text
	b.Restored[k] = r
	if r.Worktree || r.Count > 1 {
		b.Branches[k] = r.BaseBranch
	}
	b.Selected[r.HostID] = r.ProjectID
	b.Records = slices.Delete(b.Records, i, i+1)
	if !h.save(b) {
		return false
	}
	h.SetProject(r.ProjectID)
	h.configChosen = true
	h.Config.Set(r.config())
	h.Count.Set(r.Count)
	h.SetWorktree(r.Worktree)
	h.FocusDispatch.Set(true)
	return true
}

func RepairSetting(message string, stage protocol.CreationStage) string {
	msg := strings.ToLower(message)
	switch {
	case strings.Contains(msg, "daemon"), strings.Contains(msg, "protocol version"):
		return "daemon.status"
	case strings.Contains(msg, "ssh"), strings.Contains(msg, "connection"), strings.Contains(msg, "offline"):
		return SettingsHosts
	case strings.Contains(msg, "api key"), strings.Contains(msg, "credentials"), strings.Contains(msg, "provider"), strings.Contains(msg, "login"), strings.Contains(msg, "auth"):
		return SettingsProviders
	case strings.Contains(msg, "model"):
		return SettingsModels
	case strings.Contains(msg, "worktree"):
		return SettingsWorktrees
	case stage == protocol.CreationStageSession:
		return SettingsProviders
	case stage == protocol.CreationStageWorkspace:
		return SettingsWorktrees
	}
	return ""
}
func (h *HomeState) Repair(key string) {
	b, i := h.lookup(key)
	if i < 0 || h.Running(key) {
		return
	}
	r := b.Records[i]
	if r.HostID != h.app.ActiveHostID.GetUntracked() {
		return
	}
	if id := r.RepairTarget(); id != "" {
		h.interaction++
		h.app.OpenSetting(id)
	}
}
func (r HomeDispatch) RepairTarget() string {
	if r.Error == "" && len(r.Failures) == 0 {
		return ""
	}
	msg := r.Error
	for _, f := range r.Failures {
		msg += " " + f.Error
	}
	return RepairSetting(msg, r.Stage)
}

func (h *HomeState) RetryDispatch(key string) bool {
	b, i := h.lookup(key)
	if i < 0 || !h.CanDispatch(b.Records[i]) {
		return false
	}
	b.Records[i].Failed = false
	h.save(b)
	h.launch(b.Records[i], true)
	return true
}

// NoWorktree reports whether the task failed for certain while its own worktree was made, so that it can start in the project's folder instead.
func (r HomeDispatch) NoWorktree() bool {
	return r.Failed && r.Worktree && r.Count <= 1 && r.Stage == protocol.CreationStageWorkspace
}

// DispatchInPlace starts a task whose worktree could not be made in the project's folder, on this host. It is a new creation: the key of the failed one stands for the worktree.
func (h *HomeState) DispatchInPlace(key string) bool {
	b, i := h.lookup(key)
	if i < 0 || !h.CanDispatch(b.Records[i]) || !b.Records[i].NoWorktree() {
		return false
	}
	r := &b.Records[i]
	r.Key = newIdempotencyKey(protocol.CreationKindWorkspace)
	r.Worktree, r.Automatic, r.Failed = false, false, false
	r.BaseBranch, r.Error, r.Revision = "", "", 0
	if !h.save(b) {
		return false
	}
	h.launch(*r, true)
	return true
}

func (h *HomeState) DismissDispatch(key string) {
	b, i := h.lookup(key)
	if i < 0 || h.Running(key) || b.Records[i].HostID != h.app.ActiveHostID.GetUntracked() {
		return
	}
	b.Records = slices.Delete(b.Records, i, i+1)
	h.save(b)
}

func (h *HomeState) progress(snap protocol.CreationSnapshot) {
	if !h.running.GetUntracked()[snap.IdempotencyKey] {
		return
	}
	b, i := h.lookup(snap.IdempotencyKey)
	if i < 0 || snap.Revision <= b.Records[i].Revision {
		return
	}
	r := &b.Records[i]
	r.Revision = snap.Revision
	switch snap.Phase {
	case protocol.CreationWorkspaceReady:
		r.Stage = protocol.CreationStageSession
	case protocol.CreationSessionReady, protocol.CreationPromptStarted:
		r.Stage = protocol.CreationStagePrompt
	case protocol.CreationFailed:
		r.Stage = snap.FailedStage
	}
	r.Failed = snap.Phase == protocol.CreationFailed && !snap.OutcomeUnknown
	h.save(b)
}

func (r HomeDispatch) config() protocol.SessionConfig {
	return protocol.SessionConfig{Provider: r.Provider, Model: r.Model, Mode: r.Mode, ThinkingOption: r.Thinking}
}

func (r HomeDispatch) arena() protocol.ArenaLaunchRequest {
	req := protocol.ArenaLaunchRequest{Rules: r.Rules, Attachments: r.Attachments, IdempotencyKey: r.Key, Cwd: r.Path, Prompt: strings.TrimSpace(r.Text), BaseWorkspaceID: r.BaseWorkspaceID, BaseBranch: r.BaseBranch, Title: r.BaseTitle}
	for i := 0; i < r.Count; i++ {
		req.Slots = append(req.Slots, protocol.ArenaSlot{Provider: r.Provider, Model: r.Model, Mode: r.Mode, ThinkingOption: r.Thinking, Label: "Lane " + string(rune('A'+i)) + " · " + r.Provider})
	}
	return req
}

func (h *HomeState) launch(r HomeDispatch, stay bool) {
	s := h.app
	active := maps.Clone(h.running.GetUntracked())
	active[r.Key] = true
	h.running.Set(active)
	generation := h.interaction
	incompatible := errors.New(locales.DaemonUpdateIncompatible(s.Scope))
	go func() {
		var one protocol.CreateWorkspaceResponse
		var arena protocol.ArenaLaunchResponse
		// The lanes of an arena are created one after the other.
		timeout := creationTimeout * time.Duration(max(r.Count, 1))
		if r.Automatic {
			timeout = max(timeout, protocol.PlacedWorktreeTimeout)
		}
		err := s.callOnHost(r.HostID, timeout, func(ctx context.Context, cl *client.Client) error {
			var err error
			if len(r.Attachments) > 0 && !cl.ServerInfo().Features.DispatchAttachments {
				return incompatible
			}
			if r.Count > 1 {
				if !cl.ServerInfo().Features.IdempotentArena {
					return incompatible
				}
				arena, err = cl.LaunchArena(ctx, r.arena())
			} else {
				cfg := r.config()
				cfg.Rules = r.Rules
				var placement *protocol.PlacementRequest
				if r.Automatic {
					placement = &protocol.PlacementRequest{}
				}
				one, err = cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Placement: placement, InitialAttachments: r.Attachments, IdempotencyKey: r.Key, Subscribe: true, ProjectID: r.ProjectID, Cwd: r.Path, CreateWorktree: r.Worktree, BaseBranch: r.BaseBranch, InitialSession: &cfg, InitialPrompt: strings.TrimSpace(r.Text)})
			}
			return err
		})
		s.Scope.Post(func() {
			b, i := h.lookup(r.Key)
			active := maps.Clone(h.running.GetUntracked())
			delete(active, r.Key)
			h.running.Set(active)
			if i < 0 {
				return
			}
			if err != nil {
				b.Records[i].Error = err.Error()
				h.save(b)
				return
			}
			if len(arena.Failures) > 0 {
				b.Records[i].Failures = arena.Failures
				b.Records[i].Error = ""
			} else {
				b.Records = slices.Delete(b.Records, i, i+1)
			}
			h.save(b)
			if s.ActiveHostID.GetUntracked() != r.HostID {
				return
			}
			if one.Host != nil {
				// The app stays with the daemon that places the work, so that the next task has the same choice of hosts.
				s.notifyPlaced(*one.Host, one.Workspace.ID)
				return
			}
			open := !stay && generation == h.interaction && s.HomeShown() && h.CanDispatch(r) && h.Draft() == "" && len(h.Attachments()) == 0 && !h.Uploading()
			if r.Count > 1 {
				if len(arena.Lanes) > 0 {
					s.applyArenaLaunch(arena, open && len(arena.Failures) == 0)
				}
			} else {
				s.upsertWorkspace(one.Workspace)
				if one.Session != nil {
					s.upsertSession(*one.Session)
				}
				if open {
					s.SelectWorkspace(one.Workspace.ID)
					if one.Session != nil {
						s.SelectSession(one.Session.ID)
					}
				} else if one.Session != nil {
					s.notifyBackgroundStart(*one.Session)
				}
			}
			s.RefreshAll()
		})
	}()
}
