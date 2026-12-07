//go:build !js

package bots

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm/kaji/packages/daemon/agent"
	"github.com/yldm/kaji/packages/protocol"
)

type groupTurnTracker struct {
	groupID        string
	botID          string
	agentID        string
	triggerMsgID   string
	triggerSender  string
	triggerSnippet string
	itemID         string
	hop            int
	runGen         uint64
	afterSeq       int64
	postedViaMCP   bool
}

func groupTurnKey(groupID, botID string) string {
	return groupID + ":" + botID
}

// BotGroupDir returns the shared on-disk workspace directory for a bot group.
func BotGroupDir(homeDir, groupID string) string {
	return filepath.Join(homeDir, "bots", "groups", groupID)
}

func (s *Service) emitGroupChanged(ev protocol.BotGroupChangedEvent) {
	if s.deps.OnGroupChanged != nil {
		s.deps.OnGroupChanged(ev)
	}
}

func (s *Service) currentGroupRunGen(groupID string) uint64 {
	s.groupMu.Lock()
	defer s.groupMu.Unlock()
	return s.groupRunGen[groupID]
}

func (s *Service) bumpGroupRunGen(groupID string) uint64 {
	s.groupMu.Lock()
	defer s.groupMu.Unlock()
	s.groupRunGen[groupID]++
	gen := s.groupRunGen[groupID]
	for agID, tr := range s.groupTurns {
		if tr.groupID == groupID {
			delete(s.groupTurns, agID)
		}
	}
	for k, tr := range s.pendingGroupTurns {
		if tr.groupID == groupID {
			delete(s.pendingGroupTurns, k)
		}
	}
	return gen
}

func (s *Service) loadGroupMembers(g protocol.BotGroup) []protocol.Bot {
	out := make([]protocol.Bot, 0, len(g.MemberBotIDs))
	for _, mid := range g.MemberBotIDs {
		if b, err := s.GetBot(mid); err == nil {
			out = append(out, b)
		}
	}
	return out
}

func (s *Service) ensureGroupWorkspace(g protocol.BotGroup, members []protocol.Bot) string {
	dir := strings.TrimSpace(g.Dir)
	if dir == "" && strings.TrimSpace(s.deps.HomeDir) != "" && g.ID != "" {
		dir = BotGroupDir(s.deps.HomeDir, g.ID)
	}
	if dir == "" {
		return ""
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	var brief strings.Builder
	fmt.Fprintf(&brief, "# %s (%s)\n\n", g.Name, g.ID)
	if strings.TrimSpace(g.Description) != "" {
		fmt.Fprintf(&brief, "%s\n\n", strings.TrimSpace(g.Description))
	}
	fmt.Fprintf(&brief, "- Routing mode: %s\n", g.EffectiveRoutingMode())
	fmt.Fprintf(&brief, "- Max autonomous bot-to-bot hops: %d\n\n", g.EffectiveMaxAutoHops())
	brief.WriteString("## Members\n")
	for _, m := range members {
		leadTag := ""
		if m.ID == g.LeadBotID {
			leadTag = " (Lead)"
		}
		fmt.Fprintf(&brief, "- %s (@%s)%s — %s\n", m.Name, m.Handle, leadTag, firstNonEmpty(strings.TrimSpace(m.Purpose), "Bot teammate"))
	}
	_ = os.WriteFile(filepath.Join(dir, "GROUP.md"), []byte(brief.String()), 0o644)
	return dir
}

// ListGroups returns all persisted multi-bot groups.
func (s *Service) ListGroups() ([]protocol.BotGroup, error) {
	return s.deps.Store.ListBotGroups()
}

// UpsertGroup creates or updates a multi-bot group, validating distinct member names,
// routing mode, lead bot, and ensuring the shared group workspace directory exists.
func (s *Service) UpsertGroup(g protocol.BotGroup) (protocol.BotGroup, error) {
	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" {
		return protocol.BotGroup{}, errors.New("bot group name is required")
	}
	if len(g.MemberBotIDs) == 0 {
		return protocol.BotGroup{}, errors.New("bot group must include at least one bot")
	}

	var existing *protocol.BotGroup
	if g.ID != "" {
		if prev, ok, err := s.deps.Store.GetBotGroup(g.ID); err == nil && ok {
			existing = &prev
		}
	}

	// Resolve member handles/IDs and enforce distinct bot names so @mentions stay unambiguous.
	seenIDs := make(map[string]bool)
	seenNames := make(map[string]bool)
	resolved := make([]string, 0, len(g.MemberBotIDs))
	members := make([]protocol.Bot, 0, len(g.MemberBotIDs))
	for _, ref := range g.MemberBotIDs {
		b, err := s.GetBot(ref)
		if err != nil {
			return protocol.BotGroup{}, err
		}
		if seenIDs[b.ID] {
			continue
		}
		nameKey := strings.ToLower(strings.TrimSpace(b.Name))
		if seenNames[nameKey] {
			return protocol.BotGroup{}, fmt.Errorf("bot group members must have distinct names (duplicate %q)", b.Name)
		}
		seenIDs[b.ID] = true
		seenNames[nameKey] = true
		resolved = append(resolved, b.ID)
		members = append(members, b)
	}
	g.MemberBotIDs = resolved
	if g.ID == "" {
		g.ID = "grp-" + uuid.NewString()[:8]
	}

	// Normalize routing mode and lead bot.
	g.RoutingMode = g.EffectiveRoutingMode()
	if strings.TrimSpace(g.LeadBotID) != "" {
		if lb, err := s.GetBot(g.LeadBotID); err == nil && seenIDs[lb.ID] {
			g.LeadBotID = lb.ID
		} else {
			g.LeadBotID = ""
		}
	}
	if g.MaxAutoHops < 0 {
		g.MaxAutoHops = 0
	} else if g.MaxAutoHops > 10 {
		g.MaxAutoHops = 10
	}

	// Preserve persistent fields from existing group and prune removed member agents.
	if existing != nil {
		if g.CreatedAt.IsZero() {
			g.CreatedAt = existing.CreatedAt
		}
		if g.Dir == "" {
			g.Dir = existing.Dir
		}
		if g.MemberAgents == nil && len(existing.MemberAgents) > 0 {
			g.MemberAgents = make(map[string]string, len(existing.MemberAgents))
			for bid, agID := range existing.MemberAgents {
				if seenIDs[bid] {
					g.MemberAgents[bid] = agID
				} else if s.deps.Agents != nil && agID != "" {
					_ = s.deps.Agents.Abort(agID)
					_, _ = s.deps.Agents.Archive(agID, true)
				}
			}
		}
	}
	if dir := s.ensureGroupWorkspace(g, members); dir != "" {
		g.Dir = dir
	}

	saved, err := s.deps.Store.SaveBotGroup(g)
	if err != nil {
		return protocol.BotGroup{}, err
	}
	s.emitGroupChanged(protocol.BotGroupChangedEvent{GroupID: saved.ID, Group: &saved})
	return saved, nil
}

// DeleteGroup stops and archives member group agents, deletes the group and its transcript.
func (s *Service) DeleteGroup(id string) error {
	s.bumpGroupRunGen(id)
	if g, ok, err := s.deps.Store.GetBotGroup(id); err == nil && ok && s.deps.Agents != nil {
		for _, agID := range g.MemberAgents {
			if agID != "" {
				_ = s.deps.Agents.Abort(agID)
				_, _ = s.deps.Agents.Archive(agID, true)
			}
		}
	}
	if err := s.deps.Store.DeleteBotGroup(id); err != nil {
		return err
	}
	s.emitGroupChanged(protocol.BotGroupChangedEvent{GroupID: id, Deleted: true})
	return nil
}

// StopGroup aborts all currently running bot agents in this group and cancels any pending handoff chain.
func (s *Service) StopGroup(groupID string) (int, error) {
	g, ok, err := s.deps.Store.GetBotGroup(groupID)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, fmt.Errorf("bot group %q not found", groupID)
	}
	s.bumpGroupRunGen(g.ID)
	stopped := 0
	if s.deps.Agents != nil {
		for _, agID := range g.MemberAgents {
			if agID == "" {
				continue
			}
			if ag, exists := s.deps.Agents.Get(agID); exists &&
				(ag.Status == protocol.AgentStatusRunning || ag.Status == protocol.AgentStatusInitializing || len(ag.PendingPermissions) > 0) {
				if err := s.deps.Agents.Abort(agID); err == nil {
					stopped++
				}
			}
		}
	}
	return stopped, nil
}

// ClearGroupMessages resets the group transcript and rotates member group agents for a fresh conversation.
func (s *Service) ClearGroupMessages(groupID string) (protocol.BotGroup, error) {
	g, ok, err := s.deps.Store.GetBotGroup(groupID)
	if err != nil {
		return protocol.BotGroup{}, err
	}
	if !ok {
		return protocol.BotGroup{}, fmt.Errorf("bot group %q not found", groupID)
	}
	s.bumpGroupRunGen(g.ID)
	if s.deps.Agents != nil {
		for _, agID := range g.MemberAgents {
			if agID != "" {
				_ = s.deps.Agents.Abort(agID)
				_, _ = s.deps.Agents.Archive(agID, true)
			}
		}
	}
	if err := s.deps.Store.ClearBotGroupMessages(g.ID); err != nil {
		return protocol.BotGroup{}, err
	}
	g.MemberAgents = nil
	saved, err := s.deps.Store.SaveBotGroup(g)
	if err != nil {
		return protocol.BotGroup{}, err
	}
	s.emitGroupChanged(protocol.BotGroupChangedEvent{GroupID: saved.ID, Cleared: true, Group: &saved})
	return saved, nil
}

// ContinueWithBot hands off recent group chat context into a 1-on-1 Home Chat with one member bot.
func (s *Service) ContinueWithBot(ctx context.Context, req protocol.BotGroupContinueRequest) (protocol.BotGroupContinueResponse, error) {
	g, ok, err := s.deps.Store.GetBotGroup(req.GroupID)
	if err != nil {
		return protocol.BotGroupContinueResponse{}, err
	}
	if !ok {
		return protocol.BotGroupContinueResponse{}, fmt.Errorf("bot group %q not found", req.GroupID)
	}
	b, err := s.GetBot(req.BotID)
	if err != nil {
		return protocol.BotGroupContinueResponse{}, err
	}
	recent, _ := s.deps.Store.ListBotGroupMessages(g.ID, 16)
	var pb strings.Builder
	fmt.Fprintf(&pb, "Continuing privately from bot group %q (group_id=%s).\n", g.Name, g.ID)
	if len(recent) > 0 {
		pb.WriteString("\nRecent group transcript:\n")
		for _, rm := range recent {
			summary := protocol.PreviewText(protocol.PlainMarkdown(rm.Content))
			if summary == "" {
				summary = strings.TrimSpace(rm.Content)
			}
			fmt.Fprintf(&pb, "- %s: %s\n", rm.SenderName, summary)
		}
	}
	if extra := strings.TrimSpace(req.Prompt); extra != "" {
		fmt.Fprintf(&pb, "\nOwner follow-up:\n%s\n", extra)
	} else {
		pb.WriteString("\nSummarize where we left off and ask how I would like to proceed privately.\n")
	}
	chatRes, err := s.Chat(ctx, protocol.BotChatRequest{
		BotID:  b.ID,
		Prompt: strings.TrimSpace(pb.String()),
		Source: "group_handoff:" + g.ID,
	})
	if err != nil {
		return protocol.BotGroupContinueResponse{}, err
	}
	return protocol.BotGroupContinueResponse{Bot: chatRes.Bot, Agent: chatRes.Agent}, nil
}

func (s *Service) ListGroupMessages(groupID string, limit int) ([]protocol.BotGroupMessage, error) {
	return s.deps.Store.ListBotGroupMessages(groupID, limit)
}

// SendGroupMessage posts a message to a bot group, applies routing (@mentions, @all, ReplyToID,
// or group routing mode), wakes targeted bots in isolated group sessions, and supports autonomous
// bot-to-bot handoffs up to MaxAutoHops.
func (s *Service) SendGroupMessage(ctx context.Context, req protocol.BotGroupSendRequest) (protocol.BotGroupSendResponse, error) {
	g, ok, err := s.deps.Store.GetBotGroup(req.GroupID)
	if err != nil {
		return protocol.BotGroupSendResponse{}, err
	}
	if !ok {
		return protocol.BotGroupSendResponse{}, fmt.Errorf("bot group %q not found", req.GroupID)
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		return protocol.BotGroupSendResponse{}, errors.New("message content is required")
	}

	senderType := strings.TrimSpace(req.SenderType)
	if senderType == "" {
		senderType = "owner"
	}
	senderName := "Owner"
	senderHandle := ""
	senderProvider := ""
	senderModel := ""
	agentID := ""
	hop := req.Hop
	replyToID := strings.TrimSpace(req.ReplyToID)

	if senderType == "bot" && req.SenderID != "" {
		if sb, err := s.GetBot(req.SenderID); err == nil {
			senderName = sb.Name
			senderHandle = sb.Handle
			senderProvider = sb.Provider
			senderModel = sb.Model
			req.SenderID = sb.ID
		}
		// Deduplicate MCP bot_post_group_message against the turn-settled auto-capture watcher.
		s.groupMu.Lock()
		matched := false
		for _, tr := range s.groupTurns {
			if tr.groupID == g.ID && tr.botID == req.SenderID {
				tr.postedViaMCP = true
				if hop == 0 {
					hop = tr.hop
				}
				if replyToID == "" {
					replyToID = tr.triggerMsgID
				}
				agentID = tr.agentID
				matched = true
				break
			}
		}
		if !matched {
			if tr := s.pendingGroupTurns[groupTurnKey(g.ID, req.SenderID)]; tr != nil {
				tr.postedViaMCP = true
				if hop == 0 {
					hop = tr.hop
				}
				if replyToID == "" {
					replyToID = tr.triggerMsgID
				}
			}
		}
		s.groupMu.Unlock()
	}

	var replyToMsg *protocol.BotGroupMessage
	replyToSender := ""
	replyToSnippet := ""
	if replyToID != "" {
		if ref, found, err := s.deps.Store.GetBotGroupMessage(replyToID); err == nil && found && ref.GroupID == g.ID {
			replyToMsg = &ref
			replyToSender = ref.SenderName
			replyToSnippet = protocol.PreviewText(protocol.PlainMarkdown(ref.Content))
		}
	}

	members := s.loadGroupMembers(g)
	mentions := protocol.MatchGroupMemberMentions(content, members)
	if len(mentions) == 0 {
		mentions = protocol.ExtractBotMentions(content)
	}

	msg, err := s.deps.Store.AppendBotGroupMessage(protocol.BotGroupMessage{
		ID:             "gmsg-" + uuid.NewString()[:8],
		GroupID:        g.ID,
		SenderType:     senderType,
		SenderID:       req.SenderID,
		SenderHandle:   senderHandle,
		SenderName:     senderName,
		Provider:       senderProvider,
		Model:          senderModel,
		Content:        content,
		Mentions:       mentions,
		AgentID:        agentID,
		ItemID:         req.ItemID,
		ReplyToID:      replyToID,
		ReplyToSender:  replyToSender,
		ReplyToSnippet: replyToSnippet,
		Hop:            hop,
		CreatedAt:      time.Now().UTC(),
	})
	if err != nil {
		return protocol.BotGroupSendResponse{}, err
	}
	if s.deps.OnGroupMessage != nil {
		s.deps.OnGroupMessage(msg)
	}

	targets := resolveGroupTargets(g, members, content, replyToMsg, senderType, req.SenderID, hop)
	nextHop := hop + 1
	if senderType == "owner" {
		nextHop = 1
	}

	woken, agentIDs := s.wakeGroupBots(ctx, g, members, msg, targets, nextHop)
	return protocol.BotGroupSendResponse{
		Message:   msg,
		WokenBots: woken,
		AgentIDs:  agentIDs,
	}, nil
}

// resolveGroupTargets determines which active member bots should wake for a posted group message.
func resolveGroupTargets(
	g protocol.BotGroup,
	members []protocol.Bot,
	content string,
	replyToMsg *protocol.BotGroupMessage,
	senderType string,
	senderID string,
	hop int,
) []protocol.Bot {
	active := make([]protocol.Bot, 0, len(members))
	activeByHandle := make(map[string]protocol.Bot, len(members))
	activeByID := make(map[string]protocol.Bot, len(members))
	for _, m := range members {
		if m.Paused {
			continue
		}
		active = append(active, m)
		activeByHandle[m.Handle] = m
		activeByID[m.ID] = m
	}
	if len(active) == 0 {
		return nil
	}

	matchedHandles := protocol.MatchGroupMemberMentions(content, active)

	// Bot-originated messages only trigger explicit @mentioned teammates (excluding self) within MaxAutoHops.
	if senderType == "bot" {
		maxHops := g.EffectiveMaxAutoHops()
		if maxHops <= 0 || hop >= maxHops {
			return nil
		}
		var out []protocol.Bot
		for _, h := range matchedHandles {
			mb, ok := activeByHandle[h]
			if !ok || mb.ID == senderID {
				continue
			}
			out = append(out, mb)
		}
		return out
	}

	// Owner-originated messages:
	// 1. @all / @everyone / @所有人 wakes every active member.
	if protocol.HasBroadcastMention(content) {
		return active
	}
	// 2. Explicit @handle / @DisplayName mentions wake those specific active members.
	if len(matchedHandles) > 0 {
		out := make([]protocol.Bot, 0, len(matchedHandles))
		for _, h := range matchedHandles {
			if mb, ok := activeByHandle[h]; ok {
				out = append(out, mb)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	// 3. Direct reply to a bot's message wakes that bot.
	if replyToMsg != nil && replyToMsg.SenderType == "bot" && replyToMsg.SenderID != "" {
		if mb, ok := activeByID[replyToMsg.SenderID]; ok {
			return []protocol.Bot{mb}
		}
	}

	// 4. Plain message without @mention follows the group's routing mode.
	switch g.EffectiveRoutingMode() {
	case protocol.BotGroupRoutingMentionOnly:
		return nil
	case protocol.BotGroupRoutingAll:
		return active
	case protocol.BotGroupRoutingLead:
		fallthrough
	default:
		if g.LeadBotID != "" {
			if lead, ok := activeByID[g.LeadBotID]; ok {
				return []protocol.Bot{lead}
			}
		}
		if len(active) == 1 {
			return active
		}
		if best, ok := pickBestFitMember(content, active); ok {
			return []protocol.Bot{best}
		}
		return []protocol.Bot{active[0]}
	}
}

func pickBestFitMember(content string, active []protocol.Bot) (protocol.Bot, bool) {
	lower := strings.ToLower(content)
	bestIdx := -1
	bestScore := 0
	tied := false
	for i, m := range active {
		score := 0
		if h := strings.ToLower(m.Handle); len(h) >= 3 && strings.Contains(lower, h) {
			score += 4
		}
		if name := strings.ToLower(strings.TrimSpace(m.Name)); len(name) >= 2 && strings.Contains(lower, name) {
			score += 4
		}
		for _, tok := range strings.FieldsFunc(strings.ToLower(m.Purpose), func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127)
		}) {
			if len(tok) < 3 {
				continue
			}
			if strings.Contains(lower, tok) {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			bestIdx = i
			tied = false
		} else if score > 0 && score == bestScore {
			tied = true
		}
	}
	if bestIdx >= 0 && bestScore > 0 && !tied {
		return active[bestIdx], true
	}
	return protocol.Bot{}, false
}

func (s *Service) wakeGroupBots(
	ctx context.Context,
	g protocol.BotGroup,
	members []protocol.Bot,
	trigger protocol.BotGroupMessage,
	targets []protocol.Bot,
	hop int,
) ([]string, []string) {
	if len(targets) == 0 {
		return nil, nil
	}
	woken := make([]string, 0, len(targets))
	for _, mb := range targets {
		woken = append(woken, mb.Handle)
	}
	if s.deps.Agents == nil || !s.botsEnabled() {
		return woken, nil
	}

	recent, _ := s.deps.Store.ListBotGroupMessages(g.ID, 20)
	runGen := s.currentGroupRunGen(g.ID)
	maxHops := g.EffectiveMaxAutoHops()
	triggerSnippet := protocol.PreviewText(protocol.PlainMarkdown(trigger.Content))

	var agentIDs []string
	groupDirty := false
	if g.MemberAgents == nil {
		g.MemberAgents = make(map[string]string)
	}
	if g.Dir == "" {
		if dir := s.ensureGroupWorkspace(g, members); dir != "" {
			g.Dir = dir
			groupDirty = true
		}
	}

	for _, mb := range targets {
		ag, changed, err := s.dispatchGroupMemberTurn(ctx, &g, members, mb, recent, trigger, triggerSnippet, hop, maxHops, runGen)
		if err != nil {
			continue
		}
		agentIDs = append(agentIDs, ag.ID)
		if changed {
			groupDirty = true
		}
	}

	if groupDirty {
		if saved, err := s.deps.Store.SaveBotGroup(g); err == nil {
			s.emitGroupChanged(protocol.BotGroupChangedEvent{GroupID: saved.ID, Group: &saved})
		}
	}
	return woken, agentIDs
}

func (s *Service) dispatchGroupMemberTurn(
	_ context.Context,
	g *protocol.BotGroup,
	members []protocol.Bot,
	mb protocol.Bot,
	recent []protocol.BotGroupMessage,
	trigger protocol.BotGroupMessage,
	triggerSnippet string,
	hop int,
	maxHops int,
	runGen uint64,
) (protocol.AgentSnapshot, bool, error) {
	snap, err := ReadMemorySnapshot(mb.ID, mb.Dir)
	if err != nil {
		return protocol.AgentSnapshot{}, false, err
	}
	sysPrompt := BuildBotSystemPrompt(mb, snap) + "\n\n" + BuildBotGroupSystemPrompt(*g, mb, members)
	turnPrompt := BuildBotGroupTurnPrompt(*g, mb, recent, trigger, hop, maxHops)
	wantMode := mapBotPermToAgentMode(mb.PermissionMode)

	tracker := &groupTurnTracker{
		groupID:        g.ID,
		botID:          mb.ID,
		triggerMsgID:   trigger.ID,
		triggerSender:  trigger.SenderName,
		triggerSnippet: triggerSnippet,
		itemID:         trigger.ItemID,
		hop:            hop,
		runGen:         runGen,
	}

	// Reuse the bot's dedicated group-scoped agent session if compatible and unarchived.
	if existingID := g.MemberAgents[mb.ID]; existingID != "" {
		if existing, ok := s.deps.Agents.Get(existingID); ok && !existing.Archived &&
			existing.Provider == mb.Provider &&
			existing.Model == mb.Model &&
			existing.Mode == wantMode {
			tracker.agentID = existing.ID
			tracker.afterSeq = s.latestAgentSeq(existing.ID)
			s.groupMu.Lock()
			s.groupTurns[existing.ID] = tracker
			s.groupMu.Unlock()

			sent, sendErr := s.deps.Agents.SendMessage(protocol.SendAgentMessageRequest{
				AgentID:            existing.ID,
				Text:               turnPrompt,
				ActiveTurnBehavior: "queue",
			})
			if sendErr == nil {
				return sent, false, nil
			}
			s.groupMu.Lock()
			if s.groupTurns[existing.ID] == tracker {
				delete(s.groupTurns, existing.ID)
			}
			s.groupMu.Unlock()
		}
	}

	// Register pending tracker BEFORE Create so ultra-fast turns (e.g. Demo Agent) never race OnTurnSettled.
	pKey := groupTurnKey(g.ID, mb.ID)
	s.groupMu.Lock()
	s.pendingGroupTurns[pKey] = tracker
	s.groupMu.Unlock()

	cwd := firstNonEmpty(g.Dir, mb.Dir)
	labels := map[string]string{
		"kaji.bot_id":       mb.ID,
		"kaji.bot_handle":   mb.Handle,
		"kaji.bot_role":     "group",
		"kaji.bot_group_id": g.ID,
	}
	if trigger.ItemID != "" {
		labels["kaji.bot_item_id"] = trigger.ItemID
	}

	created, createErr := s.deps.Agents.Create(protocol.CreateAgentRequest{
		Cwd: cwd,
		Config: protocol.AgentConfig{
			Provider:        mb.Provider,
			Model:           mb.Model,
			Mode:            wantMode,
			Title:           fmt.Sprintf("[%s] %s (@%s)", g.Name, mb.Name, mb.Handle),
			TitleSource:     protocol.TitleSourceUser,
			SystemPrompt:    sysPrompt,
			InjectKajiTools: true,
			Labels:          labels,
		},
		Prompt: turnPrompt,
	})
	if createErr != nil {
		s.groupMu.Lock()
		if s.pendingGroupTurns[pKey] == tracker {
			delete(s.pendingGroupTurns, pKey)
		}
		s.groupMu.Unlock()
		return protocol.AgentSnapshot{}, false, createErr
	}

	s.groupMu.Lock()
	if s.pendingGroupTurns[pKey] == tracker {
		delete(s.pendingGroupTurns, pKey)
		tracker.agentID = created.ID
		s.groupTurns[created.ID] = tracker
	}
	s.groupMu.Unlock()

	g.MemberAgents[mb.ID] = created.ID
	return created, true, nil
}

func (s *Service) latestAgentSeq(agentID string) int64 {
	if s.deps.Agents == nil || agentID == "" {
		return 0
	}
	res, err := s.deps.Agents.FetchTimeline(protocol.FetchTimelineRequest{
		AgentID: agentID,
		Limit:   1,
	})
	if err != nil || len(res.Rows) == 0 {
		return 0
	}
	return res.Rows[len(res.Rows)-1].Sequence
}

func (s *Service) extractGroupReplyAfter(agentID string, afterSeq int64) (string, int64) {
	if s.deps.Agents == nil || agentID == "" {
		return "", afterSeq
	}
	res, err := s.deps.Agents.FetchTimeline(protocol.FetchTimelineRequest{
		AgentID: agentID,
		Limit:   200,
	})
	if err != nil || len(res.Rows) == 0 {
		return "", afterSeq
	}
	maxSeq := afterSeq
	end := -1
	for i := len(res.Rows) - 1; i >= 0; i-- {
		r := res.Rows[i]
		if r.Sequence > maxSeq {
			maxSeq = r.Sequence
		}
		if r.Sequence <= afterSeq {
			continue
		}
		if r.Item.Type == protocol.TimelineAssistantMessage && end < 0 {
			end = i
		}
	}
	if end < 0 {
		return "", maxSeq
	}
	start := end
	for start > 0 && res.Rows[start-1].Sequence > afterSeq && res.Rows[start-1].Item.Type == protocol.TimelineAssistantMessage {
		start--
	}
	var b strings.Builder
	for _, r := range res.Rows[start : end+1] {
		b.WriteString(r.Item.Text)
	}
	return strings.TrimSpace(b.String()), maxSeq
}

func (s *Service) handleGroupTurnSettled(ev agent.TurnSettled) {
	if ev.Agent.Labels["kaji.bot_role"] != "group" {
		return
	}
	groupID := ev.Agent.Labels["kaji.bot_group_id"]
	botID := ev.Agent.Labels["kaji.bot_id"]
	if groupID == "" || botID == "" {
		return
	}

	s.groupMu.Lock()
	tr := s.groupTurns[ev.Agent.ID]
	if tr != nil {
		if !ev.Continues {
			delete(s.groupTurns, ev.Agent.ID)
		}
	} else if pending := s.pendingGroupTurns[groupTurnKey(groupID, botID)]; pending != nil {
		tr = pending
		if !ev.Continues {
			delete(s.pendingGroupTurns, groupTurnKey(groupID, botID))
		}
	}
	var snap groupTurnTracker
	hasTracker := tr != nil
	if hasTracker {
		snap = *tr
		snap.agentID = ev.Agent.ID
		if ev.Continues {
			tr.postedViaMCP = false
		}
	}
	s.groupMu.Unlock()

	if !hasTracker || ev.Canceled || snap.postedViaMCP {
		return
	}

	// Capture assistant reply asynchronously so we never block agent.Manager callbacks.
	go s.finalizeGroupTurn(ev, snap)
}

func (s *Service) finalizeGroupTurn(ev agent.TurnSettled, tr groupTurnTracker) {
	select {
	case <-s.stopCh:
		return
	default:
	}
	if s.currentGroupRunGen(tr.groupID) != tr.runGen {
		return
	}

	replyText, maxSeq := s.extractGroupReplyAfter(tr.agentID, tr.afterSeq)
	if replyText == "" {
		return
	}

	// Advance afterSeq if a queued follow-up turn is continuing on the same tracker.
	s.groupMu.Lock()
	if cur := s.groupTurns[tr.agentID]; cur != nil && cur.groupID == tr.groupID && cur.runGen == tr.runGen {
		cur.afterSeq = maxSeq
	}
	s.groupMu.Unlock()

	g, ok, err := s.deps.Store.GetBotGroup(tr.groupID)
	if err != nil || !ok {
		return
	}
	if !slices.Contains(g.MemberBotIDs, tr.botID) {
		return
	}
	mb, err := s.GetBot(tr.botID)
	if err != nil {
		return
	}

	members := s.loadGroupMembers(g)
	mentions := protocol.MatchGroupMemberMentions(replyText, members)
	msg, err := s.deps.Store.AppendBotGroupMessage(protocol.BotGroupMessage{
		ID:             "gmsg-" + uuid.NewString()[:8],
		GroupID:        g.ID,
		SenderType:     "bot",
		SenderID:       mb.ID,
		SenderHandle:   mb.Handle,
		SenderName:     mb.Name,
		Provider:       mb.Provider,
		Model:          mb.Model,
		Content:        replyText,
		Mentions:       mentions,
		AgentID:        tr.agentID,
		ItemID:         tr.itemID,
		ReplyToID:      tr.triggerMsgID,
		ReplyToSender:  tr.triggerSender,
		ReplyToSnippet: tr.triggerSnippet,
		Hop:            tr.hop,
		CreatedAt:      time.Now().UTC(),
	})
	if err != nil {
		return
	}
	if s.deps.OnGroupMessage != nil {
		s.deps.OnGroupMessage(msg)
	}

	// Check again if the user stopped the group while we were persisting.
	if s.currentGroupRunGen(tr.groupID) != tr.runGen {
		return
	}

	// Autonomous Bot-to-Bot @mention handoff (bounded by EffectiveMaxAutoHops).
	handoffTargets := resolveGroupTargets(g, members, replyText, nil, "bot", mb.ID, tr.hop)
	if len(handoffTargets) == 0 {
		return
	}
	s.wakeGroupBots(context.Background(), g, members, msg, handoffTargets, tr.hop+1)
}
