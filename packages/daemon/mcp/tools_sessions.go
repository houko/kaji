//go:build !js

package mcp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type listSessionsInput struct {
	WorkspaceID     string `json:"workspace_id,omitempty" jsonschema:"Optional workspace ID filter"`
	IncludeArchived bool   `json:"include_archived,omitempty" jsonschema:"Include archived sessions"`
	ServerID        string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId (from list_hosts); omit for this daemon"`
}

type createSessionInput struct {
	Profile          string            `json:"profile,omitempty" jsonschema:"Session profile to start from, by name or ID (from list_profiles). It supplies the provider, model, mode, thinking option, instructions and MCP servers; pass the other settings only to override them"`
	Provider         string            `json:"provider,omitempty" jsonschema:"Provider ID or provider/model (claude, codex, opencode, cursor, kimi, pi, omp, gemini, demo). A session that leaves it out starts a child with its own provider, model and thinking option, or with the ones the user chose for subagents. Call list_providers and list_models when unsure"`
	Model            string            `json:"model,omitempty" jsonschema:"Optional model ID"`
	Title            string            `json:"title,omitempty" jsonschema:"Optional session title"`
	InitialPrompt    string            `json:"initialPrompt,omitempty" jsonschema:"Initial task prompt for the session"`
	Prompt           string            `json:"prompt,omitempty" jsonschema:"Alias of initialPrompt"`
	WorkspaceID      string            `json:"workspaceId,omitempty" jsonschema:"Target workspace ID. From a session, omission places the subagent in your own workspace"`
	LegacyWorkspace  string            `json:"workspace_id,omitempty" jsonschema:"Alias of workspaceId"`
	Cwd              string            `json:"cwd,omitempty" jsonschema:"Working directory; defaults to the workspace (or your) directory"`
	ModeID           string            `json:"modeId,omitempty" jsonschema:"Session mode from inspect_provider (default, plan, full-access ...)"`
	ThinkingOptionID string            `json:"thinkingOptionId,omitempty" jsonschema:"Thinking option ID from list_models"`
	SystemPrompt     string            `json:"systemPrompt,omitempty" jsonschema:"Extra system instructions for the session"`
	NoRules          bool              `json:"noRules,omitempty" jsonschema:"Start it without the user's rules for this project and host. For a blind review or a second opinion that is to judge on its own"`
	NotifyOnFinish   *bool             `json:"notifyOnFinish,omitempty" jsonschema:"From a session: get a message when the new session finishes, errors, needs permission or is closed (default true)"`
	Labels           map[string]string `json:"labels,omitempty" jsonschema:"Optional string labels"`
	ServerID         string            `json:"server_id,omitempty" jsonschema:"Optional connected host serverId (from list_hosts); remote creation needs workspaceId and provider. auto starts the session in a new worktree of your (or the cwd or workspaceId) project on the least loaded host that has room; a host without the project clones it first"`
	Budget           *budgetInput      `json:"budget,omitempty" jsonschema:"From a session: what the subagent may spend (turns, tokens, costUsd); it is told when it runs low and stops when it runs out. Omitted: the daemon's default child budget"`
}

type sendPromptInput struct {
	SessionID          string `json:"sessionId" jsonschema:"Target session ID, or a group of your children: @children, @idle, @<provider> or @workspace:<id>"`
	Prompt             string `json:"prompt" jsonschema:"Message text"`
	ActiveTurnBehavior string `json:"activeTurnBehavior,omitempty" jsonschema:"For a running recipient: queue (wait for the turn to end), steer (join the running turn) or interrupt (replace it). Leave out unless the message cannot wait"`
	NotifyOnFinish     *bool  `json:"notifyOnFinish,omitempty" jsonschema:"From a session: get a message when the recipient finishes this work (default true)"`
}

type sendMessageInput struct {
	SessionID string `json:"session_id" jsonschema:"Target session ID, or a group of your children: @children, @idle, @<provider> or @workspace:<id>"`
	Text      string `json:"text" jsonschema:"Follow-up message text"`
	ServerID  string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId that owns the session"`
}

type waitSessionInput struct {
	SessionID string `json:"session_id" jsonschema:"Session ID to wait for"`
	TimeoutMs int    `json:"timeout_ms,omitempty" jsonschema:"Timeout in milliseconds (default 30000)"`
	ServerID  string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId that owns the session"`
}

type stopSessionInput struct {
	SessionID string `json:"session_id" jsonschema:"Session ID to abort"`
	ServerID  string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId that owns the session"`
}

type sessionIDInput struct {
	SessionID string `json:"sessionId" jsonschema:"Session ID"`
}

type sessionActivityInput struct {
	SessionID string `json:"sessionId" jsonschema:"Session ID, or serverId/sessionId for a session on a connected host"`
	Limit     int    `json:"limit,omitempty" jsonschema:"Number of entries to include (default 20): the most recent ones, the first ones of the sinceSeq/untilSeq range, or the best query matches"`
	Offset    int    `json:"offset,omitempty" jsonschema:"Number of newest entries to skip, to page back through older activity (default 0); ignored when sinceSeq/untilSeq is set"`
	SinceSeq  int64  `json:"sinceSeq,omitempty" jsonschema:"Read entries from this timeline sequence on, oldest first, each prefixed with #sequence; nextSinceSeq in the result continues the range"`
	UntilSeq  int64  `json:"untilSeq,omitempty" jsonschema:"Last timeline sequence to read when sinceSeq is set (default: the newest)"`
	Query     string `json:"query,omitempty" jsonschema:"Words to search for in this session's timeline; returns the matching entries (matches) with context entries around each, prefixed with #sequence"`
	Context   int    `json:"context,omitempty" jsonschema:"Entries to show on each side of a query match (default 2, at most 10)"`
}

type updateSessionInput struct {
	SessionID        string `json:"sessionId" jsonschema:"Session ID"`
	Title            string `json:"title,omitempty" jsonschema:"New session title"`
	Model            string `json:"model,omitempty" jsonschema:"New model ID"`
	ModeID           string `json:"modeId,omitempty" jsonschema:"New session mode"`
	ThinkingOptionID string `json:"thinkingOptionId,omitempty" jsonschema:"New thinking option"`
}

type setModeInput struct {
	SessionID string `json:"sessionId" jsonschema:"Session ID"`
	ModeID    string `json:"modeId" jsonschema:"Session mode (default, plan, full-access, or a provider mode from inspect_provider)"`
}

type respondPermissionInput struct {
	SessionID string `json:"sessionId" jsonschema:"Session ID, or serverId/sessionId for a swarm worker on a connected host"`
	RequestID string `json:"requestId" jsonschema:"Permission request ID"`
	Decision  string `json:"decision" jsonschema:"allow_once, allow_always or deny"`
}

type gitStatusInput struct {
	Cwd string `json:"cwd" jsonschema:"Workspace directory path"`
}

type searchChatsInput struct {
	Query       string `json:"query" jsonschema:"Search query: terms, \"phrases\", -term and field:value filters (see the tool description)"`
	WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"Optional workspace ID scope"`
	Limit       int    `json:"limit,omitempty" jsonschema:"Max results (default 50, at most 200)"`
	Offset      int    `json:"offset,omitempty" jsonschema:"Matches to skip, for the next page when hasMore is true"`
}

type findSessionsInput struct {
	Path            string `json:"path" jsonschema:"File path relative to the repository root, a directory, or a glob such as src/**/*.ts; a bare name like manager.go matches it in any directory"`
	Since           string `json:"since,omitempty" jsonschema:"Only changes at or after this time: ISO date, today, yesterday, 24h, 3d or 2w"`
	Until           string `json:"until,omitempty" jsonschema:"Only changes before this time, in the same forms as since"`
	Provider        string `json:"provider,omitempty" jsonschema:"Only sessions of this provider ID (claude, codex, ...)"`
	IncludeArchived bool   `json:"includeArchived,omitempty" jsonschema:"Include archived sessions"`
	Limit           int    `json:"limit,omitempty" jsonschema:"Max rows (default 50, at most 200)"`
}

// searchChatsDescription documents the query language of protocol.ParseSearchQuery for sessions calling search_chats.
const searchChatsDescription = `Search session conversations by title, message, tool call and touched file. Matches list the session, the timeline sequence to open, the match kind (title, message, tool, file) and a snippet; sessions whose title matches come first, then newest first. Page with offset while hasMore is true; warnings name query parts that were not used as written.

Query language: every term must appear in one entry (case and accent insensitive, CJK substrings work), "quoted phrases" match exactly, -term excludes entries with term. Fields narrow the sessions searched, a repeated field matches any of its values:
in:title|messages|tools, provider:<id>, model:<substring>, status:running|idle|error|attention, workspace:<id or title prefix>, project:<name or id>, label:<label name>, archived:true|false|any (default false), pinned:true|false, parent:<sessionId>, file:<path, directory or glob>, pr:true|false|<number>, after:/before: with an ISO date or today, yesterday, 24h, 3d, 2w.
Example: provider:claude file:src/**/*.ts after:3d "rate limit"`

type listProfilesInput struct{}

// profileSummary is a session profile as list_profiles shows it: enough to choose one. Its MCP servers are named only, since their settings may hold credentials.
type profileSummary struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Description    string   `json:"description,omitempty"`
	Provider       string   `json:"provider"`
	Model          string   `json:"model,omitempty"`
	Mode           string   `json:"mode,omitempty"`
	ThinkingOption string   `json:"thinkingOption,omitempty"`
	Instructions   string   `json:"instructions,omitempty"`
	McpServers     []string `json:"mcpServers,omitempty"`
}

type runWorkflowInput struct {
	WorkflowID string            `json:"workflow_id" jsonschema:"Workflow ID to execute"`
	Cwd        string            `json:"cwd,omitempty" jsonschema:"Optional working directory override"`
	Variables  map[string]string `json:"variables,omitempty" jsonschema:"Optional workflow input variables"`
}

// sessionSummary is the compact session view returned by session tools.
type sessionSummary struct {
	SessionID          string                              `json:"sessionId"`
	Title              string                              `json:"title"`
	Provider           string                              `json:"provider"`
	Profile            string                              `json:"profile,omitempty"`
	Model              string                              `json:"model,omitempty"`
	Mode               string                              `json:"mode,omitempty"`
	Status             protocol.SessionStatus              `json:"status"`
	Cwd                string                              `json:"cwd"`
	WorkspaceID        string                              `json:"workspaceId,omitempty"`
	ParentSessionID    string                              `json:"parentSessionId,omitempty"`
	Archived           bool                                `json:"archived,omitempty"`
	LastError          string                              `json:"lastError,omitempty"`
	QueuedMessages     int                                 `json:"queuedMessages,omitempty"`
	PendingPermissions []protocol.SessionPermissionRequest `json:"pendingPermissions,omitempty"`
	UsageLimit         *protocol.SessionUsageLimit         `json:"usageLimit,omitempty"`
	Goal               *protocol.SessionGoal               `json:"goal,omitempty"`
	Progress           *protocol.SessionProgress           `json:"progress,omitempty"`
	Limits             *protocol.SessionLimits             `json:"limits,omitempty"`
	// AwaitingQuestionID is the ask_parent question the session waits on.
	AwaitingQuestionID string `json:"awaitingQuestionId,omitempty"`
	// AwaitingLock is the lock the session waits for; it continues by itself once the lock is its own.
	AwaitingLock string    `json:"awaitingLock,omitempty"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

func summarize(a protocol.SessionSnapshot) sessionSummary {
	return sessionSummary{
		SessionID:          a.ID,
		Title:              a.Title,
		Provider:           a.Provider,
		Profile:            a.ProfileName,
		Model:              a.Model,
		Mode:               a.Mode,
		Status:             a.Status,
		Cwd:                a.Cwd,
		WorkspaceID:        a.WorkspaceID,
		ParentSessionID:    a.ParentSessionID,
		Archived:           a.Archived,
		LastError:          a.LastError,
		QueuedMessages:     len(a.QueuedMessages),
		PendingPermissions: a.PendingPermissions,
		UsageLimit:         a.UsageLimit,
		Goal:               a.Goal,
		Progress:           a.Progress,
		Limits:             a.Limits,
		UpdatedAt:          a.UpdatedAt,
	}
}

func splitProviderModel(provider, model string) (string, string) {
	if p, m, ok := strings.Cut(provider, "/"); ok && model == "" {
		return p, m
	}
	return provider, model
}

// summarizeAwaiting is summarize plus the ask_parent question or lock the session waits for.
func (s *Server) summarizeAwaiting(a protocol.SessionSnapshot) sessionSummary {
	out := summarize(a)
	if s.deps.Locks != nil {
		out.AwaitingLock, _ = s.deps.Locks.Waiting(a.ID)
	}
	if q, ok := s.sessions.OpenParentQuestion(a.ID); ok {
		out.AwaitingQuestionID = q.ID
	}
	return out
}

// receiptResult is the per-recipient report of a send: what happens to the message, its queue entry and the sender's other waiting messages.
func receiptResult(r session.DeliveryReceipt) map[string]any {
	out := map[string]any{
		"sessionId":          r.Session.ID,
		"status":             r.Session.Status,
		"activeTurnBehavior": r.Behavior,
		"guidance":           r.Guidance,
	}
	if r.QueuedMessageID != "" {
		out["queuedMessageId"] = r.QueuedMessageID
	}
	if len(r.PendingFromSender) > 0 {
		out["pendingFromSender"] = r.PendingFromSender
	}
	return out
}

// deliverGroup sends one message to every child a group address resolves to and reports each delivery; one failed recipient does not stop the rest.
func deliverGroup(am *session.Manager, caller, addr string, req protocol.SendSessionMessageRequest) (*sdkmcp.CallToolResult, any, error) {
	targets, err := am.ResolveGroupAddress(caller, addr)
	if err != nil {
		return nil, nil, err
	}
	out := make([]map[string]any, 0, len(targets))
	for _, t := range targets {
		r := req
		r.SessionID = t.ID
		receipt, err := am.Deliver(r)
		if err != nil {
			out = append(out, map[string]any{"sessionId": t.ID, "error": err.Error()})
			continue
		}
		out = append(out, receiptResult(receipt))
	}
	return jsonTextResult(map[string]any{"address": addr, "recipients": out}), nil, nil
}

func boolOr(v *bool, def bool) bool {
	if v == nil {
		return def
	}
	return *v
}

func (s *Server) registerSessionTools(c *catalog) {
	const g = protocol.KajiToolGroupOrchestration
	am := s.sessions

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_sessions",
		Description: "List sessions managed by the Kaji daemon",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in listSessionsInput) (*sdkmcp.CallToolResult, any, error) {
		if res, ok, err := s.remote.forward(ctx, in.ServerID, protocol.MsgFetchSessionsReq, map[string]any{"workspaceId": in.WorkspaceID, "includeArchived": in.IncludeArchived}); ok {
			return res, nil, err
		}
		list := am.List(in.WorkspaceID, in.IncludeArchived)
		out := make([]sessionSummary, 0, len(list))
		for _, a := range list {
			out = append(out, s.summarizeAwaiting(a))
		}
		return jsonTextResult(out), nil, nil
	})

	createDesc := "Create a session, a managed conversation with a coding agent, with an initial prompt. The other tools take the sessionId it returns. Returns without waiting for completion. Requires a profile (see list_profiles) or a provider (and usually a model); call list_providers and list_models first if unsure."
	if c.caller != "" {
		createDesc = "Create a subagent. Without workspaceId it runs in your own workspace; you get a message when it finishes, errors, needs permission or is closed unless notifyOnFinish is false. Returns without waiting for completion. The subagent runs your own provider, model and thinking option, or the ones the user chose for subagents, unless you name a profile (see list_profiles) or a provider; a provider without a model uses that provider's default model. In your project it also follows your task rules."
	}
	addTool(c, g, &sdkmcp.Tool{
		Name:        "create_session",
		Description: createDesc,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in createSessionInput) (*sdkmcp.CallToolResult, any, error) {
		provider, model := splitProviderModel(in.Provider, in.Model)
		prompt := in.InitialPrompt
		if prompt == "" {
			prompt = in.Prompt
		}
		workspaceID := in.WorkspaceID
		if workspaceID == "" {
			workspaceID = in.LegacyWorkspace
		}
		mode := in.ModeID
		if strings.TrimSpace(in.Profile) != "" {
			if in.ServerID == serverAuto || !s.remote.isLocal(in.ServerID) {
				return nil, nil, errors.New("profile names a profile of this host; pass the provider, model and systemPrompt for a session on another host")
			}
			if s.deps.Profiles == nil {
				return nil, nil, errors.New("session profiles unavailable")
			}
			p, err := s.deps.Profiles.Find(in.Profile)
			if err != nil {
				return nil, nil, err
			}
			// The ceiling of an outside client also holds for the mode of a profile. A session's is applied when the child is created.
			if mode == "" && c.caller == "" {
				mode = p.Mode
			}
		}
		mode, err := c.clampMode(mode)
		if err != nil {
			return nil, nil, err
		}
		createReq := protocol.CreateSessionRequest{
			WorkspaceID: workspaceID,
			Cwd:         in.Cwd,
			Config: protocol.SessionConfig{
				ProfileID:      in.Profile,
				Provider:       provider,
				Model:          model,
				Mode:           mode,
				ThinkingOption: in.ThinkingOptionID,
				Title:          in.Title,
				SystemPrompt:   in.SystemPrompt,
				Labels:         in.Labels,
				NoRules:        in.NoRules,
			},
			Prompt: prompt,
			Budget: in.Budget.budget(),
		}
		if in.ServerID == serverAuto {
			return s.placeSession(ctx, c, createReq)
		}
		if !s.remote.isLocal(in.ServerID) {
			// The caller session lives on this daemon, so the remote session is created without parent notifications.
			if workspaceID == "" || provider == "" {
				return nil, nil, errors.New("remote session creation needs workspaceId and provider on the destination host")
			}
			createReq.Config.Labels = withDispatcher(in.Labels, c.caller)
			res, _, err := s.remote.forward(ctx, in.ServerID, protocol.MsgCreateSessionReq, createReq)
			return res, nil, err
		}
		if c.caller == "" && workspaceID == "" && strings.TrimSpace(in.Cwd) == "" {
			return nil, nil, errors.New("cwd or workspaceId is required")
		}
		createReq.CallerSessionID = c.caller
		createReq.NotifyOnFinish = c.caller != "" && boolOr(in.NotifyOnFinish, true)
		ag, err := am.Create(createReq)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(summarize(ag)), nil, nil
	})

	sendDesc := "Send a prompt to a session. Returns at once. A running turn is interrupted unless activeTurnBehavior is steer or queue."
	if c.caller != "" {
		sendDesc = "Send a message to another session. Returns at once with guidance saying whether the message waits for the running turn to end, joins it, or interrupts it. Leave activeTurnBehavior out unless the message cannot wait. You get a message when the recipient finishes this work unless notifyOnFinish is false; the report includes its last response."
	}
	addTool(c, g, &sdkmcp.Tool{
		Name:        "send_session_prompt",
		Description: sendDesc,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in sendPromptInput) (*sdkmcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.Prompt) == "" {
			return nil, nil, errors.New("prompt is required")
		}
		if err := c.checkSessionMode(am, in.SessionID); err != nil {
			return nil, nil, err
		}
		behavior := in.ActiveTurnBehavior
		if behavior == "" && c.caller == "" {
			behavior = protocol.ActiveTurnInterrupt
		}
		msg := protocol.SendSessionMessageRequest{
			SessionID:          in.SessionID,
			Text:               in.Prompt,
			SourceSessionID:    c.caller,
			ActiveTurnBehavior: behavior,
			NotifyOnFinish:     c.caller != "" && boolOr(in.NotifyOnFinish, true),
		}
		if session.IsGroupAddress(in.SessionID) {
			return deliverGroup(am, c.caller, in.SessionID, msg)
		}
		receipt, err := am.Deliver(msg)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(receiptResult(receipt)), nil, nil
	})

	messageDesc := "Send a follow-up task message to an existing session (queued while it is running). Prefer send_session_prompt"
	if c.caller != "" {
		messageDesc += ". You get a message when a child you sent work to finishes it"
	}
	addTool(c, g, &sdkmcp.Tool{
		Name:        "send_session_message",
		Description: messageDesc,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in sendMessageInput) (*sdkmcp.CallToolResult, any, error) {
		if session.IsGroupAddress(in.SessionID) {
			if !s.remote.isLocal(in.ServerID) {
				return nil, nil, errors.New("group addresses resolve among your children on this daemon; omit server_id")
			}
			return deliverGroup(am, c.caller, in.SessionID, protocol.SendSessionMessageRequest{Text: in.Text, SourceSessionID: c.caller, NotifyOnFinish: true})
		}
		if res, ok, err := s.remote.forward(ctx, in.ServerID, protocol.MsgSendSessionMsgReq, protocol.SendSessionMessageRequest{SessionID: in.SessionID, Text: in.Text}); ok {
			return res, nil, err
		}
		if err := c.checkSessionMode(am, in.SessionID); err != nil {
			return nil, nil, err
		}
		// Only work for a child is followed: a child that reports to its parent waits for nothing, and the parent's next end would wake it.
		target, _ := am.Get(in.SessionID)
		receipt, err := am.Deliver(protocol.SendSessionMessageRequest{
			SessionID:       in.SessionID,
			Text:            in.Text,
			SourceSessionID: c.caller,
			NotifyOnFinish:  c.caller != "" && target.ParentSessionID == c.caller,
		})
		if err != nil {
			return nil, nil, err
		}
		out := map[string]any{"session": summarize(receipt.Session), "guidance": receipt.Guidance}
		if receipt.QueuedMessageID != "" {
			out["queuedMessageId"] = receipt.QueuedMessageID
		}
		if len(receipt.PendingFromSender) > 0 {
			out["pendingFromSender"] = receipt.PendingFromSender
		}
		return jsonTextResult(out), nil, nil
	})

	waitDesc := "Wait for a running session to finish its current turn and return its last message"
	if c.caller != "" {
		waitDesc = "Wait a short time for a running session to finish its current turn and return its last message; you are not told again about an end you waited for. For longer work end your turn instead: the message about its end wakes you."
	}
	addTool(c, g, &sdkmcp.Tool{
		Name:        "wait_for_session",
		Description: waitDesc,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in waitSessionInput) (*sdkmcp.CallToolResult, any, error) {
		timeout := waitTimeout(in.TimeoutMs, 30*time.Second)
		if !s.remote.isLocal(in.ServerID) {
			rctx, rcancel := context.WithTimeout(ctx, timeout+10*time.Second)
			defer rcancel()
			res, _, err := s.remote.forward(rctx, in.ServerID, protocol.MsgWaitForFinishReq, protocol.WaitForFinishRequest{SessionID: in.SessionID, TimeoutMs: int(timeout / time.Millisecond)})
			return res, nil, err
		}
		wctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		res, err := am.WaitForSession(wctx, c.caller, in.SessionID)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "get_session_status",
		Description: "Return the latest snapshot of a session, including pending permissions and its last response",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in sessionIDInput) (*sdkmcp.CallToolResult, any, error) {
		snap, ok := am.Get(in.SessionID)
		if !ok {
			return nil, nil, fmt.Errorf("session %q not found", in.SessionID)
		}
		return jsonTextResult(map[string]any{"session": s.summarizeAwaiting(snap), "lastMessage": am.LastAssistantText(in.SessionID)}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "get_session_activity",
		Description: "Return recent session timeline entries as a curated summary (page back through older entries with offset while hasMore is true), the entries of a timeline sequence range (sinceSeq/untilSeq), such as history a context handoff omitted, or the entries matching a query with context around each. Archived sessions and sessions on connected hosts (serverId/sessionId) are readable. To answer a question about a long conversation, prefer read_session",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in sessionActivityInput) (*sdkmcp.CallToolResult, any, error) {
		act, err := am.ReadActivity(ctx, protocol.SessionActivityRequest{
			SessionID: in.SessionID,
			Limit:     in.Limit,
			Offset:    in.Offset,
			SinceSeq:  in.SinceSeq,
			UntilSeq:  in.UntilSeq,
			Query:     in.Query,
			Context:   in.Context,
		}, c.principal == nil)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(act), nil, nil
	})

	cancelTool := func(name, desc string) {
		addTool(c, g, &sdkmcp.Tool{Name: name, Description: desc}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in sessionIDInput) (*sdkmcp.CallToolResult, any, error) {
			if _, ok := am.Get(in.SessionID); !ok {
				return nil, nil, fmt.Errorf("session %q not found", in.SessionID)
			}
			if err := am.AbortFor(c.caller, in.SessionID); err != nil {
				return nil, nil, err
			}
			return jsonTextResult(map[string]any{"canceled": true, "sessionId": in.SessionID}), nil, nil
		})
	}
	cancelTool("cancel_session", "Abort a session's current run but keep the session alive")
	addTool(c, g, &sdkmcp.Tool{
		Name:        "stop_session",
		Description: "Abort the currently running turn of a session (same as cancel_session)",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in stopSessionInput) (*sdkmcp.CallToolResult, any, error) {
		if !s.remote.isLocal(in.ServerID) {
			// As with a session here, the caller needs no message about the end it causes.
			am.UnsubscribeFinish(c.caller, protocol.SessionRef(in.ServerID, in.SessionID))
		}
		if res, ok, err := s.remote.forward(ctx, in.ServerID, protocol.MsgAbortSessionReq, map[string]string{"sessionId": in.SessionID}); ok {
			return res, nil, err
		}
		if err := am.AbortFor(c.caller, in.SessionID); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"aborted": true, "sessionId": in.SessionID}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "archive_session",
		Description: "Soft-delete a session: abort its run and remove it from the active list",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in sessionIDInput) (*sdkmcp.CallToolResult, any, error) {
		if in.SessionID == c.caller {
			return nil, nil, errors.New("a session cannot archive itself")
		}
		am.UnsubscribeFinish(c.caller, in.SessionID)
		_ = am.Abort(in.SessionID)
		ag, err := am.Archive(in.SessionID, true)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(summarize(ag)), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "kill_session",
		Description: "Terminate a session permanently and delete its history",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in sessionIDInput) (*sdkmcp.CallToolResult, any, error) {
		if in.SessionID == c.caller {
			return nil, nil, errors.New("a session cannot kill itself")
		}
		if _, ok := am.Get(in.SessionID); !ok {
			return nil, nil, fmt.Errorf("session %q not found", in.SessionID)
		}
		am.UnsubscribeFinish(c.caller, in.SessionID)
		if err := am.Delete(in.SessionID); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"killed": true, "sessionId": in.SessionID}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "update_session",
		Description: "Update a session's title or runtime settings (model, mode, thinking option)",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in updateSessionInput) (*sdkmcp.CallToolResult, any, error) {
		mode := in.ModeID
		if mode != "" {
			var err error
			if mode, err = c.clampMode(mode); err != nil {
				return nil, nil, err
			}
		}
		ag, err := am.Update(protocol.UpdateSessionRequest{
			SessionID:      in.SessionID,
			Title:          strings.TrimSpace(in.Title),
			Model:          in.Model,
			Mode:           mode,
			ThinkingOption: in.ThinkingOptionID,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(summarize(ag)), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "set_session_mode",
		Description: "Switch a session's mode (default, plan, full-access, or a provider mode)",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in setModeInput) (*sdkmcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.ModeID) == "" {
			return nil, nil, errors.New("modeId is required")
		}
		mode, err := c.clampMode(in.ModeID)
		if err != nil {
			return nil, nil, err
		}
		ag, err := am.Update(protocol.UpdateSessionRequest{SessionID: in.SessionID, Mode: mode})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"success": true, "newMode": ag.Mode}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_pending_permissions",
		Description: "Return all pending permission requests across all sessions",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, _ struct{}) (*sdkmcp.CallToolResult, any, error) {
		return jsonTextResult(map[string]any{"permissions": am.PendingPermissions()}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "respond_to_permission",
		Description: "Approve or deny a pending permission request",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in respondPermissionInput) (*sdkmcp.CallToolResult, any, error) {
		decision := protocol.PermissionDecision(in.Decision)
		switch decision {
		case protocol.PermissionAllowOnce, protocol.PermissionAllowAlways, protocol.PermissionDeny:
		default:
			return nil, nil, fmt.Errorf("unknown decision %q (want allow_once, allow_always or deny)", in.Decision)
		}
		answer := protocol.PermissionResponseRequest{SessionID: in.SessionID, PermissionID: in.RequestID, Decision: decision}
		if serverID, sessionID, ok := protocol.ParseSessionRef(in.SessionID); ok && !s.remote.isLocal(serverID) {
			answer.SessionID = sessionID
			res, _, err := s.remote.forward(ctx, serverID, protocol.MsgPermissionRespReq, answer)
			return res, nil, err
		}
		if err := am.ResolvePermission(answer); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"success": true}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "git_status",
		Description: "Inspect git branch, dirty state, and diff summary for a workspace directory",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in gitStatusInput) (*sdkmcp.CallToolResult, any, error) {
		return jsonTextResult(s.git.Status(ctx, in.Cwd, "")), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "search_chats",
		Description: searchChatsDescription,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in searchChatsInput) (*sdkmcp.CallToolResult, any, error) {
		res, err := am.SearchTimeline(protocol.SearchSessionsRequest{
			Query:       in.Query,
			WorkspaceID: in.WorkspaceID,
			Limit:       in.Limit,
			Offset:      in.Offset,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "find_sessions",
		Description: "Find which sessions changed a file, like git blame for sessions: each session's latest change to every matching file, newest first, from its edit and write tool calls and from the diffs of its finished turns. Rows carry sessionId, sessionTitle, workspaceId, path, turnSeq (the timeline row of the change), timestamp and source (tool or diff).",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in findSessionsInput) (*sdkmcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.Path) == "" {
			return nil, nil, errors.New("path is required")
		}
		res, err := am.FindSessions(protocol.FindSessionsRequest{
			Path:            in.Path,
			Since:           in.Since,
			Until:           in.Until,
			Provider:        in.Provider,
			IncludeArchived: in.IncludeArchived,
			Limit:           in.Limit,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_profiles",
		Description: "List the session profiles create_session can start from: name, description, provider, model, mode and the start of the instructions",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, _ listProfilesInput) (*sdkmcp.CallToolResult, any, error) {
		if s.deps.Profiles == nil {
			return jsonTextResult([]profileSummary{}), nil, nil
		}
		list, err := s.deps.Profiles.ListProfiles()
		if err != nil {
			return nil, nil, err
		}
		out := make([]profileSummary, 0, len(list))
		for _, p := range list {
			out = append(out, profileSummary{
				ID:             p.ID,
				Name:           p.Name,
				Description:    p.Description,
				Provider:       p.Provider,
				Model:          p.Model,
				Mode:           p.Mode,
				ThinkingOption: p.ThinkingOption,
				Instructions:   protocol.PreviewText(p.SystemPrompt),
				McpServers:     slices.Sorted(maps.Keys(p.McpServers)),
			})
		}
		return jsonTextResult(out), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "run_workflow",
		Description: "Execute a saved YAML workflow by ID",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in runWorkflowInput) (*sdkmcp.CallToolResult, any, error) {
		if s.deps.Workflows == nil {
			return nil, nil, errors.New("workflows engine unavailable")
		}
		run, err := s.deps.Workflows.Run(in.WorkflowID, in.Cwd, in.Variables)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(run), nil, nil
	})
}

// placeSession starts the session of req in a new worktree on the least loaded host. It is not a child of the caller, which may be on another host.
func (s *Server) placeSession(ctx context.Context, c *catalog, req protocol.CreateSessionRequest) (*sdkmcp.CallToolResult, any, error) {
	place := s.remote.placer()
	if place == nil {
		return nil, nil, errors.New("this daemon cannot choose a host")
	}
	if req.Budget != nil {
		return nil, nil, errors.New("budget needs a subagent on this host; omit server_id or budget")
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, nil, errors.New("initialPrompt is required")
	}
	if me, ok := s.sessions.Get(c.caller); c.caller != "" && ok {
		if req.WorkspaceID == "" && req.Cwd == "" {
			req.WorkspaceID, req.Cwd = me.WorkspaceID, me.Cwd
		}
		if req.Config.Provider == "" {
			req.Config.Provider, req.Config.Model, req.Config.ThinkingOption = me.Provider, me.Model, me.ThinkingOption
		}
	}
	if req.Config.Provider == "" {
		return nil, nil, errors.New("provider is required")
	}
	ws := protocol.CreateWorkspaceRequest{Cwd: req.Cwd, CreateWorktree: true, InitialSession: &req.Config, InitialPrompt: req.Prompt, Placement: &protocol.PlacementRequest{}}
	if req.WorkspaceID != "" {
		w, ok, err := s.st.GetWorkspace(req.WorkspaceID)
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			return nil, nil, errors.New("workspace not found")
		}
		ws.ProjectID, ws.Cwd = w.ProjectID, w.Cwd
	}
	if c.caller != "" {
		req.Config.Labels = withDispatcher(req.Config.Labels, c.caller)
	}
	resp, err := place(ctx, ws)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]any{"workspaceId": resp.Workspace.ID, "branch": resp.Workspace.Branch, "host": "this host"}
	if resp.Session != nil {
		out["sessionId"] = resp.Session.ID
	}
	if resp.PlacedBecause != "" {
		out["placedBecause"] = resp.PlacedBecause
	}
	if resp.Host != nil {
		out["host"], out["server_id"] = resp.Host.Name, resp.Host.ServerID
	}
	return jsonTextResult(out), nil, nil
}

// withDispatcher adds to the labels of a session on another host which session of this one gave it its task: that is no parent it knows.
func withDispatcher(labels map[string]string, caller string) map[string]string {
	out := maps.Clone(labels)
	if out == nil {
		out = map[string]string{}
	}
	host, _ := os.Hostname()
	by := protocol.TaskDispatcher{Kind: string(protocol.ProvenanceMCPSession), HostName: host}
	if caller != "" {
		by.Kind, by.SessionID = protocol.TaskBySession, caller
	}
	out[protocol.LabelDispatchedBy] = by.Label()
	return out
}
