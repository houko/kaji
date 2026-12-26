package state

import (
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BrowserElementPick captures visual + structural context of a clicked DOM element
// in Orca-style Browser Design Mode.
type BrowserElementPick struct {
	Tag      string            `json:"tag"`
	ID       string            `json:"id"`
	Classes  string            `json:"classes"`
	Selector string            `json:"selector"`
	Text     string            `json:"text"`
	HTML     string            `json:"html"`
	Styles   map[string]string `json:"styles"`
	Rect     struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
		W float64 `json:"w"`
		H float64 `json:"h"`
	} `json:"rect"`
	URL            string `json:"url"`
	ScreenshotData string `json:"screenshotData,omitempty"`
}

// EffectiveBoardStatus computes a workspace's Orca Kanban column: the column of the board card it was started for, else its explicit status, else derived from its sessions.
func (s *AppState) EffectiveBoardStatus(ws protocol.Workspace) protocol.WorkspaceBoardStatus {
	if card, ok := s.Boards.CardForWorkspace(ws); ok {
		return card.Status
	}
	if ws.BoardStatus != "" {
		return ws.BoardStatus
	}
	var hasRunning, hasAttention, hasCompleted bool
	if s.wsSessionSummary != nil && s.Scope != nil {
		idx := core.Untracked(s.Scope, s.wsSessionSummary.Get)
		if st, ok := idx.byWS[ws.ID]; ok {
			hasAttention, hasRunning, hasCompleted = st.hasAttention, st.hasRunning, st.hasCompleted
		}
	} else {
		for i := range s.Sessions.GetUntracked() {
			a := &s.Sessions.GetUntracked()[i]
			if a.WorkspaceID != ws.ID || a.Archived {
				continue
			}
			if protocol.SessionNeedsInput(*a) {
				hasAttention = true
			}
			if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing {
				hasRunning = true
			}
			if a.LastSequence > 0 && a.Status == protocol.SessionStatusIdle {
				hasCompleted = true
			}
		}
	}
	if hasAttention {
		return protocol.BoardInReview
	}
	if hasRunning {
		return protocol.BoardInProgress
	}
	if hasCompleted || (ws.CheckoutStatus != nil && ws.CheckoutStatus.Dirty) {
		return protocol.BoardInReview
	}
	return protocol.BoardTodo
}

// SetWorkspaceBoardStatus updates a workspace's Kanban board column on the daemon.
func (s *AppState) SetWorkspaceBoardStatus(workspaceID string, status protocol.WorkspaceBoardStatus) {
	cl := s.Client()
	if cl == nil || workspaceID == "" {
		return
	}
	// Optimistic update for snappy Kanban & header transitions.
	s.Workspaces.Update(func(list []protocol.Workspace) []protocol.Workspace {
		out := append([]protocol.Workspace(nil), list...)
		for i := range out {
			if out[i].ID == workspaceID {
				out[i].BoardStatus = status
				break
			}
		}
		return out
	})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ws, err := cl.SetWorkspaceBoardStatus(ctx, workspaceID, status)
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() { s.upsertWorkspace(ws) })
	}()
}

// RefreshListeningPorts scans active TCP listeners on the connected host.
func (s *AppState) RefreshListeningPorts() {
	cl := s.Client()
	if cl == nil {
		return
	}
	wsID := s.SelectedWorkspaceID.GetUntracked()
	cwd := ""
	if ws := s.SelectedWorkspace(); ws != nil {
		cwd = ws.Cwd
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		list, err := cl.ListListeningPorts(ctx, wsID, cwd)
		if err != nil {
			return
		}
		s.Scope.Post(func() { s.ListeningPorts.Set(list) })
	}()
}

// RefreshWorkspaceEnv fetches the active workspace's merged .env key-value pairs.
func (s *AppState) RefreshWorkspaceEnv(workspaceID string) {
	cl := s.Client()
	if cl == nil || workspaceID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		resp, err := cl.GetWorkspaceEnv(ctx, workspaceID)
		if err != nil {
			return
		}
		s.Scope.Post(func() {
			if s.SelectedWorkspaceID.GetUntracked() == workspaceID {
				if resp.Env == nil {
					resp.Env = map[string]string{}
				}
				s.WorkspaceEnv.Set(resp.Env)
				s.WorkspaceEnvPath.Set(resp.DotEnvPath)
				s.WorkspaceSecrets.Set(resp.Secrets)
			}
		})
	}()
}

// SaveWorkspaceEnv gives the workspace's variable key a value, or removes it when value is nil. It keeps the variables in Kaji, or writes them to the .env file with syncDotEnv.
func (s *AppState) SaveWorkspaceEnv(ws protocol.Workspace, key string, value *string, syncDotEnv bool) {
	cl := s.Client()
	if cl == nil || ws.ID == "" {
		return
	}
	env := map[string]string{}
	maps.Copy(env, ws.Env)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if syncDotEnv {
			// An older daemon replaces the file, so start from what it holds now, not from what the pane last showed.
			cur, err := cl.GetWorkspaceEnv(ctx, ws.ID)
			if err != nil {
				s.Scope.Post(func() { s.NotifyError(err.Error()) })
				return
			}
			clear(env)
			maps.Copy(env, cur.Env)
		}
		if value != nil {
			env[key] = *value
		} else {
			delete(env, key)
		}
		resp, err := cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{
			WorkspaceID: ws.ID,
			Env:         env,
			SyncDotEnv:  syncDotEnv,
			Names:       []string{key},
		})
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			if resp.Env == nil {
				resp.Env = map[string]string{}
			}
			s.WorkspaceEnv.Set(resp.Env)
			s.WorkspaceEnvPath.Set(resp.DotEnvPath)
			s.WorkspaceSecrets.Set(resp.Secrets)
			s.NotifyInfo(locales.WorkspaceEnvSaved(s.Scope))
		})
	}()
}

func arenaReceipt(host, workspace string) string { return fmt.Sprintf("%q/%q", host, workspace) }

func (s *AppState) PendingArena(workspace string) (protocol.ArenaLaunchRequest, bool) {
	key := arenaReceipt(s.ActiveHostID.GetUntracked(), workspace)
	req, ok := s.Home.dispatches.GetUntracked().Arenas[key]
	return req, ok
}

func (s *AppState) reserveArena(req protocol.ArenaLaunchRequest) (protocol.ArenaLaunchRequest, bool) {
	h := s.Home
	key := arenaReceipt(s.ActiveHostID.GetUntracked(), req.BaseWorkspaceID)
	b := h.dispatches.GetUntracked().copy()
	if prev, ok := b.Arenas[key]; ok {
		if h.Running(prev.IdempotencyKey) {
			return prev, false
		}
		if prev.Prompt == req.Prompt && prev.Check == req.Check && slices.Equal(prev.Slots, req.Slots) {
			return prev, true
		}
	}
	req.IdempotencyKey = newIdempotencyKey(protocol.CreationKindWorkspace)
	req.Rules = s.taskRules(s.projectForTask(req.BaseWorkspaceID, req.Cwd))
	b.Arenas[key] = req
	return req, h.save(b)
}

// LaunchArena uses the same key after a partial launch or lost response. A late reply may update its own workspaces but cannot dismiss a newer draft.
func (s *AppState) LaunchArena(req protocol.ArenaLaunchRequest, finish func() bool) {
	cl := s.Client()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	if !cl.ServerInfo().Features.IdempotentArena {
		s.NotifyError(locales.DaemonUpdateIncompatible(s.Scope))
		return
	}
	host := s.ActiveHostID.GetUntracked()
	req, ok := s.reserveArena(req)
	if !ok {
		return
	}
	active := maps.Clone(s.Home.running.GetUntracked())
	active[req.IdempotencyKey] = true
	s.Home.running.Set(active)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), creationTimeout*time.Duration(len(req.Slots)))
		defer cancel()
		resp, err := cl.LaunchArena(ctx, req)
		s.Scope.Post(func() {
			active := maps.Clone(s.Home.running.GetUntracked())
			delete(active, req.IdempotencyKey)
			s.Home.running.Set(active)
			same := host == s.ActiveHostID.GetUntracked() && s.Client() == cl
			if err != nil {
				if same {
					s.NotifyError(err.Error())
				}
				return
			}
			complete := len(resp.Failures) == 0 && len(resp.Lanes) == len(req.Slots)
			if complete {
				b := s.Home.dispatches.GetUntracked().copy()
				delete(b.Arenas, arenaReceipt(host, req.BaseWorkspaceID))
				s.Home.save(b)
			}
			if !same {
				return
			}
			if !complete {
				for _, failure := range resp.Failures {
					s.NotifyError(failure.Label + " · " + failure.Error)
				}
			}
			if len(resp.Lanes) > 0 {
				s.applyArenaLaunch(resp, complete && finish())
			}
			s.RefreshAll()
		})
	}()
}

// applyArenaLaunch lists the lanes of a launched arena and, when open, shows them in Fleet's lanes view.
func (s *AppState) applyArenaLaunch(resp protocol.ArenaLaunchResponse, open bool) {
	for _, lane := range resp.Lanes {
		s.upsertWorkspace(lane.Workspace)
		if lane.Session != nil {
			s.upsertSession(*lane.Session)
		}
	}
	if open {
		s.ActiveNav.Set(NavFleet)
		s.FleetViewMode.Set("lanes")
	}
	s.NotifyInfo(locales.ArenaLaunched(s.Scope, len(resp.Lanes)))
}

// AdoptArenaWinner merges the winning worktree branch back into the base repository and archives losing lanes.
func (s *AppState) AdoptArenaWinner(winnerWorkspaceID string, archiveLosers bool) {
	cl := s.Client()
	if cl == nil || winnerWorkspaceID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		resp, err := cl.AdoptArenaWinner(ctx, winnerWorkspaceID, archiveLosers)
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			s.NotifyInfo(resp.Message)
		})
		s.RefreshAll()
	}()
}

// CheckArenaLane runs an arena lane's check again; the workspace shows the outcome.
func (s *AppState) CheckArenaLane(workspaceID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.RunArenaCheck(ctx, workspaceID); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
		}
	}()
}

// LoadArenaStandings asks the host how the agents did in its decided arenas.
func (s *AppState) LoadArenaStandings() {
	cl := s.Client()
	if cl == nil || !cl.ServerInfo().Features.ArenaChecks {
		s.ArenaStandings.Set(nil)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		list, err := cl.ArenaStandings(ctx, "")
		s.Scope.Post(func() {
			if s.Client() != cl {
				return
			}
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.ArenaStandings.Set(list)
		})
	}()
}

// ArenaStanding is how the model did in the host's decided arenas; ok is false for one that never entered.
func (s *AppState) ArenaStanding(provider, model string) (st protocol.ArenaStanding, ok bool) {
	for _, st := range s.ArenaStandings.Get() {
		if st.Provider == provider && st.Model == model {
			return st, true
		}
	}
	return protocol.ArenaStanding{}, false
}

// LastArenaCheck is the check of the latest arena in the project of a workspace, which the next one there probably wants too.
func (s *AppState) LastArenaCheck(workspaceID string) string {
	list := s.Workspaces.GetUntracked()
	project := ""
	for _, ws := range list {
		if ws.ID == workspaceID {
			project = ws.ProjectID
		}
	}
	check, at := "", time.Time{}
	for _, ws := range list {
		if project != "" && ws.ProjectID == project && ws.ArenaCheck != nil && ws.CreatedAt.After(at) {
			check, at = ws.ArenaCheck.Command, ws.CreatedAt
		}
	}
	return check
}

// RefreshForgeIssues fetches open GitHub issues for the active workspace via gh CLI.
func (s *AppState) RefreshForgeIssues(cwd string) {
	cl := s.Client()
	if cl == nil || cwd == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		issues, err := cl.ListForgeIssues(ctx, cwd, "open", 20)
		s.Scope.Post(func() {
			// The issues of a checkout that is no longer the open one are not shown under the next.
			if ws := s.GitWorkspace(); ws == nil || ws.Cwd != cwd {
				return
			}
			if err != nil {
				issues = nil
			}
			s.ForgeIssues.Set(issues)
		})
	}()
}

// RefreshLinearIssues fetches the host's Linear task feed for the unified task drawer.
func (s *AppState) RefreshLinearIssues() {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		issues, err := cl.ListLinearIssues(ctx, "open", 30)
		if err != nil {
			s.Scope.Post(func() { s.LinearIssues.Set(nil) })
			return
		}
		s.Scope.Post(func() { s.LinearIssues.Set(issues) })
	}()
}

// RefreshJiraIssues fetches Jira tasks for the unified task drawer.
func (s *AppState) RefreshJiraIssues() {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		issues, err := cl.ListJiraIssues(ctx, "open", 30)
		if err != nil {
			s.Scope.Post(func() { s.JiraIssues.Set(nil) })
			return
		}
		s.Scope.Post(func() { s.JiraIssues.Set(issues) })
	}()
}

// Task drawer sources (AppState.TaskDrawer): the checkout's forge, Linear and Jira.
const (
	TaskSourceForge  = "github"
	TaskSourceLinear = "linear"
	TaskSourceJira   = "jira"
)

// OpenTaskDrawer lists source's open issues in the PR pane's task drawer, loading them afresh, and shows the PR pane.
func (s *AppState) OpenTaskDrawer(source string) {
	switch source {
	case TaskSourceLinear:
		s.RefreshLinearIssues()
	case TaskSourceJira:
		s.RefreshJiraIssues()
	default:
		if ws := s.GitWorkspace(); ws != nil {
			s.RefreshForgeIssues(ws.Cwd)
		}
	}
	if ws := core.Untracked(s.Scope, s.SelectedWorkspace); ws != nil && core.Untracked(s.Scope, s.Boards.TakesIssues) {
		// The list says which of the issues are on a board already.
		s.Boards.Load(ws.ProjectID)
	}
	s.TaskDrawer.Set(source)
	s.ActiveNav.Set(NavWorkspace)
	s.ActivePane.Set(PaneGit)
}

// StartWorkspaceFromIssue creates an isolated worktree and a session briefed on an issue; the daemon renders the repository's issue prompt and derives the branch and title.
func (s *AppState) StartWorkspaceFromIssue(issue protocol.ForgeIssue) {
	ws := s.GitWorkspace()
	if ws == nil {
		return
	}
	baseCwd := ws.Cwd
	if ws.OriginalWorkDir != "" {
		baseCwd = ws.OriginalWorkDir
	}
	profileID := ""
	if s.SelectedSessionID.GetUntracked() == "" {
		profileID = s.SelectedProfileID.GetUntracked()
	}
	s.CreateWorkspace(protocol.CreateWorkspaceRequest{
		ProjectID:      ws.ProjectID,
		Cwd:            baseCwd,
		CreateWorktree: true,
		BaseBranch:     ws.BaseBranch,
		InitialSession: &protocol.SessionConfig{
			ProfileID:       profileID,
			Provider:        s.ComposerProvider.GetUntracked(),
			Model:           s.ComposerModel.GetUntracked(),
			Mode:            s.ComposerMode.GetUntracked(),
			ThinkingOption:  s.ComposerThinking.GetUntracked(),
			ProviderOptions: s.ComposerOptions.GetUntracked(),
		},
		Issue: &issue,
	})
}

// SendDesignPickToSession formats a Browser Design Mode element capture into a structured session prompt. It reports whether that went out: while an upload is under way nothing does, and the instruction has to stay.
func (s *AppState) SendDesignPickToSession(pick BrowserElementPick, instruction string) bool {
	if s.Chat.waitsForUpload(s.Chat.ActiveDraftKey()) {
		return false
	}
	var b strings.Builder
	b.WriteString("[Browser Design Mode Capture]\n")
	if pick.URL != "" {
		fmt.Fprintf(&b, "Page URL: %s\n", pick.URL)
	}
	fmt.Fprintf(&b, "Selector: `%s` (<%s>)\n", pick.Selector, pick.Tag)
	if pick.Rect.W > 0 || pick.Rect.H > 0 {
		fmt.Fprintf(&b, "Bounds: %.0fx%.0f at (%.0f, %.0f)\n", pick.Rect.W, pick.Rect.H, pick.Rect.X, pick.Rect.Y)
	}
	if len(pick.Styles) > 0 {
		b.WriteString("Computed Styles:\n")
		for k, v := range pick.Styles {
			if v != "" {
				fmt.Fprintf(&b, "- %s: %s\n", k, v)
			}
		}
	}
	if strings.TrimSpace(pick.HTML) != "" {
		html := strings.TrimSpace(pick.HTML)
		if len(html) > 600 {
			html = html[:600] + "…"
		}
		fmt.Fprintf(&b, "\n```html\n%s\n```\n", html)
	}
	if strings.TrimSpace(instruction) != "" {
		fmt.Fprintf(&b, "\nRequested change: %s\n", strings.TrimSpace(instruction))
	} else {
		b.WriteString("\nPlease inspect this UI element and help improve its styling/behavior.\n")
	}
	if pick.ScreenshotData != "" {
		b.WriteString("\nA screenshot of the selected element was captured and is available to the client.\n")
		if _, err := base64.StdEncoding.DecodeString(pick.ScreenshotData); err == nil {
			s.PendingAttachments.Set([]protocol.SessionAttachment{{Type: "image", Name: "design-mode.png", MimeType: "image/png", Data: pick.ScreenshotData}})
		}
	}
	s.BrowserPickedElement.Set(nil)
	s.BrowserDesignMode.Set(false)
	s.ActivePane.Set(PaneChat)
	s.SendRawPrompt(b.String())
	return true
}

// OpenURLInBrowser switches to the workspace's embedded Browser pane and loads url in the tab it shows, or in a new one. The pane itself is only there while it shows, so it cannot notice the address by itself.
func (s *AppState) OpenURLInBrowser(rawURL string) {
	if rawURL == "" {
		return
	}
	s.BrowserURL.Set(rawURL)
	if ws := s.SelectedWorkspaceID.GetUntracked(); ws != "" {
		if tab, ok := s.Browser.Tab(s.Browser.Active.GetUntracked()[ws]); ok {
			s.Browser.Navigate(tab.ID, rawURL)
		} else {
			s.Browser.OpenTab(ws, rawURL, true, false)
		}
	}
	s.ActiveNav.Set(NavWorkspace)
	s.ActivePane.Set(PaneBrowser)
}
