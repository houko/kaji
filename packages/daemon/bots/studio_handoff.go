//go:build !js

package bots

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handoffStudio carries a signed-off project result into the project as a named branch with a descriptive commit and opens it in an isolated checkout, where the owner pushes, opens a change request or merges with the usual workspace tools. Nothing leaves this machine. The caller holds studioMu.
func (s *Service) handoffStudio(item protocol.BotItem) (protocol.BotItem, error) {
	var empty protocol.BotItem
	m := item.Studio
	if m.Handoff != nil {
		return item, nil
	}
	if item.Status != protocol.BotItemClosed || m.Phase != "review" || m.ProjectID == "" || s.deps.CreateWorkspace == nil {
		return empty, errors.New("sign off a project result before handing it off")
	}
	e := m.Evidence
	if !m.QualityApproved() || e == nil || e.Checkpoint == "" || e.Failure != "" || m.Check != "" && !e.Passed() {
		return empty, errors.New("only a checked result can be handed off")
	}
	ws, found, err := s.deps.Store.GetWorkspace(item.WorkspaceID)
	if err != nil {
		return empty, err
	}
	if !found || ws.Archived || ws.ProjectID != m.ProjectID {
		return empty, errors.New("project unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	commit, err := git.HandoffCommit(ctx, ws.Cwd, e.Checkpoint, handoffMessage(item))
	if err != nil {
		return empty, err
	}
	branch := git.StudioBranchName(item.Title, item.ID)
	created, err := s.deps.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: m.ProjectID, Cwd: ws.Cwd, CreateWorktree: true, BranchName: branch, BaseBranch: commit, ParentWorkspaceID: ws.ID, Title: "Handoff · " + excerptRunes(item.Title, 60), TitleSource: protocol.TitleSourceUser})
	if err != nil {
		return empty, err
	}
	if created.Workspace.ID == "" || created.Workspace.Cwd == ws.Cwd || created.Workspace.Kind != protocol.WorkspaceKindWorktree {
		return empty, errors.New("expected an isolated checkout")
	}
	m.Handoff = &protocol.StudioHandoff{Branch: branch, Commit: commit, WorkspaceID: created.Workspace.ID, At: time.Now().UTC()}
	return s.saveItem(item)
}

// handoffMessage keeps the subject to the brief and records the evidence the owner accepted.
func handoffMessage(item protocol.BotItem) string {
	m := item.Studio
	subject := strings.Join(strings.Fields(item.Title), " ")
	if subject == "" {
		subject = "Studio delivery"
	}
	var b strings.Builder
	b.WriteString(excerptRunes(subject, 72))
	if c := strings.TrimSpace(m.Criteria); c != "" {
		b.WriteString("\n\nAcceptance criteria: " + c)
	}
	if m.Check != "" {
		fmt.Fprintf(&b, "\n\nCheck passed: %s", m.Check)
	}
	fmt.Fprintf(&b, "\n\nStudio assignment %s, led by %s.", item.ID, m.Lead)
	return b.String()
}
