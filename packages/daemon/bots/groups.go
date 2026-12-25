//go:build !js

package bots

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	groupMetaFileName   = "GROUP.md"
	groupMemoryFileName = "SHARED_MEMORY.md"
)

type groupTurnTracker struct {
	groupID        string
	botID          string
	sessionID      string
	triggerMsgID   string
	triggerSender  string
	triggerSnippet string
	itemID         string
	hop            int
	runGen         uint64
	afterSeq       int64
	allowPass      bool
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
	invalidateGroupMemoryCache(dir)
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

	// Preserve persistent fields from existing group and prune removed member sessions.
	if existing != nil {
		if g.CreatedAt.IsZero() {
			g.CreatedAt = existing.CreatedAt
		}
		if g.Dir == "" {
			g.Dir = existing.Dir
		}
		if g.MemberSessions == nil && len(existing.MemberSessions) > 0 {
			g.MemberSessions = make(map[string]string, len(existing.MemberSessions))
			for bid, agID := range existing.MemberSessions {
				if seenIDs[bid] {
					g.MemberSessions[bid] = agID
				} else if s.deps.Sessions != nil && agID != "" {
					_ = s.deps.Sessions.Abort(agID)
					_, _ = s.deps.Sessions.Archive(agID, true)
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

// DeleteGroup stops and archives member group sessions, deletes the group and its transcript.
func (s *Service) DeleteGroup(id string) error {
	g, ok, err := s.deps.Store.GetBotGroup(id)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("bot group %q not found", id)
	}
	s.bumpGroupRunGen(id)
	if s.deps.Sessions != nil {
		for _, agID := range g.MemberSessions {
			if agID != "" {
				_ = s.deps.Sessions.Abort(agID)
				_, _ = s.deps.Sessions.Archive(agID, true)
			}
		}
	}
	if err := s.deps.Store.DeleteBotGroup(id); err != nil {
		return err
	}
	s.emitGroupChanged(protocol.BotGroupChangedEvent{GroupID: id, Deleted: true})
	return nil
}

// StopGroup aborts all currently running bot sessions in this group and cancels any pending handoff chain.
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
	if s.deps.Sessions != nil {
		for _, agID := range g.MemberSessions {
			if agID == "" {
				continue
			}
			if ag, exists := s.deps.Sessions.Get(agID); exists &&
				(ag.Status == protocol.SessionStatusRunning || ag.Status == protocol.SessionStatusInitializing || len(ag.PendingPermissions) > 0) {
				if err := s.deps.Sessions.Abort(agID); err == nil {
					stopped++
				}
			}
		}
	}
	if stopped > 0 {
		s.appendGroupSystemNotice(g.ID, "Stopped active group replies.", false)
	}
	return stopped, nil
}

func (s *Service) appendGroupSystemNotice(groupID, content string, isError bool) {
	msg, err := s.deps.Store.AppendBotGroupMessage(protocol.BotGroupMessage{
		ID:         "gmsg-" + uuid.NewString()[:8],
		GroupID:    groupID,
		SenderType: "system",
		SenderName: "System",
		Content:    strings.TrimSpace(content),
		IsError:    isError,
		CreatedAt:  time.Now().UTC(),
	})
	if err == nil && s.deps.OnGroupMessage != nil {
		s.deps.OnGroupMessage(msg)
	}
}

// groupFileName returns the name of the file in dir that a request means by raw: the file of exactly that name, else the trimmed name, which gets .md when it has no extension.
func groupFileName(dir, raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", errors.New("file name is required")
	}
	if strings.Contains(name, "/") || strings.Contains(name, `\`) || strings.Contains(name, "..") || strings.HasPrefix(name, ".") {
		return "", errors.New("file name must not contain path separators or start with '.'")
	}
	exists := func(name string) bool {
		fi, err := os.Lstat(filepath.Join(dir, name))
		return err == nil && !fi.IsDir()
	}
	if exists(raw) {
		name = raw
	} else if !strings.Contains(name, ".") && !exists(name) {
		name += ".md"
	}
	if strings.EqualFold(name, groupMetaFileName) || strings.EqualFold(name, groupMemoryFileName) {
		return "", fmt.Errorf("%q is reserved for group metadata/memory", name)
	}
	// On a disk that ignores case or how accented letters are composed, this name would reach a file of another spelling.
	if exists(name) {
		file, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			return "", err
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return "", err
		}
		other := ""
		for _, e := range entries {
			if e.Name() == name {
				return name, nil
			}
			if info, err := e.Info(); err == nil && os.SameFile(info, file) {
				other = e.Name()
			}
		}
		if other != "" && !strings.EqualFold(other, name) {
			// Both spellings look the same on a screen.
			return "", fmt.Errorf("the group already has this file as %q, composed of other characters (%+q): use that name", other, other)
		}
		if other != "" {
			return "", fmt.Errorf("the group already has this file as %q: use that name", other)
		}
	}
	return name, nil
}

type cachedGroupMemory struct {
	dir    fileFingerprint
	shared fileFingerprint
	files  []fileFingerprint
	snap   protocol.BotGroupMemorySnapshot
}

func (c *cachedGroupMemory) valid() bool {
	if !c.dir.valid() || !c.shared.valid() {
		return false
	}
	for i := range c.files {
		if !c.files[i].valid() {
			return false
		}
	}
	return true
}

const maxGroupMemCacheEntries = 256

var (
	groupMemCacheMu sync.RWMutex
	groupMemCache   = make(map[string]*cachedGroupMemory)
)

func invalidateGroupMemoryCache(dir string) {
	if dir == "" {
		return
	}
	groupMemCacheMu.Lock()
	delete(groupMemCache, dir)
	groupMemCacheMu.Unlock()
}

func cloneGroupMemorySnapshot(snap protocol.BotGroupMemorySnapshot, groupID string) protocol.BotGroupMemorySnapshot {
	snap.GroupID = groupID
	if len(snap.Files) > 0 {
		snap.Files = slices.Clone(snap.Files)
	}
	return snap
}

func readGroupMemorySnapshot(g protocol.BotGroup) protocol.BotGroupMemorySnapshot {
	snap := protocol.BotGroupMemorySnapshot{
		GroupID: g.ID,
		Dir:     g.Dir,
	}
	dir := strings.TrimSpace(g.Dir)
	if dir == "" {
		return snap
	}
	groupMemCacheMu.RLock()
	cached := groupMemCache[dir]
	groupMemCacheMu.RUnlock()
	if cached != nil && cached.valid() {
		return cloneGroupMemorySnapshot(cached.snap, g.ID)
	}

	sharedPath := filepath.Join(dir, groupMemoryFileName)
	entry := &cachedGroupMemory{
		dir:    statFingerprint(dir),
		shared: statFingerprint(sharedPath),
	}
	if entry.shared.exists {
		if raw, err := os.ReadFile(sharedPath); err == nil {
			snap.SharedMemory = string(raw)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return snap
	}
	var files []protocol.BotGroupFile
	for _, de := range entries {
		if de.IsDir() || strings.HasPrefix(de.Name(), ".") {
			continue
		}
		if strings.EqualFold(de.Name(), groupMetaFileName) || strings.EqualFold(de.Name(), groupMemoryFileName) {
			continue
		}
		full := filepath.Join(dir, de.Name())
		fp := statFingerprint(full)
		if !fp.exists {
			continue
		}
		entry.files = append(entry.files, fp)
		content := ""
		if fp.fileSize() <= 32*1024 {
			if raw, rErr := os.ReadFile(full); rErr == nil {
				content = string(raw)
			}
		}
		files = append(files, protocol.BotGroupFile{
			Name:      de.Name(),
			RelPath:   de.Name(),
			Content:   content,
			SizeBytes: fp.fileSize(),
			UpdatedAt: fp.modTimeUTC(),
		})
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].UpdatedAt.After(files[j].UpdatedAt)
	})
	snap.Files = files

	cachedSnap := snap
	cachedSnap.GroupID = ""
	entry.snap = cachedSnap
	groupMemCacheMu.Lock()
	if len(groupMemCache) >= maxGroupMemCacheEntries {
		clear(groupMemCache)
	}
	groupMemCache[dir] = entry
	groupMemCacheMu.Unlock()
	return cloneGroupMemorySnapshot(snap, g.ID)
}

// GetGroupMemory returns the group's shared SHARED_MEMORY.md and shared workspace files.
func (s *Service) GetGroupMemory(groupID string) (protocol.BotGroupMemorySnapshot, error) {
	g, ok, err := s.deps.Store.GetBotGroup(groupID)
	if err != nil {
		return protocol.BotGroupMemorySnapshot{}, err
	}
	if !ok {
		return protocol.BotGroupMemorySnapshot{}, fmt.Errorf("bot group %q not found", groupID)
	}
	if g.Dir == "" {
		members := s.loadGroupMembers(g)
		if dir := s.ensureGroupWorkspace(g, members); dir != "" {
			g.Dir = dir
			g, _ = s.deps.Store.SaveBotGroup(g)
		}
	}
	return readGroupMemorySnapshot(g), nil
}

// SetGroupMemory updates a group's persistent SHARED_MEMORY.md after redacting secret material.
func (s *Service) SetGroupMemory(req protocol.BotGroupMemoryUpdateRequest) (protocol.BotGroupMemorySnapshot, error) {
	g, ok, err := s.deps.Store.GetBotGroup(req.GroupID)
	if err != nil {
		return protocol.BotGroupMemorySnapshot{}, err
	}
	if !ok {
		return protocol.BotGroupMemorySnapshot{}, fmt.Errorf("bot group %q not found", req.GroupID)
	}
	if _, redacted := RedactSecretLines(req.Content); redacted > 0 {
		return protocol.BotGroupMemorySnapshot{}, errors.New("refused to save shared group memory containing secret or credential material")
	}
	if g.Dir == "" {
		members := s.loadGroupMembers(g)
		if dir := s.ensureGroupWorkspace(g, members); dir != "" {
			g.Dir = dir
			g, _ = s.deps.Store.SaveBotGroup(g)
		}
	}
	if g.Dir == "" {
		return protocol.BotGroupMemorySnapshot{}, errors.New("group workspace directory is unavailable")
	}
	if err := os.MkdirAll(g.Dir, 0o755); err != nil {
		return protocol.BotGroupMemorySnapshot{}, err
	}
	path := filepath.Join(g.Dir, groupMemoryFileName)
	content := req.Content
	if strings.EqualFold(strings.TrimSpace(req.Mode), "append") {
		trimmed := strings.TrimSpace(content)
		if existingRaw, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(existingRaw)) != "" {
			existing := strings.TrimRight(string(existingRaw), "\n")
			if trimmed != "" && !strings.Contains(existing, trimmed) {
				entry := trimmed
				if !strings.HasPrefix(entry, "- ") && !strings.HasPrefix(entry, "* ") && !strings.HasPrefix(entry, "#") {
					entry = "- " + entry
				}
				content = existing + "\n" + entry + "\n"
			} else {
				content = existing + "\n"
			}
		} else if trimmed != "" {
			if !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, "- ") {
				content = "# Shared Group Memory\n\n- " + trimmed + "\n"
			}
		}
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return protocol.BotGroupMemorySnapshot{}, err
	}
	invalidateGroupMemoryCache(g.Dir)
	s.emitGroupChanged(protocol.BotGroupChangedEvent{GroupID: g.ID, Group: &g})
	return readGroupMemorySnapshot(g), nil
}

// WriteGroupFile writes a shared note or file into a bot group's shared workspace directory.
func (s *Service) WriteGroupFile(req protocol.BotGroupFileWriteRequest) (protocol.BotGroupMemorySnapshot, error) {
	g, ok, err := s.deps.Store.GetBotGroup(req.GroupID)
	if err != nil {
		return protocol.BotGroupMemorySnapshot{}, err
	}
	if !ok {
		return protocol.BotGroupMemorySnapshot{}, fmt.Errorf("bot group %q not found", req.GroupID)
	}
	if g.Dir == "" {
		members := s.loadGroupMembers(g)
		if dir := s.ensureGroupWorkspace(g, members); dir != "" {
			g.Dir = dir
			g, _ = s.deps.Store.SaveBotGroup(g)
		}
	}
	if g.Dir == "" {
		return protocol.BotGroupMemorySnapshot{}, errors.New("group workspace directory is unavailable")
	}
	name, err := groupFileName(g.Dir, req.Name)
	if err != nil {
		return protocol.BotGroupMemorySnapshot{}, err
	}
	if err := os.MkdirAll(g.Dir, 0o755); err != nil {
		return protocol.BotGroupMemorySnapshot{}, err
	}
	if err := os.WriteFile(filepath.Join(g.Dir, name), []byte(req.Content), 0o644); err != nil {
		return protocol.BotGroupMemorySnapshot{}, err
	}
	invalidateGroupMemoryCache(g.Dir)
	s.emitGroupChanged(protocol.BotGroupChangedEvent{GroupID: g.ID, Group: &g})
	return readGroupMemorySnapshot(g), nil
}

// DeleteGroupFile removes a shared file from a bot group's shared workspace directory.
func (s *Service) DeleteGroupFile(req protocol.BotGroupFileDeleteRequest) (protocol.BotGroupMemorySnapshot, error) {
	g, ok, err := s.deps.Store.GetBotGroup(req.GroupID)
	if err != nil {
		return protocol.BotGroupMemorySnapshot{}, err
	}
	if !ok {
		return protocol.BotGroupMemorySnapshot{}, fmt.Errorf("bot group %q not found", req.GroupID)
	}
	if g.Dir != "" {
		name, err := groupFileName(g.Dir, req.Name)
		if err != nil {
			return protocol.BotGroupMemorySnapshot{}, err
		}
		if err := os.Remove(filepath.Join(g.Dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return protocol.BotGroupMemorySnapshot{}, err
		}
		invalidateGroupMemoryCache(g.Dir)
	}
	s.emitGroupChanged(protocol.BotGroupChangedEvent{GroupID: g.ID, Group: &g})
	return readGroupMemorySnapshot(g), nil
}

// ClearGroupMessages resets the group transcript and rotates member group sessions for a fresh conversation.
func (s *Service) ClearGroupMessages(groupID string) (protocol.BotGroup, error) {
	g, ok, err := s.deps.Store.GetBotGroup(groupID)
	if err != nil {
		return protocol.BotGroup{}, err
	}
	if !ok {
		return protocol.BotGroup{}, fmt.Errorf("bot group %q not found", groupID)
	}
	s.bumpGroupRunGen(g.ID)
	if s.deps.Sessions != nil {
		for _, agID := range g.MemberSessions {
			if agID != "" {
				_ = s.deps.Sessions.Abort(agID)
				_, _ = s.deps.Sessions.Archive(agID, true)
			}
		}
	}
	if err := s.deps.Store.ClearBotGroupMessages(g.ID); err != nil {
		return protocol.BotGroup{}, err
	}
	g.MemberSessions = nil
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
	return protocol.BotGroupContinueResponse{Bot: chatRes.Bot, Session: chatRes.Session}, nil
}

func (s *Service) ListGroupMessages(groupID string, limit int) ([]protocol.BotGroupMessage, error) {
	if _, ok, err := s.deps.Store.GetBotGroup(groupID); err != nil {
		return nil, err
	} else if !ok {
		return nil, fmt.Errorf("bot group %q not found", groupID)
	}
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
	if g.ReadOnly {
		return protocol.BotGroupSendResponse{}, errors.New("bot group is archived (read-only); re-enable chat in Group Settings or Continue 1-on-1 with a bot")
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
	sessionID := ""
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
				sessionID = tr.sessionID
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
		SessionID:      sessionID,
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

	targets, allowPass := resolveGroupTargets(g, members, content, replyToMsg, senderType, req.SenderID, hop, req.Kickoff)
	nextHop := hop + 1
	if senderType == "owner" || req.Kickoff {
		nextHop = 1
	}

	woken, sessionIDs := s.wakeGroupBots(ctx, g, members, msg, targets, nextHop, allowPass)
	return protocol.BotGroupSendResponse{
		Message:    msg,
		WokenBots:  woken,
		SessionIDs: sessionIDs,
	}, nil
}

// resolveGroupTargets determines which active member bots should wake for a posted group message
// and whether they are allowed to return [PASS] silently (in auto mode for unmentioned plain messages).
func resolveGroupTargets(
	g protocol.BotGroup,
	members []protocol.Bot,
	content string,
	replyToMsg *protocol.BotGroupMessage,
	senderType string,
	senderID string,
	hop int,
	kickoff bool,
) ([]protocol.Bot, bool) {
	active := make([]protocol.Bot, 0, len(members))
	activeByHandle := make(map[string]protocol.Bot, len(members))
	activeByID := make(map[string]protocol.Bot, len(members))
	for _, m := range members {
		if m.Paused {
			continue
		}
		if senderType == "bot" && senderID != "" && m.ID == senderID {
			continue
		}
		active = append(active, m)
		activeByHandle[m.Handle] = m
		activeByID[m.ID] = m
	}
	if len(active) == 0 {
		return nil, false
	}

	matchedHandles := protocol.MatchGroupMemberMentions(content, active)

	// Regular bot-originated messages only trigger explicit @mentioned teammates within MaxAutoHops.
	// Bot-initiated kickoff messages (e.g. from bot_group_create initialMessage) follow owner routing rules while excluding self.
	if senderType == "bot" && !kickoff {
		maxHops := g.EffectiveMaxAutoHops()
		if maxHops <= 0 || hop >= maxHops {
			return nil, false
		}
		var out []protocol.Bot
		for _, h := range matchedHandles {
			mb, ok := activeByHandle[h]
			if !ok {
				continue
			}
			out = append(out, mb)
		}
		return out, false
	}

	// Owner-originated messages:
	// 1. @all / @everyone / @所有人 wakes every active member unconditionally.
	if protocol.HasBroadcastMention(content) {
		return active, false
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
			return out, false
		}
	}
	// 3. Direct reply to a bot's message wakes that bot.
	if replyToMsg != nil && replyToMsg.SenderType == "bot" && replyToMsg.SenderID != "" {
		if mb, ok := activeByID[replyToMsg.SenderID]; ok {
			return []protocol.Bot{mb}, false
		}
	}

	// 4. Plain message without @mention follows the group's routing mode.
	switch g.EffectiveRoutingMode() {
	case protocol.BotGroupRoutingMentionOnly:
		return nil, false
	case protocol.BotGroupRoutingAll:
		return active, false
	case protocol.BotGroupRoutingAuto:
		return active, len(active) > 1
	case protocol.BotGroupRoutingLead:
		fallthrough
	default:
		if g.LeadBotID != "" {
			if lead, ok := activeByID[g.LeadBotID]; ok {
				return []protocol.Bot{lead}, false
			}
		}
		if len(active) == 1 {
			return active, false
		}
		if best, ok := pickBestFitMember(content, active); ok {
			return []protocol.Bot{best}, false
		}
		return []protocol.Bot{active[0]}, false
	}
}

func pickBestFitMember(content string, active []protocol.Bot) (protocol.Bot, bool) {
	// Lowercase content into a stack buffer for pure-ASCII <= 256 bytes (0 heap allocs).
	var lowerBuf [256]byte
	var lowerBytes []byte
	var lowerStr string
	useBytes := false
	if len(content) <= len(lowerBuf) {
		allASCII := true
		for i := 0; i < len(content); i++ {
			c := content[i]
			if c >= 128 {
				allASCII = false
				break
			}
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			lowerBuf[i] = c
		}
		if allASCII {
			lowerBytes = lowerBuf[:len(content)]
			useBytes = true
		} else {
			lowerStr = strings.ToLower(content)
		}
	} else {
		lowerStr = strings.ToLower(content)
	}

	// Build a 128-bit bigram bloom filter so non-matching purpose tokens are rejected in O(1).
	var bloom [2]uint64
	if useBytes {
		for i := 0; i+1 < len(lowerBytes); i++ {
			h := (uint32(lowerBytes[i])*31 + uint32(lowerBytes[i+1])) & 127
			bloom[h>>6] |= 1 << (h & 63)
		}
	} else {
		for i := 0; i+1 < len(lowerStr); i++ {
			h := (uint32(lowerStr[i])*31 + uint32(lowerStr[i+1])) & 127
			bloom[h>>6] |= 1 << (h & 63)
		}
	}

	bestIdx := -1
	bestScore := 0
	tied := false
	var tokBuf [64]byte
	for i := range active {
		m := &active[i]
		score := 0
		if len(m.Handle) >= 3 && containsFoldTarget(useBytes, lowerBytes, lowerStr, m.Handle, &tokBuf) {
			score += 4
		}
		if name := strings.TrimSpace(m.Name); len(name) >= 2 && containsFoldTarget(useBytes, lowerBytes, lowerStr, name, &tokBuf) {
			score += 4
		}
		purpose := m.Purpose
		pLen := len(purpose)
		for pos := 0; pos < pLen; {
			b := purpose[pos]
			if b < 128 {
				if !((b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')) {
					pos++
					continue
				}
				start := pos
				n := 0
				asciiOnly := true
				for pos < pLen {
					c := purpose[pos]
					if c >= 128 {
						asciiOnly = false
						break
					}
					if c >= 'A' && c <= 'Z' {
						c += 'a' - 'A'
					} else if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
						break
					}
					if n < len(tokBuf) {
						tokBuf[n] = c
						n++
					}
					pos++
				}
				if asciiOnly {
					if n >= 3 {
						h0 := (uint32(tokBuf[0])*31 + uint32(tokBuf[1])) & 127
						if bloom[h0>>6]&(1<<(h0&63)) != 0 {
							h1 := (uint32(tokBuf[n-2])*31 + uint32(tokBuf[n-1])) & 127
							if n < len(tokBuf) {
								if bloom[h1>>6]&(1<<(h1&63)) != 0 {
									if useBytes {
										if bytes.Contains(lowerBytes, tokBuf[:n]) {
											score++
										}
									} else if strings.Contains(lowerStr, string(tokBuf[:n])) {
										score++
									}
								}
							} else {
								lowTok := strings.ToLower(purpose[start:pos])
								if useBytes {
									if bytes.Contains(lowerBytes, []byte(lowTok)) {
										score++
									}
								} else if strings.Contains(lowerStr, lowTok) {
									score++
								}
							}
						}
					}
					continue
				}
				pos = start
			}
			// Non-ASCII fallback for this token.
			start := pos
			for pos < pLen {
				c := purpose[pos]
				if c < 128 && !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
					break
				}
				pos++
			}
			tok := purpose[start:pos]
			if len(tok) >= 3 {
				lowTok := strings.ToLower(tok)
				if useBytes {
					if bytes.Contains(lowerBytes, []byte(lowTok)) {
						score++
					}
				} else if strings.Contains(lowerStr, lowTok) {
					score++
				}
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

func containsFoldTarget(useBytes bool, lowerBytes []byte, lowerStr, needle string, buf *[64]byte) bool {
	if len(needle) == 0 {
		return true
	}
	if len(needle) <= len(buf) {
		allASCII := true
		for i := 0; i < len(needle); i++ {
			c := needle[i]
			if c >= 128 {
				allASCII = false
				break
			}
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			buf[i] = c
		}
		if allASCII {
			if useBytes {
				return bytes.Contains(lowerBytes, buf[:len(needle)])
			}
			return strings.Contains(lowerStr, string(buf[:len(needle)]))
		}
	}
	low := strings.ToLower(needle)
	if useBytes {
		return bytes.Contains(lowerBytes, []byte(low))
	}
	return strings.Contains(lowerStr, low)
}

func (s *Service) wakeGroupBots(
	ctx context.Context,
	g protocol.BotGroup,
	members []protocol.Bot,
	trigger protocol.BotGroupMessage,
	targets []protocol.Bot,
	hop int,
	allowPass bool,
) ([]string, []string) {
	if len(targets) == 0 {
		return nil, nil
	}
	woken := make([]string, 0, len(targets))
	for _, mb := range targets {
		woken = append(woken, mb.Handle)
	}
	if s.deps.Sessions == nil || !s.botsEnabled() {
		return woken, nil
	}

	recent, _ := s.deps.Store.ListBotGroupMessages(g.ID, 20)
	runGen := s.currentGroupRunGen(g.ID)
	maxHops := g.EffectiveMaxAutoHops()
	triggerSnippet := protocol.PreviewText(protocol.PlainMarkdown(trigger.Content))

	var sessionIDs []string
	groupDirty := false
	if g.MemberSessions == nil {
		g.MemberSessions = make(map[string]string)
	}
	if g.Dir == "" {
		if dir := s.ensureGroupWorkspace(g, members); dir != "" {
			g.Dir = dir
			groupDirty = true
		}
	}
	groupMem := readGroupMemorySnapshot(g)

	for _, mb := range targets {
		ag, changed, err := s.dispatchGroupMemberTurn(ctx, &g, members, groupMem, mb, recent, trigger, triggerSnippet, hop, maxHops, runGen, allowPass)
		if err != nil {
			s.appendGroupSystemNotice(g.ID, fmt.Sprintf("@%s could not start reply: %v", mb.Handle, err), true)
			continue
		}
		sessionIDs = append(sessionIDs, ag.ID)
		if changed {
			groupDirty = true
		}
	}

	if groupDirty {
		if saved, err := s.deps.Store.SaveBotGroup(g); err == nil {
			s.emitGroupChanged(protocol.BotGroupChangedEvent{GroupID: saved.ID, Group: &saved})
		}
	}
	return woken, sessionIDs
}

func (s *Service) dispatchGroupMemberTurn(
	_ context.Context,
	g *protocol.BotGroup,
	members []protocol.Bot,
	groupMem protocol.BotGroupMemorySnapshot,
	mb protocol.Bot,
	recent []protocol.BotGroupMessage,
	trigger protocol.BotGroupMessage,
	triggerSnippet string,
	hop int,
	maxHops int,
	runGen uint64,
	allowPass bool,
) (protocol.SessionSnapshot, bool, error) {
	snap, err := ReadMemorySnapshot(mb.ID, mb.Dir)
	if err != nil {
		return protocol.SessionSnapshot{}, false, err
	}
	sysPrompt := BuildBotSystemPrompt(mb, snap) + "\n\n" + BuildBotGroupSystemPrompt(*g, mb, members, groupMem.SharedMemory, groupMem.Files)
	turnPrompt := BuildBotGroupTurnPrompt(*g, mb, recent, trigger, hop, maxHops, allowPass)
	wantMode := mapBotPermToSessionMode(mb.PermissionMode)

	tracker := &groupTurnTracker{
		groupID:        g.ID,
		botID:          mb.ID,
		triggerMsgID:   trigger.ID,
		triggerSender:  trigger.SenderName,
		triggerSnippet: triggerSnippet,
		itemID:         trigger.ItemID,
		hop:            hop,
		runGen:         runGen,
		allowPass:      allowPass,
	}

	// Reuse the bot's dedicated group-scoped session if compatible and unarchived.
	if existingID := g.MemberSessions[mb.ID]; existingID != "" {
		if existing, ok := s.deps.Sessions.Get(existingID); ok && !existing.Archived &&
			existing.Provider == mb.Provider &&
			existing.Model == mb.Model &&
			existing.Mode == wantMode {
			tracker.sessionID = existing.ID
			tracker.afterSeq = s.latestSessionSeq(existing.ID)
			s.groupMu.Lock()
			s.groupTurns[existing.ID] = tracker
			s.groupMu.Unlock()

			sent, sendErr := s.deps.Sessions.SendMessage(protocol.SendSessionMessageRequest{
				SessionID:          existing.ID,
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

	created, createErr := s.deps.Sessions.Create(protocol.CreateSessionRequest{
		Cwd: cwd,
		Config: protocol.SessionConfig{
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
		return protocol.SessionSnapshot{}, false, createErr
	}

	s.groupMu.Lock()
	if s.pendingGroupTurns[pKey] == tracker {
		delete(s.pendingGroupTurns, pKey)
		tracker.sessionID = created.ID
		s.groupTurns[created.ID] = tracker
	}
	s.groupMu.Unlock()

	g.MemberSessions[mb.ID] = created.ID
	return created, true, nil
}

func (s *Service) latestSessionSeq(sessionID string) int64 {
	if s.deps.Sessions == nil || sessionID == "" {
		return 0
	}
	res, err := s.deps.Sessions.FetchTimeline(protocol.FetchTimelineRequest{
		SessionID: sessionID,
		Limit:     1,
	})
	if err != nil || len(res.Rows) == 0 {
		return 0
	}
	return res.Rows[len(res.Rows)-1].Sequence
}

func (s *Service) extractGroupReplyAfter(sessionID string, afterSeq int64) (string, int64) {
	if s.deps.Sessions == nil || sessionID == "" {
		return "", afterSeq
	}
	res, err := s.deps.Sessions.FetchTimeline(protocol.FetchTimelineRequest{
		SessionID: sessionID,
		Limit:     200,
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

func (s *Service) handleGroupTurnSettled(ev session.TurnSettled) {
	if ev.Session.Labels["kaji.bot_role"] != "group" {
		return
	}
	groupID := ev.Session.Labels["kaji.bot_group_id"]
	botID := ev.Session.Labels["kaji.bot_id"]
	if groupID == "" || botID == "" {
		return
	}

	s.groupMu.Lock()
	tr := s.groupTurns[ev.Session.ID]
	if tr != nil {
		if !ev.Continues {
			delete(s.groupTurns, ev.Session.ID)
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
		snap.sessionID = ev.Session.ID
		if ev.Continues {
			tr.postedViaMCP = false
		}
	}
	s.groupMu.Unlock()

	if !hasTracker || ev.Canceled || snap.postedViaMCP {
		return
	}

	// Capture assistant reply asynchronously so we never block session.Manager callbacks.
	go s.finalizeGroupTurn(ev, snap)
}

func (s *Service) finalizeGroupTurn(ev session.TurnSettled, tr groupTurnTracker) {
	select {
	case <-s.stopCh:
		return
	default:
	}
	if s.currentGroupRunGen(tr.groupID) != tr.runGen {
		return
	}

	replyText, maxSeq := s.extractGroupReplyAfter(tr.sessionID, tr.afterSeq)

	// Advance afterSeq if a queued follow-up turn is continuing on the same tracker.
	s.groupMu.Lock()
	if cur := s.groupTurns[tr.sessionID]; cur != nil && cur.groupID == tr.groupID && cur.runGen == tr.runGen {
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

	if replyText == "" {
		if ev.Failed {
			errDetail := strings.TrimSpace(ev.Session.LastError)
			if errDetail == "" {
				errDetail = "turn failed without output"
			}
			s.appendGroupSystemNotice(g.ID, fmt.Sprintf("%s (@%s) failed to reply: %s", mb.Name, mb.Handle, errDetail), true)
		}
		return
	}

	// In auto mode, a bot can silently skip irrelevant messages with [PASS].
	if tr.allowPass && protocol.IsGroupPassReply(replyText) {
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
		SessionID:      tr.sessionID,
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
	handoffTargets, _ := resolveGroupTargets(g, members, replyText, nil, "bot", mb.ID, tr.hop, false)
	if len(handoffTargets) == 0 {
		// If the bot explicitly mentioned another teammate but hit the handoff ceiling, post a clear notice.
		maxHops := g.EffectiveMaxAutoHops()
		if maxHops > 0 && tr.hop >= maxHops {
			for _, h := range mentions {
				if h != mb.Handle {
					s.appendGroupSystemNotice(g.ID, fmt.Sprintf("Autonomous handoff limit reached (%d). Reply or @mention a bot to continue.", maxHops), false)
					break
				}
			}
		}
		return
	}
	s.wakeGroupBots(context.Background(), g, members, msg, handoffTargets, tr.hop+1, false)
}
