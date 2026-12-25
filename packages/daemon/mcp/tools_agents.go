//go:build !js

package mcp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/agent"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type listAgentsInput struct {
	WorkspaceID     string `json:"workspace_id,omitempty" jsonschema:"Optional workspace ID filter"`
	IncludeArchived bool   `json:"include_archived,omitempty" jsonschema:"Include archived agents"`
	ServerID        string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId (from list_hosts); omit for this daemon"`
}

type createAgentInput struct {
	Profile          string            `json:"profile,omitempty" jsonschema:"Agent profile to start from, by name or ID (from list_profiles). It supplies the provider, model, mode, thinking option, instructions and MCP servers; pass the other settings only to override them"`
	Provider         string            `json:"provider,omitempty" jsonschema:"Provider ID or provider/model (claude, codex, opencode, cursor, kimi, pi, omp, gemini, demo). An agent that leaves it out starts a child with its own provider, model and thinking option, or with the ones the user chose for subagents. Call list_providers and list_models when unsure"`
	Model            string            `json:"model,omitempty" jsonschema:"Optional model ID"`
	Title            string            `json:"title,omitempty" jsonschema:"Optional agent title"`
	InitialPrompt    string            `json:"initialPrompt,omitempty" jsonschema:"Initial task prompt for the agent"`
	Prompt           string            `json:"prompt,omitempty" jsonschema:"Alias of initialPrompt"`
	WorkspaceID      string            `json:"workspaceId,omitempty" jsonschema:"Target workspace ID. From an agent, omission places the subagent in your own workspace"`
	LegacyWorkspace  string            `json:"workspace_id,omitempty" jsonschema:"Alias of workspaceId"`
	Cwd              string            `json:"cwd,omitempty" jsonschema:"Working directory; defaults to the workspace (or your) directory"`
	ModeID           string            `json:"modeId,omitempty" jsonschema:"Session mode from inspect_provider (default, plan, full-access ...)"`
	ThinkingOptionID string            `json:"thinkingOptionId,omitempty" jsonschema:"Thinking option ID from list_models"`
	SystemPrompt     string            `json:"systemPrompt,omitempty" jsonschema:"Extra system instructions for the agent"`
	NotifyOnFinish   *bool             `json:"notifyOnFinish,omitempty" jsonschema:"From an agent: get a message when the new agent finishes, errors, needs permission or is closed (default true)"`
	Labels           map[string]string `json:"labels,omitempty" jsonschema:"Optional string labels"`
	ServerID         string            `json:"server_id,omitempty" jsonschema:"Optional connected host serverId (from list_hosts); remote creation needs workspaceId and provider. auto starts the agent in a new worktree of your (or the cwd or workspaceId) project on the least loaded host that has the project and room"`
	Budget           *budgetInput      `json:"budget,omitempty" jsonschema:"From an agent: what the subagent may spend (turns, tokens, costUsd); it is told when it runs low and stops when it runs out. Omitted: the daemon's default child budget"`
}

type sendPromptInput struct {
	AgentID            string `json:"agentId" jsonschema:"Target agent ID, or a group of your children: @children, @idle, @<provider> or @workspace:<id>"`
	Prompt             string `json:"prompt" jsonschema:"Message text"`
	ActiveTurnBehavior string `json:"activeTurnBehavior,omitempty" jsonschema:"For a running recipient: queue (wait for the turn to end), steer (join the running turn) or interrupt (replace it). Leave out unless the message cannot wait"`
	NotifyOnFinish     *bool  `json:"notifyOnFinish,omitempty" jsonschema:"From an agent: get a message when the recipient finishes this work (default true)"`
}

type sendMessageInput struct {
	AgentID  string `json:"agent_id" jsonschema:"Target agent ID, or a group of your children: @children, @idle, @<provider> or @workspace:<id>"`
	Text     string `json:"text" jsonschema:"Follow-up message text"`
	ServerID string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId that owns the agent"`
}

type waitAgentInput struct {
	AgentID   string `json:"agent_id" jsonschema:"Agent ID to wait for"`
	TimeoutMs int    `json:"timeout_ms,omitempty" jsonschema:"Timeout in milliseconds (default 30000)"`
	ServerID  string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId that owns the agent"`
}

type stopAgentInput struct {
	AgentID  string `json:"agent_id" jsonschema:"Agent ID to abort"`
	ServerID string `json:"server_id,omitempty" jsonschema:"Optional connected host serverId that owns the agent"`
}

type agentIDInput struct {
	AgentID string `json:"agentId" jsonschema:"Agent ID"`
}

type agentActivityInput struct {
	AgentID  string `json:"agentId" jsonschema:"Agent ID, or serverId/agentId for an agent on a connected host"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Number of entries to include (default 20): the most recent ones, the first ones of the sinceSeq/untilSeq range, or the best query matches"`
	Offset   int    `json:"offset,omitempty" jsonschema:"Number of newest entries to skip, to page back through older activity (default 0); ignored when sinceSeq/untilSeq is set"`
	SinceSeq int64  `json:"sinceSeq,omitempty" jsonschema:"Read entries from this timeline sequence on, oldest first, each prefixed with #sequence; nextSinceSeq in the result continues the range"`
	UntilSeq int64  `json:"untilSeq,omitempty" jsonschema:"Last timeline sequence to read when sinceSeq is set (default: the newest)"`
	Query    string `json:"query,omitempty" jsonschema:"Words to search for in this agent's timeline; returns the matching entries (matches) with context entries around each, prefixed with #sequence"`
	Context  int    `json:"context,omitempty" jsonschema:"Entries to show on each side of a query match (default 2, at most 10)"`
}

type updateAgentInput struct {
	AgentID          string `json:"agentId" jsonschema:"Agent ID"`
	Title            string `json:"title,omitempty" jsonschema:"New agent title"`
	Model            string `json:"model,omitempty" jsonschema:"New model ID"`
	ModeID           string `json:"modeId,omitempty" jsonschema:"New session mode"`
	ThinkingOptionID string `json:"thinkingOptionId,omitempty" jsonschema:"New thinking option"`
}

type setModeInput struct {
	AgentID string `json:"agentId" jsonschema:"Agent ID"`
	ModeID  string `json:"modeId" jsonschema:"Session mode (default, plan, full-access, or a provider mode from inspect_provider)"`
}

type respondPermissionInput struct {
	AgentID   string `json:"agentId" jsonschema:"Agent ID, or serverId/agentId for a swarm worker on a connected host"`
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

type findAgentsInput struct {
	Path            string `json:"path" jsonschema:"File path relative to the repository root, a directory, or a glob such as src/**/*.ts; a bare name like manager.go matches it in any directory"`
	Since           string `json:"since,omitempty" jsonschema:"Only changes at or after this time: ISO date, today, yesterday, 24h, 3d or 2w"`
	Until           string `json:"until,omitempty" jsonschema:"Only changes before this time, in the same forms as since"`
	Provider        string `json:"provider,omitempty" jsonschema:"Only agents of this provider ID (claude, codex, ...)"`
	IncludeArchived bool   `json:"includeArchived,omitempty" jsonschema:"Include archived agents"`
	Limit           int    `json:"limit,omitempty" jsonschema:"Max rows (default 50, at most 200)"`
}

// searchChatsDescription documents the query language of protocol.ParseSearchQuery for agents calling search_chats.
const searchChatsDescription = `Search agent conversations by title, message, tool call and touched file. Matches list the agent, the timeline sequence to open, the match kind (title, message, tool, file) and a snippet; agents whose title matches come first, then newest first. Page with offset while hasMore is true; warnings name query parts that were not used as written.

Query language: every term must appear in one entry (case and accent insensitive, CJK substrings work), "quoted phrases" match exactly, -term excludes entries with term. Fields narrow the agents searched, a repeated field matches any of its values:
in:title|messages|tools, provider:<id>, model:<substring>, status:running|idle|error|attention, workspace:<id or title prefix>, project:<name or id>, label:<label name>, archived:true|false|any (default false), pinned:true|false, parent:<agentId>, file:<path, directory or glob>, pr:true|false|<number>, after:/before: with an ISO date or today, yesterday, 24h, 3d, 2w.
Example: provider:claude file:src/**/*.ts after:3d "rate limit"`

type listProfilesInput struct{}

// profileSummary is an agent profile as list_profiles shows it: enough to choose one. Its MCP servers are named only, since their settings may hold credentials.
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

// agentSummary is the compact agent view returned by agent tools.
type agentSummary struct {
	AgentID            string                            `json:"agentId"`
	Title              string                            `json:"title"`
	Provider           string                            `json:"provider"`
	Profile            string                            `json:"profile,omitempty"`
	Model              string                            `json:"model,omitempty"`
	Mode               string                            `json:"mode,omitempty"`
	Status             protocol.AgentStatus              `json:"status"`
	Cwd                string                            `json:"cwd"`
	WorkspaceID        string                            `json:"workspaceId,omitempty"`
	ParentAgentID      string                            `json:"parentAgentId,omitempty"`
	Archived           bool                              `json:"archived,omitempty"`
	LastError          string                            `json:"lastError,omitempty"`
	QueuedMessages     int                               `json:"queuedMessages,omitempty"`
	PendingPermissions []protocol.AgentPermissionRequest `json:"pendingPermissions,omitempty"`
	UsageLimit         *protocol.AgentUsageLimit         `json:"usageLimit,omitempty"`
	Goal               *protocol.AgentGoal               `json:"goal,omitempty"`
	Limits             *protocol.AgentLimits             `json:"limits,omitempty"`
	// AwaitingQuestionID is the ask_parent question the agent waits on.
	AwaitingQuestionID string `json:"awaitingQuestionId,omitempty"`
	// AwaitingLock is the lock the agent waits for; it continues by itself once the lock is its own.
	AwaitingLock string    `json:"awaitingLock,omitempty"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

func summarize(a protocol.AgentSnapshot) agentSummary {
	return agentSummary{
		AgentID:            a.ID,
		Title:              a.Title,
		Provider:           a.Provider,
		Profile:            a.ProfileName,
		Model:              a.Model,
		Mode:               a.Mode,
		Status:             a.Status,
		Cwd:                a.Cwd,
		WorkspaceID:        a.WorkspaceID,
		ParentAgentID:      a.ParentAgentID,
		Archived:           a.Archived,
		LastError:          a.LastError,
		QueuedMessages:     len(a.QueuedMessages),
		PendingPermissions: a.PendingPermissions,
		UsageLimit:         a.UsageLimit,
		Goal:               a.Goal,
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

// summarizeAwaiting is summarize plus the ask_parent question or lock the agent waits for.
func (s *Server) summarizeAwaiting(a protocol.AgentSnapshot) agentSummary {
	out := summarize(a)
	if s.deps.Locks != nil {
		out.AwaitingLock, _ = s.deps.Locks.Waiting(a.ID)
	}
	if q, ok := s.agents.OpenParentQuestion(a.ID); ok {
		out.AwaitingQuestionID = q.ID
	}
	return out
}

// receiptResult is the per-recipient report of a send: what happens to the message, its queue entry and the sender's other waiting messages.
func receiptResult(r agent.DeliveryReceipt) map[string]any {
	out := map[string]any{
		"agentId":            r.Agent.ID,
		"status":             r.Agent.Status,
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
func deliverGroup(am *agent.Manager, caller, addr string, req protocol.SendAgentMessageRequest) (*sdkmcp.CallToolResult, any, error) {
	targets, err := am.ResolveGroupAddress(caller, addr)
	if err != nil {
		return nil, nil, err
	}
	out := make([]map[string]any, 0, len(targets))
	for _, t := range targets {
		r := req
		r.AgentID = t.ID
		receipt, err := am.Deliver(r)
		if err != nil {
			out = append(out, map[string]any{"agentId": t.ID, "error": err.Error()})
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

func (s *Server) registerAgentTools(c *catalog) {
	const g = protocol.KajiToolGroupOrchestration
	am := s.agents

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_agents",
		Description: "List coding agents managed by the Kaji daemon",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in listAgentsInput) (*sdkmcp.CallToolResult, any, error) {
		if res, ok, err := s.remote.forward(ctx, in.ServerID, protocol.MsgFetchAgentsReq, map[string]any{"workspaceId": in.WorkspaceID, "includeArchived": in.IncludeArchived}); ok {
			return res, nil, err
		}
		list := am.List(in.WorkspaceID, in.IncludeArchived)
		out := make([]agentSummary, 0, len(list))
		for _, a := range list {
			out = append(out, s.summarizeAwaiting(a))
		}
		return jsonTextResult(out), nil, nil
	})

	createDesc := "Create a coding agent with an initial prompt. Returns without waiting for completion. Requires a profile (see list_profiles) or a provider (and usually a model); call list_providers and list_models first if unsure."
	if c.caller != "" {
		createDesc = "Create a subagent. Without workspaceId it runs in your own workspace; you get a message when it finishes, errors, needs permission or is closed unless notifyOnFinish is false. Returns without waiting for completion. The subagent runs your own provider, model and thinking option, or the ones the user chose for subagents, unless you name a profile (see list_profiles) or a provider; a provider without a model uses that provider's default model. In your project it also follows your task rules."
	}
	addTool(c, g, &sdkmcp.Tool{
		Name:        "create_agent",
		Description: createDesc,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in createAgentInput) (*sdkmcp.CallToolResult, any, error) {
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
				return nil, nil, errors.New("profile names a profile of this host; pass the provider, model and systemPrompt for an agent on another host")
			}
			if s.deps.Profiles == nil {
				return nil, nil, errors.New("agent profiles unavailable")
			}
			p, err := s.deps.Profiles.Find(in.Profile)
			if err != nil {
				return nil, nil, err
			}
			// The ceiling of an outside client also holds for the mode of a profile. An agent's is applied when the child is created.
			if mode == "" && c.caller == "" {
				mode = p.Mode
			}
		}
		mode, err := c.clampMode(mode)
		if err != nil {
			return nil, nil, err
		}
		createReq := protocol.CreateAgentRequest{
			WorkspaceID: workspaceID,
			Cwd:         in.Cwd,
			Config: protocol.AgentConfig{
				ProfileID:      in.Profile,
				Provider:       provider,
				Model:          model,
				Mode:           mode,
				ThinkingOption: in.ThinkingOptionID,
				Title:          in.Title,
				SystemPrompt:   in.SystemPrompt,
				Labels:         in.Labels,
			},
			Prompt: prompt,
			Budget: in.Budget.budget(),
		}
		if in.ServerID == serverAuto {
			return s.placeAgent(ctx, c, createReq)
		}
		if !s.remote.isLocal(in.ServerID) {
			// The caller agent lives on this daemon, so the remote agent is created without parent notifications.
			if workspaceID == "" || provider == "" {
				return nil, nil, errors.New("remote agent creation needs workspaceId and provider on the destination host")
			}
			res, _, err := s.remote.forward(ctx, in.ServerID, protocol.MsgCreateAgentReq, createReq)
			return res, nil, err
		}
		if c.caller == "" && workspaceID == "" && strings.TrimSpace(in.Cwd) == "" {
			return nil, nil, errors.New("cwd or workspaceId is required")
		}
		createReq.CallerAgentID = c.caller
		createReq.NotifyOnFinish = c.caller != "" && boolOr(in.NotifyOnFinish, true)
		ag, err := am.Create(createReq)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(summarize(ag)), nil, nil
	})

	sendDesc := "Send a prompt to an agent. Returns at once. A running turn is interrupted unless activeTurnBehavior is steer or queue."
	if c.caller != "" {
		sendDesc = "Send a message to another agent. Returns at once with guidance saying whether the message waits for the running turn to end, joins it, or interrupts it. Leave activeTurnBehavior out unless the message cannot wait. You get a message when the recipient finishes this work unless notifyOnFinish is false; the report includes its last response."
	}
	addTool(c, g, &sdkmcp.Tool{
		Name:        "send_agent_prompt",
		Description: sendDesc,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in sendPromptInput) (*sdkmcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.Prompt) == "" {
			return nil, nil, errors.New("prompt is required")
		}
		if err := c.checkAgentMode(am, in.AgentID); err != nil {
			return nil, nil, err
		}
		behavior := in.ActiveTurnBehavior
		if behavior == "" && c.caller == "" {
			behavior = protocol.ActiveTurnInterrupt
		}
		msg := protocol.SendAgentMessageRequest{
			AgentID:            in.AgentID,
			Text:               in.Prompt,
			SourceAgentID:      c.caller,
			ActiveTurnBehavior: behavior,
			NotifyOnFinish:     c.caller != "" && boolOr(in.NotifyOnFinish, true),
		}
		if agent.IsGroupAddress(in.AgentID) {
			return deliverGroup(am, c.caller, in.AgentID, msg)
		}
		receipt, err := am.Deliver(msg)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(receiptResult(receipt)), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "send_agent_message",
		Description: "Send a follow-up task message to an existing coding agent (queued while it is running). Prefer send_agent_prompt",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in sendMessageInput) (*sdkmcp.CallToolResult, any, error) {
		if agent.IsGroupAddress(in.AgentID) {
			if !s.remote.isLocal(in.ServerID) {
				return nil, nil, errors.New("group addresses resolve among your children on this daemon; omit server_id")
			}
			return deliverGroup(am, c.caller, in.AgentID, protocol.SendAgentMessageRequest{Text: in.Text, SourceAgentID: c.caller})
		}
		if res, ok, err := s.remote.forward(ctx, in.ServerID, protocol.MsgSendAgentMsgReq, protocol.SendAgentMessageRequest{AgentID: in.AgentID, Text: in.Text}); ok {
			return res, nil, err
		}
		if err := c.checkAgentMode(am, in.AgentID); err != nil {
			return nil, nil, err
		}
		receipt, err := am.Deliver(protocol.SendAgentMessageRequest{
			AgentID:       in.AgentID,
			Text:          in.Text,
			SourceAgentID: c.caller,
		})
		if err != nil {
			return nil, nil, err
		}
		out := map[string]any{"agent": summarize(receipt.Agent), "guidance": receipt.Guidance}
		if receipt.QueuedMessageID != "" {
			out["queuedMessageId"] = receipt.QueuedMessageID
		}
		if len(receipt.PendingFromSender) > 0 {
			out["pendingFromSender"] = receipt.PendingFromSender
		}
		return jsonTextResult(out), nil, nil
	})

	waitDesc := "Wait for a running coding agent to finish its current turn and return its last message"
	if c.caller != "" {
		waitDesc = "Wait a short time for a running coding agent to finish its current turn and return its last message; you are not told again about an end you waited for. For longer work end your turn instead: the message about its end wakes you."
	}
	addTool(c, g, &sdkmcp.Tool{
		Name:        "wait_for_agent",
		Description: waitDesc,
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in waitAgentInput) (*sdkmcp.CallToolResult, any, error) {
		timeout := waitTimeout(in.TimeoutMs, 30*time.Second)
		if !s.remote.isLocal(in.ServerID) {
			rctx, rcancel := context.WithTimeout(ctx, timeout+10*time.Second)
			defer rcancel()
			res, _, err := s.remote.forward(rctx, in.ServerID, protocol.MsgWaitForFinishReq, protocol.WaitForFinishRequest{AgentID: in.AgentID, TimeoutMs: int(timeout / time.Millisecond)})
			return res, nil, err
		}
		wctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		res, err := am.WaitForAgent(wctx, c.caller, in.AgentID)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "get_agent_status",
		Description: "Return the latest snapshot of an agent, including pending permissions and its last response",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in agentIDInput) (*sdkmcp.CallToolResult, any, error) {
		snap, ok := am.Get(in.AgentID)
		if !ok {
			return nil, nil, fmt.Errorf("agent %q not found", in.AgentID)
		}
		return jsonTextResult(map[string]any{"agent": s.summarizeAwaiting(snap), "lastMessage": am.LastAssistantText(in.AgentID)}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "get_agent_activity",
		Description: "Return recent agent timeline entries as a curated summary (page back through older entries with offset while hasMore is true), the entries of a timeline sequence range (sinceSeq/untilSeq), such as history a context handoff omitted, or the entries matching a query with context around each. Archived agents and agents on connected hosts (serverId/agentId) are readable. To answer a question about a long conversation, prefer read_agent",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in agentActivityInput) (*sdkmcp.CallToolResult, any, error) {
		act, err := am.ReadActivity(ctx, protocol.AgentActivityRequest{
			AgentID:  in.AgentID,
			Limit:    in.Limit,
			Offset:   in.Offset,
			SinceSeq: in.SinceSeq,
			UntilSeq: in.UntilSeq,
			Query:    in.Query,
			Context:  in.Context,
		}, c.principal == nil)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(act), nil, nil
	})

	cancelTool := func(name, desc string) {
		addTool(c, g, &sdkmcp.Tool{Name: name, Description: desc}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in agentIDInput) (*sdkmcp.CallToolResult, any, error) {
			if _, ok := am.Get(in.AgentID); !ok {
				return nil, nil, fmt.Errorf("agent %q not found", in.AgentID)
			}
			if err := am.AbortFor(c.caller, in.AgentID); err != nil {
				return nil, nil, err
			}
			return jsonTextResult(map[string]any{"canceled": true, "agentId": in.AgentID}), nil, nil
		})
	}
	cancelTool("cancel_agent", "Abort an agent's current run but keep the agent alive")
	addTool(c, g, &sdkmcp.Tool{
		Name:        "stop_agent",
		Description: "Abort the currently running turn of a coding agent (same as cancel_agent)",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in stopAgentInput) (*sdkmcp.CallToolResult, any, error) {
		if !s.remote.isLocal(in.ServerID) {
			// As with an agent here, the caller needs no message about the end it causes.
			am.UnsubscribeFinish(c.caller, protocol.AgentRef(in.ServerID, in.AgentID))
		}
		if res, ok, err := s.remote.forward(ctx, in.ServerID, protocol.MsgAbortAgentReq, map[string]string{"agentId": in.AgentID}); ok {
			return res, nil, err
		}
		if err := am.AbortFor(c.caller, in.AgentID); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"aborted": true, "agentId": in.AgentID}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "archive_agent",
		Description: "Soft-delete an agent: abort its run and remove it from the active list",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in agentIDInput) (*sdkmcp.CallToolResult, any, error) {
		if in.AgentID == c.caller {
			return nil, nil, errors.New("an agent cannot archive itself")
		}
		am.UnsubscribeFinish(c.caller, in.AgentID)
		_ = am.Abort(in.AgentID)
		ag, err := am.Archive(in.AgentID, true)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(summarize(ag)), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "kill_agent",
		Description: "Terminate an agent permanently and delete its history",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in agentIDInput) (*sdkmcp.CallToolResult, any, error) {
		if in.AgentID == c.caller {
			return nil, nil, errors.New("an agent cannot kill itself")
		}
		if _, ok := am.Get(in.AgentID); !ok {
			return nil, nil, fmt.Errorf("agent %q not found", in.AgentID)
		}
		am.UnsubscribeFinish(c.caller, in.AgentID)
		if err := am.Delete(in.AgentID); err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"killed": true, "agentId": in.AgentID}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "update_agent",
		Description: "Update an agent's title or runtime settings (model, mode, thinking option)",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in updateAgentInput) (*sdkmcp.CallToolResult, any, error) {
		mode := in.ModeID
		if mode != "" {
			var err error
			if mode, err = c.clampMode(mode); err != nil {
				return nil, nil, err
			}
		}
		ag, err := am.Update(protocol.UpdateAgentRequest{
			AgentID:        in.AgentID,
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
		Name:        "set_agent_mode",
		Description: "Switch an agent's session mode (default, plan, full-access, or a provider mode)",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in setModeInput) (*sdkmcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.ModeID) == "" {
			return nil, nil, errors.New("modeId is required")
		}
		mode, err := c.clampMode(in.ModeID)
		if err != nil {
			return nil, nil, err
		}
		ag, err := am.Update(protocol.UpdateAgentRequest{AgentID: in.AgentID, Mode: mode})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"success": true, "newMode": ag.Mode}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_pending_permissions",
		Description: "Return all pending permission requests across all agents",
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
		answer := protocol.PermissionResponseRequest{AgentID: in.AgentID, PermissionID: in.RequestID, Decision: decision}
		if serverID, agentID, ok := protocol.ParseAgentRef(in.AgentID); ok && !s.remote.isLocal(serverID) {
			answer.AgentID = agentID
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
		res, err := am.SearchTimeline(protocol.SearchAgentsRequest{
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
		Name:        "find_agents",
		Description: "Find which agents changed a file, like git blame for agents: each agent's latest change to every matching file, newest first, from its edit and write tool calls and from the diffs of its finished turns. Rows carry agentId, agentTitle, workspaceId, path, turnSeq (the timeline row of the change), timestamp and source (tool or diff).",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in findAgentsInput) (*sdkmcp.CallToolResult, any, error) {
		if strings.TrimSpace(in.Path) == "" {
			return nil, nil, errors.New("path is required")
		}
		res, err := am.FindAgents(protocol.FindAgentsRequest{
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
		Description: "List the agent profiles create_agent can start from: name, description, provider, model, mode and the start of the instructions",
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

// placeAgent starts the agent of req in a new worktree on the least loaded host. It is not a child of the caller, which may be on another host.
func (s *Server) placeAgent(ctx context.Context, c *catalog, req protocol.CreateAgentRequest) (*sdkmcp.CallToolResult, any, error) {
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
	if me, ok := s.agents.Get(c.caller); c.caller != "" && ok {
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
	ws := protocol.CreateWorkspaceRequest{Cwd: req.Cwd, CreateWorktree: true, InitialAgent: &req.Config, InitialPrompt: req.Prompt, Placement: &protocol.PlacementRequest{}}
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
	resp, err := place(ctx, ws)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]any{"workspaceId": resp.Workspace.ID, "branch": resp.Workspace.Branch, "host": "this host"}
	if resp.Agent != nil {
		out["agentId"] = resp.Agent.ID
	}
	if resp.Host != nil {
		out["host"], out["server_id"] = resp.Host.Name, resp.Host.ServerID
	}
	return jsonTextResult(out), nil, nil
}
