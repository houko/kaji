//go:build !js

package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/git"
	"github.com/yldm-ai/kaji/packages/daemon/metadata"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// maxBranchSuffixAttempts bounds the "-2", "-3"... search for a free generated branch name.
const maxBranchSuffixAttempts = 50

// metadataService returns the cached metadata generator over the live provider registry and config, so provider reloads and config edits apply to the next generation without reallocating the service per request.
func (d *Daemon) metadataService() *metadata.Service {
	d.metadataSvcOnce.Do(func() {
		d.metadataSvc = metadata.NewService(
			d.git,
			func() metadata.ProviderSource { return d.providers },
			func() protocol.MetadataGenerationConfig { return d.cfgMgr.Config().MetadataGeneration },
		)
	})
	return d.metadataSvc
}

// handleMetadataSessionRPC serves the explicit "generate" requests behind the commit and pull request drafting buttons and the Regenerate title actions, the translation of a reply, the improvement of a prompt, the suggestion of replies, and the diff pane's file ordering. Unlike committing with a blank message, the drafting requests return the model error so the user sees why nothing was drafted; the file ordering falls back to its heuristic instead.
func (d *Daemon) handleMetadataSessionRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgMetadataCommitMessageReq:
		var req protocol.MetadataCommitMessageRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgMetadataCommitMessageResp, sm.RequestID, nil, err)
			return true
		}
		msg, err := d.metadataService().GenerateCommitMessage(ctx, req.Cwd, d.metadataSelectionForCwd(req.Cwd))
		if err != nil {
			log.Printf("metadata: commit message request in %s failed: %v", req.Cwd, err)
			d.sendSessionReply(client, protocol.MsgMetadataCommitMessageResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgMetadataCommitMessageResp, sm.RequestID, protocol.MetadataCommitMessageResponse{Message: msg}, nil)
		return true

	case protocol.MsgMetadataPullRequestReq:
		var req protocol.MetadataPullRequestRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgMetadataPullRequestResp, sm.RequestID, nil, err)
			return true
		}
		pr, err := d.metadataService().GeneratePullRequest(ctx, req.Cwd, req.BaseRef, d.metadataSelectionForCwd(req.Cwd))
		if err != nil {
			log.Printf("metadata: pull request request in %s failed: %v", req.Cwd, err)
			d.sendSessionReply(client, protocol.MsgMetadataPullRequestResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgMetadataPullRequestResp, sm.RequestID, protocol.MetadataPullRequestResponse{Title: pr.Title, Body: pr.Body}, nil)
		return true

	case protocol.MsgMetadataImprovePromptReq:
		var req protocol.MetadataImprovePromptRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgMetadataImprovePromptResp, sm.RequestID, nil, err)
			return true
		}
		prompt, err := d.metadataService().ImprovePrompt(ctx, req.Cwd, req.Prompt, d.metadataSelectionForCwd(req.Cwd))
		if err != nil {
			log.Printf("metadata: improving a prompt in %s failed: %v", req.Cwd, err)
			d.sendSessionReply(client, protocol.MsgMetadataImprovePromptResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgMetadataImprovePromptResp, sm.RequestID, protocol.MetadataImprovePromptResponse{Prompt: prompt}, nil)
		return true

	case protocol.MsgMetadataTranslateReq:
		var req protocol.MetadataTranslateRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgMetadataTranslateResp, sm.RequestID, nil, err)
			return true
		}
		translated, err := d.translateReply(ctx, req)
		if err != nil {
			log.Printf("metadata: translation for session %s failed: %v", req.SessionID, err)
			d.sendSessionReply(client, protocol.MsgMetadataTranslateResp, sm.RequestID, nil, err)
			return true
		}
		d.sendSessionReply(client, protocol.MsgMetadataTranslateResp, sm.RequestID, protocol.MetadataTranslateResponse{Text: translated}, nil)
		return true

	case protocol.MsgMetadataSuggestRepliesReq:
		var req protocol.MetadataSuggestRepliesRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgMetadataSuggestRepliesResp, sm.RequestID, nil, err)
			return true
		}
		var replies []string
		var err error
		if d.cfgMgr.Config().MetadataGeneration.SuggestReplies {
			replies, err = d.sessions.SuggestReplies(ctx, req.SessionID)
		}
		d.sendSessionReply(client, protocol.MsgMetadataSuggestRepliesResp, sm.RequestID, protocol.MetadataSuggestRepliesResponse{Replies: replies}, err)
		return true

	case protocol.MsgCheckoutDiffRankReq:
		var req protocol.CheckoutDiffRankRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgCheckoutDiffRankResp, sm.RequestID, nil, err)
			return true
		}
		paths, source := d.metadataService().RankDiffFiles(ctx, req.Cwd, req.Files)
		d.sendSessionReply(client, protocol.MsgCheckoutDiffRankResp, sm.RequestID, protocol.CheckoutDiffRankResponse{Scope: req.Scope, Paths: paths, Source: source}, nil)
		return true
	}
	return d.handleTitleRPC(ctx, client, sm)
}

// translateReply gives a session's reply in another language, with the session's own model as the last choice.
func (d *Daemon) translateReply(ctx context.Context, req protocol.MetadataTranslateRequest) (string, error) {
	snap, ok := d.sessions.Get(req.SessionID)
	if !ok {
		return "", fmt.Errorf("session %s not found", req.SessionID)
	}
	if req.Automatic && metadata.WrittenIn(req.Text, req.Language) {
		return req.Text, nil
	}
	return d.metadataService().TranslateReply(ctx, snap.Cwd, req.Text, req.Language, &metadata.Candidate{Provider: snap.Provider, Model: snap.Model, ThinkingOptionID: snap.ThinkingOption})
}

// wireSuggestedReplies has the metadata generation models suggest replies, with the session's own model as the last choice.
func (d *Daemon) wireSuggestedReplies() {
	d.sessions.SetReplySuggester(func(ctx context.Context, req session.SuggestRequest) ([]string, error) {
		return d.metadataService().SuggestReplies(ctx, req.Cwd, req.Prompt, req.Reply, &metadata.Candidate{Provider: req.Provider, Model: req.Model, ThinkingOptionID: req.ThinkingOption})
	})
}

// metadataSelectionForCwd is the "current selection" Automatic mode falls back to: the provider and model of the most recently active session in cwd, otherwise the daemon's default provider.
func (d *Daemon) metadataSelectionForCwd(cwd string) *metadata.Candidate {
	clean := filepath.Clean(cwd)
	list := d.sessions.List("", false)
	bestIdx := -1
	for i := range list {
		if filepath.Clean(list[i].Cwd) != clean {
			continue
		}
		if bestIdx < 0 || list[i].UpdatedAt.After(list[bestIdx].UpdatedAt) {
			bestIdx = i
		}
	}
	if bestIdx >= 0 {
		best := &list[bestIdx]
		return &metadata.Candidate{Provider: best.Provider, Model: best.Model, ThinkingOptionID: best.ThinkingOption}
	}
	cfg := d.cfgMgr.Config()
	if cfg.DefaultProvider == "" {
		return nil
	}
	return &metadata.Candidate{Provider: cfg.DefaultProvider, Model: cfg.DefaultModel}
}

// workspaceAutoName records what createWorkspace generated heuristically, so the LLM name only replaces values nobody has changed since.
type workspaceAutoName struct {
	workspaceID       string
	prompt            string
	placeholderTitle  string // empty when the user supplied a title
	placeholderBranch string // empty unless the worktree branch was auto-named
	selection         *metadata.Candidate
}

// scheduleWorkspaceAutoName runs autoNameWorkspace in the background; generation can take minutes and must not delay the create response.
func (d *Daemon) scheduleWorkspaceAutoName(n workspaceAutoName) {
	if strings.TrimSpace(n.prompt) == "" || (n.placeholderTitle == "" && n.placeholderBranch == "") {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), metadata.DefaultTimeout+30*time.Second)
		defer cancel()
		if err := d.autoNameWorkspace(ctx, n); err != nil {
			log.Printf("metadata: auto-naming workspace %s failed: %v", n.workspaceID, err)
		}
	}()
}

// autoNameWorkspace asks the metadata model for a title and branch from the first prompt, renames the placeholder worktree branch when it is still checked out, and replaces the placeholder title when it is still in place (Paseo workspace-auto-name.ts).
func (d *Daemon) autoNameWorkspace(ctx context.Context, n workspaceAutoName) error {
	ws, ok, err := d.store.GetWorkspace(n.workspaceID)
	if err != nil || !ok {
		return fmt.Errorf("workspace %s not found", n.workspaceID)
	}
	name, err := d.metadataService().GenerateWorkspaceName(ctx, ws.Cwd, n.prompt, n.selection)
	if err != nil {
		return err
	}

	renamed := ""
	if n.placeholderBranch != "" && ws.Kind == protocol.WorkspaceKindWorktree {
		renamed, err = d.renamePlaceholderBranch(ctx, ws.Cwd, n.placeholderBranch, name.Branch)
		if err != nil {
			log.Printf("metadata: keeping branch %s in %s: %v", n.placeholderBranch, ws.Cwd, err)
		}
	}

	// Read the checkout status before re-reading the workspace so the read-modify-write window below stays as short as possible.
	var renamedStatus *protocol.CheckoutStatus
	if renamed != "" {
		if st, err := d.git.ReadStatus(ctx, ws.Cwd, ws.BaseBranch); err == nil {
			renamedStatus = &st
		}
	}

	// Re-read so concurrent edits made while the model ran are not clobbered.
	ws, ok, err = d.store.GetWorkspace(n.workspaceID)
	if err != nil || !ok {
		return fmt.Errorf("workspace %s not found", n.workspaceID)
	}
	changed := false
	if n.placeholderTitle != "" && ws.Title == n.placeholderTitle && !ws.UserTitled() && name.Title != "" {
		ws.Title = name.Title
		changed = true
	}
	if renamed != "" {
		ws.Branch = renamed
		if renamedStatus != nil {
			ws.CheckoutStatus = renamedStatus
		}
		changed = true
	}
	if !changed {
		return nil
	}
	saved, err := d.store.SaveWorkspace(ws)
	if err != nil {
		return err
	}
	d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	return nil
}

// renamePlaceholderBranch renames the worktree's branch from placeholder to the generated name (or name-2, name-3... when taken). It does nothing when the user already switched or renamed the branch.
func (d *Daemon) renamePlaceholderBranch(ctx context.Context, cwd, placeholder, generated string) (string, error) {
	if err := validateGeneratedBranch(generated, placeholder); err != nil {
		return "", err
	}
	if d.git.CurrentBranch(ctx, cwd) != placeholder {
		return "", fmt.Errorf("branch is no longer %s", placeholder)
	}
	target := ""
	if !d.git.LocalBranchExists(ctx, cwd, generated) {
		target = generated
	} else {
		for suffix := 2; suffix <= maxBranchSuffixAttempts; suffix++ {
			candidate := fmt.Sprintf("%s-%d", generated, suffix)
			if candidate != placeholder && !d.git.LocalBranchExists(ctx, cwd, candidate) {
				target = candidate
				break
			}
		}
	}
	if target == "" {
		return "", fmt.Errorf("no free branch name for %s", generated)
	}
	if err := d.git.RenameCurrentBranch(ctx, cwd, target); err != nil {
		return "", err
	}
	return target, nil
}

func validateGeneratedBranch(generated, placeholder string) error {
	if generated == placeholder {
		return fmt.Errorf("generated branch equals the placeholder")
	}
	return git.ValidateBranchSlug(generated)
}
