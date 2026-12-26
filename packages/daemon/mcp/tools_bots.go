//go:build !js

package mcp

import (
	"context"
	"errors"
	"slices"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/bots"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type botListInput struct{}

type botListItemsInput struct {
	ItemID string                 `json:"itemId,omitempty" jsonschema:"Read one item with its full history, including closed work"`
	Status protocol.BotItemStatus `json:"status,omitempty" jsonschema:"Filter by needs_you, in_progress, waiting, planned or closed. Defaults to all open work."`
	Offset int                    `json:"offset,omitempty" jsonschema:"Zero-based offset for the next page"`
}

type botCreateItemInput struct {
	BotID            string   `json:"botId,omitempty" jsonschema:"Bot ID or handle; omitted defaults to the calling bot"`
	GroupID          string   `json:"groupId,omitempty" jsonschema:"Optional bot group ID"`
	Title            string   `json:"title" jsonschema:"Short work item title"`
	Summary          string   `json:"summary,omitempty" jsonschema:"Details or context"`
	Status           string   `json:"status,omitempty" jsonschema:"needs_you, in_progress, waiting, planned, or closed"`
	WaitReason       string   `json:"waitReason,omitempty" jsonschema:"Why the item is waiting"`
	SuggestedReplies []string `json:"suggestedReplies,omitempty" jsonschema:"One-click suggested replies when asking the owner"`
	Source           string   `json:"source,omitempty" jsonschema:"Origin channel or trigger"`
	AskedBy          string   `json:"askedBy,omitempty" jsonschema:"Who requested this work"`
}

type botUpdateItemInput struct {
	ItemID           string   `json:"itemId" jsonschema:"Work item ID to update"`
	Title            *string  `json:"title,omitempty" jsonschema:"New title"`
	Summary          *string  `json:"summary,omitempty" jsonschema:"Updated summary"`
	Status           *string  `json:"status,omitempty" jsonschema:"needs_you, in_progress, waiting, planned, or closed"`
	WaitReason       *string  `json:"waitReason,omitempty" jsonschema:"Wait reason when status is waiting"`
	SuggestedReplies []string `json:"suggestedReplies,omitempty" jsonschema:"Optional suggested replies for needs_you items"`
	Comment          string   `json:"comment,omitempty" jsonschema:"Optional progress note appended to item comments"`
}

type botAskOwnerInput struct {
	BotID            string   `json:"botId,omitempty" jsonschema:"Bot ID or handle; omitted defaults to the calling bot"`
	ItemID           string   `json:"itemId,omitempty" jsonschema:"Existing item ID to mark needs_you; omitted creates a new item"`
	Title            string   `json:"title" jsonschema:"Question or decision headline for the owner"`
	Question         string   `json:"question" jsonschema:"Concise context and what you need the owner to decide"`
	SuggestedReplies []string `json:"suggestedReplies,omitempty" jsonschema:"2-4 short one-click reply options"`
}

type botReadMemoryInput struct {
	BotID string `json:"botId,omitempty" jsonschema:"Bot ID or handle; omitted defaults to the calling bot"`
}

type botSuggestInput struct {
	BotID        string `json:"botId,omitempty" jsonschema:"Bot ID or handle; omitted defaults to the calling bot"`
	Title        string `json:"title" jsonschema:"Short, concrete title of the suggested next step"`
	Reason       string `json:"reason" jsonschema:"Why this deserves the owner's attention (cite files, PRs, or findings)"`
	ActionPrompt string `json:"actionPrompt" jsonschema:"Prompt to execute if the owner clicks Accept"`
	ItemID       string `json:"itemId,omitempty" jsonschema:"Optional existing bot item ID this suggestion relates to"`
}

type botWriteMemoryInput struct {
	BotID   string `json:"botId,omitempty" jsonschema:"Bot ID or handle; omitted defaults to the calling bot"`
	Topic   string `json:"topic,omitempty" jsonschema:"Optional topic slug inside memory/; empty updates MEMORY.md"`
	Mode    string `json:"mode,omitempty" jsonschema:"'append' (default for single notes on MEMORY.md) or 'replace' to overwrite the full file"`
	Content string `json:"content" jsonschema:"Plain Markdown memory content without secrets or API keys"`
}

type botSpawnWorkerInput struct {
	BotID     string `json:"botId,omitempty" jsonschema:"Bot ID or handle; omitted defaults to the calling bot"`
	ProjectID string `json:"projectId,omitempty" jsonschema:"Project ID to branch from"`
	Cwd       string `json:"cwd,omitempty" jsonschema:"Repository path when projectId is omitted"`
	Title     string `json:"title,omitempty" jsonschema:"Worker task title"`
	Branch    string `json:"branch,omitempty" jsonschema:"Optional git branch name"`
	Prompt    string `json:"prompt" jsonschema:"Detailed engineering prompt for the isolated worktree worker"`
	ItemID    string `json:"itemId,omitempty" jsonschema:"Optional bot item ID to attach this worker to"`
}

type botPostGroupMessageInput struct {
	GroupID   string `json:"groupId" jsonschema:"Bot group ID"`
	Content   string `json:"content" jsonschema:"Message content; include @handle to wake another member bot"`
	ItemID    string `json:"itemId,omitempty" jsonschema:"Optional linked bot item ID"`
	ReplyToID string `json:"replyToId,omitempty" jsonschema:"Optional group message ID being replied to"`
}

type botGroupWriteMemoryInput struct {
	GroupID string `json:"groupId,omitempty" jsonschema:"Bot group ID (defaults to calling group bot's group)"`
	Content string `json:"content" jsonschema:"Shared fact, rule, or decision to save in SHARED_MEMORY.md"`
	Mode    string `json:"mode,omitempty" jsonschema:"append (default) or replace"`
}

type botGroupListInput struct{}

type botCreateInput struct {
	Name           string `json:"name,omitempty" jsonschema:"Display name for the new specialist bot (required unless templateId is provided)"`
	Handle         string `json:"handle,omitempty" jsonschema:"Optional lowercase @handle (auto-generated if omitted)"`
	Purpose        string `json:"purpose,omitempty" jsonschema:"Concise description of the bot's role and scope"`
	TemplateID     string `json:"templateId,omitempty" jsonschema:"Optional built-in template ID such as pr-review, security-check, bug-investigation, docs-upkeep"`
	Provider       string `json:"provider,omitempty" jsonschema:"Optional provider ID (inherits calling bot's provider when omitted)"`
	Model          string `json:"model,omitempty" jsonschema:"Optional model ID"`
	PermissionMode string `json:"permissionMode,omitempty" jsonschema:"Optional permission mode: ask, accept_edits, auto, or full"`
}

type botGroupCreateInput struct {
	GroupID        string   `json:"groupId,omitempty" jsonschema:"Optional existing group ID to update; omit to create a new group"`
	Name           string   `json:"name" jsonschema:"Group chat display name"`
	Description    string   `json:"description,omitempty" jsonschema:"Group goal or description"`
	Members        []string `json:"members" jsonschema:"List of member bot IDs or @handles to include in the group"`
	IncludeSelf    bool     `json:"includeSelf,omitempty" jsonschema:"Also include the calling bot as a member of the group"`
	RoutingMode    string   `json:"routingMode,omitempty" jsonschema:"Plain-message routing mode: auto, lead (default), all, or mention_only"`
	LeadBot        string   `json:"leadBot,omitempty" jsonschema:"Optional Lead/Coordinator bot ID or @handle"`
	MaxAutoHops    int      `json:"maxAutoHops,omitempty" jsonschema:"Optional max bot-to-bot handoff hops (1-10, default 4)"`
	InitialMessage string   `json:"initialMessage,omitempty" jsonschema:"Optional kickoff message posted immediately to start group collaboration"`
}

type botMessageBotInput struct {
	BotID   string `json:"botId" jsonschema:"Target bot ID or @handle to message"`
	Prompt  string `json:"prompt" jsonschema:"Task, question, or instructions to send to the target bot"`
	NewChat bool   `json:"newChat,omitempty" jsonschema:"Start a fresh 1-on-1 session instead of reusing the target bot's home session"`
	Wait    bool   `json:"wait,omitempty" jsonschema:"Wait up to 90s for the target bot's final reply and return it"`
}

// clampBotPermission returns the permission a bot may give to a bot it creates: what it asked for, but never more than its own.
func clampBotPermission(asked, own protocol.BotPermissionMode) protocol.BotPermissionMode {
	order := []protocol.BotPermissionMode{protocol.BotPermAsk, protocol.BotPermAcceptEdits, protocol.BotPermAuto, protocol.BotPermFull}
	if at := slices.Index(order, asked); at < 0 || at > slices.Index(order, own) {
		return own
	}
	return asked
}

// registerBotTools registers Orca Bots tools for bot sessions and external clients.
// Look Around sessions (label kaji.bot_role=look_around) are restricted to read-only tools.
func (s *Server) registerBotTools(c *catalog) {
	bs := s.deps.Bots
	if bs == nil {
		return
	}
	g := protocol.KajiToolGroupOrchestration

	callerBotMeta := func() (botID, botHandle, role string) {
		if c.caller == "" {
			return "", "", ""
		}
		if snap, ok := s.sessions.Get(c.caller); ok && snap.Labels != nil {
			return snap.Labels["kaji.bot_id"], snap.Labels["kaji.bot_handle"], snap.Labels["kaji.bot_role"]
		}
		return "", "", ""
	}
	callerBotGroupID := func() string {
		if c.caller == "" {
			return ""
		}
		if snap, ok := s.sessions.Get(c.caller); ok && snap.Labels != nil {
			return strings.TrimSpace(snap.Labels["kaji.bot_group_id"])
		}
		return ""
	}
	resolveBotID := func(explicit string) (string, error) {
		if explicit = strings.TrimSpace(explicit); explicit != "" {
			return explicit, nil
		}
		botID, _, _ := callerBotMeta()
		if botID == "" {
			return "", errors.New("botId is required")
		}
		return botID, nil
	}
	callerID, _, callerRole := callerBotMeta()
	isReadOnlyRole := callerRole == "look_around" || callerRole == "memory_upkeep"

	addTool(c, g, &sdkmcp.Tool{
		Name:        "bot_list",
		Description: "List all Orca bots on this daemon with their handle, purpose, status, primary flag, and Needs You counts",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botListInput) (*sdkmcp.CallToolResult, any, error) {
		list, err := bs.ListBots()
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"bots": list}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "bot_group_list",
		Description: "List all multi-bot group chats with their IDs, members, routing modes, and shared directories",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botGroupListInput) (*sdkmcp.CallToolResult, any, error) {
		list, err := bs.ListGroups()
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"groups": list}), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "bot_read_memory",
		Description: "Read a bot's SOUL.md, MEMORY.md, topic files, and skills",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botReadMemoryInput) (*sdkmcp.CallToolResult, any, error) {
		botID, err := resolveBotID(in.BotID)
		if err != nil {
			return nil, nil, err
		}
		snap, err := bs.GetMemory(botID)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(snap), nil, nil
	})

	// bot_suggest is read-only safe: it only proposes next steps for owner approval
	// without mutating files, items, memory, or external systems.
	if callerRole != "memory_upkeep" {
		addTool(c, g, &sdkmcp.Tool{
			Name:        "bot_suggest",
			Description: "Propose a read-only next-step suggestion for the owner during Look Around (never executes until accepted)",
		}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botSuggestInput) (*sdkmcp.CallToolResult, any, error) {
			botID, err := resolveBotID(in.BotID)
			if err != nil {
				return nil, nil, err
			}
			sug, created, err := bs.AddSuggestion(protocol.BotSuggestion{
				BotID:        botID,
				Title:        strings.TrimSpace(in.Title),
				Reason:       strings.TrimSpace(in.Reason),
				ActionPrompt: strings.TrimSpace(in.ActionPrompt),
				ItemID:       strings.TrimSpace(in.ItemID),
			})
			if err != nil {
				return nil, nil, err
			}
			return jsonTextResult(map[string]any{"suggestion": sug, "created": created}), nil, nil
		})
	}

	if callerID != "" && (callerRole == "home" || callerRole == "look_around") {
		addTool(c, g, &sdkmcp.Tool{
			Name:        "bot_list_items",
			Description: "Check your own work before resuming or briefing the owner. Returns up to ten items. Use itemId to read the original goal, decisions and results.",
		}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botListItemsInput) (*sdkmcp.CallToolResult, any, error) {
			if in.ItemID != "" {
				item, err := bs.GetItem(callerID, in.ItemID)
				if err != nil || item.GroupID != "" {
					return nil, nil, errors.New("bot item not found")
				}
				return jsonTextResult(item), nil, nil
			}
			if in.Offset < 0 {
				return nil, nil, errors.New("offset cannot be negative")
			}
			items, err := bs.ListItems(protocol.BotItemListRequest{BotID: callerID, Status: in.Status})
			if err != nil {
				return nil, nil, err
			}
			page := make([]protocol.BotItem, 0, 10)
			count := 0
			for _, item := range items {
				if item.Studio != nil || item.GroupID != "" {
					continue
				}
				if count >= in.Offset && len(page) < cap(page) {
					item.Comments, item.Links = nil, nil
					page = append(page, item)
				}
				count++
			}
			return jsonTextResult(map[string]any{"items": page, "total": count}), nil, nil
		})
	}

	// Read-only bot runs (Look Around, Memory Upkeep) do not receive mutating tools.
	if isReadOnlyRole {
		return
	}

	addTool(c, g, &sdkmcp.Tool{
		Name:        "bot_create_item",
		Description: "Create a tracked work item on a bot's Home panel",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botCreateItemInput) (*sdkmcp.CallToolResult, any, error) {
		botID, err := resolveBotID(in.BotID)
		if err != nil {
			return nil, nil, err
		}
		status := protocol.BotItemStatus(strings.TrimSpace(in.Status))
		if status == "" {
			status = protocol.BotItemInProgress
		}
		groupID := strings.TrimSpace(in.GroupID)
		if groupID == "" {
			groupID = callerBotGroupID()
		}
		item, err := bs.UpsertItem(protocol.BotItem{
			BotID:            botID,
			GroupID:          groupID,
			Title:            strings.TrimSpace(in.Title),
			Summary:          strings.TrimSpace(in.Summary),
			Status:           status,
			WaitReason:       strings.TrimSpace(in.WaitReason),
			SuggestedReplies: in.SuggestedReplies,
			Source:           strings.TrimSpace(in.Source),
			AskedBy:          strings.TrimSpace(in.AskedBy),
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(item), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "bot_update_item",
		Description: "Update an existing bot work item's status, wait reason, summary, suggested replies, or append a comment",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botUpdateItemInput) (*sdkmcp.CallToolResult, any, error) {
		target, err := bs.GetItem(callerID, in.ItemID)
		if err != nil {
			return nil, nil, err
		}
		if group := callerBotGroupID(); group != "" && group != target.GroupID {
			return nil, nil, errors.New("bot item not found")
		}
		if in.Title != nil {
			target.Title = strings.TrimSpace(*in.Title)
		}
		if in.Summary != nil {
			target.Summary = strings.TrimSpace(*in.Summary)
		}
		if in.Status != nil {
			target.Status = protocol.BotItemStatus(strings.TrimSpace(*in.Status))
			if target.Status != protocol.BotItemNeedsYou && target.Status != protocol.BotItemWaiting {
				target.WaitReason = ""
				target.SuggestedReplies = nil
			}
		}
		if in.WaitReason != nil {
			target.WaitReason = strings.TrimSpace(*in.WaitReason)
		}
		if in.SuggestedReplies != nil {
			target.SuggestedReplies = in.SuggestedReplies
		}
		if note := strings.TrimSpace(in.Comment); note != "" {
			_, handle, _ := callerBotMeta()
			authorName := handle
			if authorName == "" {
				authorName = "bot"
			}
			target.Comments = append(target.Comments, protocol.BotItemComment{
				AuthorType: "bot",
				AuthorName: authorName,
				Body:       note,
			})
		}
		saved, err := bs.UpsertItem(target)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(saved), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "bot_ask_owner",
		Description: "Surface a question or decision in the bot's Needs You list with optional one-click suggested replies",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botAskOwnerInput) (*sdkmcp.CallToolResult, any, error) {
		botID, err := resolveBotID(in.BotID)
		if err != nil {
			return nil, nil, err
		}
		item := protocol.BotItem{
			BotID:   botID,
			GroupID: callerBotGroupID(),
			Title:   strings.TrimSpace(in.Title),
			Summary: strings.TrimSpace(in.Question),
		}
		if item.Title == "" || item.Summary == "" {
			return nil, nil, errors.New("title and question are required")
		}
		if in.ItemID != "" {
			bot, err := bs.GetBot(botID)
			if err != nil {
				return nil, nil, err
			}
			existing, err := bs.GetItem(bot.ID, in.ItemID)
			if err != nil || callerID != "" && callerID != bot.ID || item.GroupID != "" && existing.GroupID != item.GroupID {
				return nil, nil, errors.New("bot item not found")
			}
			if existing.Status == protocol.BotItemClosed || existing.AssigneeID == "owner" {
				return nil, nil, errors.New("cannot request a decision on closed or owner-assigned work")
			}
			existing.WaitReason = item.Summary
			item = existing
		}
		item.Status = protocol.BotItemNeedsYou
		item.SuggestedReplies = in.SuggestedReplies
		saved, err := bs.UpsertItem(item)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(saved), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "bot_write_memory",
		Description: "Update a bot's MEMORY.md or a memory/<topic>.md file; refuses content containing credentials or API keys",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botWriteMemoryInput) (*sdkmcp.CallToolResult, any, error) {
		botID, err := resolveBotID(in.BotID)
		if err != nil {
			return nil, nil, err
		}
		if _, redacted := bots.RedactSecretLines(in.Content); redacted > 0 {
			return nil, nil, errors.New("refused to save memory containing secret or credential material")
		}
		var snap protocol.BotMemorySnapshot
		if slug := strings.TrimSpace(in.Topic); slug != "" {
			snap, err = bs.SetMemoryTopic(protocol.BotTextUpdateRequest{
				BotID:   botID,
				Slug:    slug,
				Content: in.Content,
			})
		} else {
			content := in.Content
			mode := strings.ToLower(strings.TrimSpace(in.Mode))
			trimmed := strings.TrimSpace(content)
			// Default to appending new notes to MEMORY.md so recording one preference
			// never wipes prior learned memory unless the caller passes mode="replace"
			// or a full Markdown document starting with a heading.
			if mode != "replace" && (mode == "append" || !strings.HasPrefix(trimmed, "# ")) {
				if cur, curErr := bs.GetMemory(botID); curErr == nil && strings.TrimSpace(cur.Memory) != "" {
					existing := strings.TrimRight(cur.Memory, "\n")
					if !strings.Contains(existing, trimmed) {
						entry := trimmed
						if !strings.HasPrefix(entry, "- ") && !strings.HasPrefix(entry, "* ") && !strings.HasPrefix(entry, "#") {
							entry = "- " + entry
						}
						content = existing + "\n" + entry + "\n"
					} else {
						content = existing + "\n"
					}
				}
			}
			snap, err = bs.SetMemory(protocol.BotTextUpdateRequest{
				BotID:   botID,
				Content: content,
			})
		}
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(snap), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "bot_spawn_worker",
		Description: "Delegate coding work from a bot to an isolated git worktree worker session linked back to the bot",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botSpawnWorkerInput) (*sdkmcp.CallToolResult, any, error) {
		botID, err := resolveBotID(in.BotID)
		if err != nil {
			return nil, nil, err
		}
		res, err := bs.SpawnWorker(ctx, protocol.BotWorkerSpawnRequest{
			BotID:     botID,
			ProjectID: strings.TrimSpace(in.ProjectID),
			Cwd:       strings.TrimSpace(in.Cwd),
			Title:     strings.TrimSpace(in.Title),
			Branch:    strings.TrimSpace(in.Branch),
			Prompt:    in.Prompt,
			ItemID:    strings.TrimSpace(in.ItemID),
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "bot_post_group_message",
		Description: "Post a message in a shared bot group and wake any @mentioned member bots",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botPostGroupMessageInput) (*sdkmcp.CallToolResult, any, error) {
		botID, _, _ := callerBotMeta()
		senderType := "owner"
		if botID != "" {
			senderType = "bot"
		}
		res, err := bs.SendGroupMessage(ctx, protocol.BotGroupSendRequest{
			GroupID:    strings.TrimSpace(in.GroupID),
			SenderType: senderType,
			SenderID:   botID,
			Content:    in.Content,
			ItemID:     strings.TrimSpace(in.ItemID),
			ReplyToID:  strings.TrimSpace(in.ReplyToID),
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "bot_group_write_memory",
		Description: "Append or update shared group memory (SHARED_MEMORY.md) visible to all member bots in a bot group",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botGroupWriteMemoryInput) (*sdkmcp.CallToolResult, any, error) {
		groupID := strings.TrimSpace(in.GroupID)
		if groupID == "" {
			groupID = callerBotGroupID()
		}
		if groupID == "" {
			return nil, nil, errors.New("groupId is required")
		}
		mode := strings.TrimSpace(in.Mode)
		if mode == "" {
			mode = "append"
		}
		snap, err := bs.SetGroupMemory(protocol.BotGroupMemoryUpdateRequest{
			GroupID: groupID,
			Content: in.Content,
			Mode:    mode,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(snap), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "bot_create",
		Description: "Create a new persistent specialist bot (optionally from one of the 24 built-in templates) so it can join group chats or handle delegated work",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botCreateInput) (*sdkmcp.CallToolResult, any, error) {
		callerID, _, _ := callerBotMeta()
		provider := strings.TrimSpace(in.Provider)
		model := strings.TrimSpace(in.Model)
		perm := protocol.BotPermissionMode(strings.TrimSpace(in.PermissionMode))
		if callerID != "" {
			if caller, err := bs.GetBot(callerID); err == nil {
				if provider == "" {
					provider = caller.Provider
					if model == "" {
						model = caller.Model
					}
				}
				perm = clampBotPermission(perm, caller.PermissionMode)
			}
		}
		created, err := bs.CreateBot(protocol.BotCreateRequest{
			Name:           strings.TrimSpace(in.Name),
			Handle:         strings.TrimPrefix(strings.TrimSpace(in.Handle), "@"),
			Purpose:        strings.TrimSpace(in.Purpose),
			TemplateID:     strings.TrimSpace(in.TemplateID),
			Provider:       provider,
			Model:          model,
			PermissionMode: perm,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(created), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "bot_group_create",
		Description: "Create or update a multi-bot group chat with specified member bots, routing mode, optional lead bot, and optional kickoff message to immediately start collaboration",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botGroupCreateInput) (*sdkmcp.CallToolResult, any, error) {
		callerID, _, _ := callerBotMeta()
		members := make([]string, 0, len(in.Members)+1)
		for _, m := range in.Members {
			clean := strings.TrimPrefix(strings.TrimSpace(m), "@")
			if clean != "" {
				members = append(members, clean)
			}
		}
		if in.IncludeSelf && callerID != "" {
			members = append(members, callerID)
		}
		grp, err := bs.UpsertGroup(protocol.BotGroup{
			ID:           strings.TrimSpace(in.GroupID),
			Name:         strings.TrimSpace(in.Name),
			Description:  strings.TrimSpace(in.Description),
			MemberBotIDs: members,
			RoutingMode:  protocol.BotGroupRoutingMode(strings.TrimSpace(in.RoutingMode)),
			LeadBotID:    strings.TrimPrefix(strings.TrimSpace(in.LeadBot), "@"),
			MaxAutoHops:  in.MaxAutoHops,
		})
		if err != nil {
			return nil, nil, err
		}
		out := map[string]any{"group": grp}
		if initMsg := strings.TrimSpace(in.InitialMessage); initMsg != "" {
			senderType := "owner"
			if callerID != "" {
				senderType = "bot"
			}
			sent, sendErr := bs.SendGroupMessage(context.WithoutCancel(ctx), protocol.BotGroupSendRequest{
				GroupID:    grp.ID,
				SenderType: senderType,
				SenderID:   callerID,
				Content:    initMsg,
				Kickoff:    true,
			})
			if sendErr != nil {
				out["kickoffError"] = sendErr.Error()
			} else {
				out["kickoff"] = sent
			}
		}
		return jsonTextResult(out), nil, nil
	})

	addTool(c, g, &sdkmcp.Tool{
		Name:        "bot_message_bot",
		Description: "Send a direct prompt or task to another bot by ID or @handle, optionally waiting for its final reply",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in botMessageBotInput) (*sdkmcp.CallToolResult, any, error) {
		callerID, _, _ := callerBotMeta()
		target := strings.TrimPrefix(strings.TrimSpace(in.BotID), "@")
		if target == "" {
			return nil, nil, errors.New("botId is required")
		}
		res, reply, err := bs.MessageBot(context.WithoutCancel(ctx), callerID, target, in.Prompt, in.NewChat, in.Wait)
		if err != nil {
			return nil, nil, err
		}
		out := map[string]any{
			"bot":     res.Bot,
			"session": res.Session,
		}
		if reply != "" {
			out["reply"] = reply
		}
		return jsonTextResult(out), nil, nil
	})
}
