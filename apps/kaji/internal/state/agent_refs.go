package state

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Agent references (T3 Code ThreadLinkPicker.tsx, Alma's thread mentions, drag to mention and Copy thread as link): the composer references any agent of this host, archived or not, or of a connected host, by an @agent:<ref> mention that attaches the agent as a chip. The agent that receives the prompt reads it with read_agent or get_agent_activity.

const (
	// agentRefCandidatesMax caps the agents the @ suggestions consider.
	agentRefCandidatesMax = 30
	// remoteAgentRefsTTL is how long the agent lists of connected hosts are reused for suggestions before they are fetched again.
	remoteAgentRefsTTL = 30 * time.Second
	// remoteAgentRefsTimeout bounds fetching one host's agent list.
	remoteAgentRefsTimeout = 5 * time.Second
)

// AgentRefDrag is what dragging a sidebar row carries: dropping it on the composer mentions the row's agent, and dropping it on the chat's right edge opens workspace WorkspaceID in the agent split (AgentSplitDrag).
type AgentRefDrag struct {
	AgentID     string
	Title       string
	WorkspaceID string
}

// AgentRefCandidate is an agent the @ suggestions offer: Ref is what its mention names, Detail its workspace, or its host for an agent on a connected host.
type AgentRefCandidate struct {
	Ref      string
	Title    string
	Detail   string
	Archived bool
	Remote   bool
}

// remoteAgentRefs caches the agent lists of the connected hosts, by host ID.
type remoteAgentRefs struct {
	hosts   map[string]remoteAgentList
	fetched time.Time
	loading bool
}

type remoteAgentList struct {
	serverID string
	name     string
	agents   []protocol.AgentSnapshot
}

// AgentMention is the draft token that references an agent: its ID on this host, <serverId>/<agentId> on a connected host.
func AgentMention(ref string) string { return "@agent:" + ref }

// normalizeAgentRef reads a reference and drops the server ID when it names this host, so a mention and a chip of the same agent compare equal; ok is false for a malformed reference.
func (s *AppState) normalizeAgentRef(ref string) (serverID, agentID string, ok bool) {
	serverID, agentID, ok = protocol.ParseAgentRef(ref)
	if ok && serverID != "" && serverID == s.ServerInfo.GetUntracked().ServerID {
		serverID = ""
	}
	return serverID, agentID, ok
}

// connectedHost returns the connected host of the active daemon with serverID.
func (s *AppState) connectedHost(serverID string) (protocol.ConnectedHost, bool) {
	for _, h := range s.HubHosts.GetUntracked() {
		if h.ServerID == serverID && !h.Disabled {
			return h, true
		}
	}
	return protocol.ConnectedHost{}, false
}

// AgentRefCandidates lists the agents the composer on screen can reference whose title or workspace matches query: this host's active agents, then its archived ones, each most recently updated first, then, for queries of two or more characters, the agents of connected hosts. The agent on screen is left out.
func (s *AppState) AgentRefCandidates(query string) []AgentRefCandidate {
	q := strings.ToLower(strings.TrimSpace(query))
	selected := s.SelectedAgentID.GetUntracked()
	titles := map[string]string{}
	for _, w := range s.Workspaces.GetUntracked() {
		titles[w.ID] = w.Title
	}
	matches := func(fields ...string) bool {
		if q == "" {
			return true
		}
		for _, f := range fields {
			if strings.Contains(strings.ToLower(f), q) {
				return true
			}
		}
		return false
	}
	var active, archived []protocol.AgentSnapshot
	for _, a := range s.Agents.GetUntracked() {
		if a.ID == selected || !matches(a.Title, titles[a.WorkspaceID]) {
			continue
		}
		if a.Archived {
			archived = append(archived, a)
		} else {
			active = append(active, a)
		}
	}
	newest := func(a, b protocol.AgentSnapshot) int { return b.UpdatedAt.Compare(a.UpdatedAt) }
	slices.SortStableFunc(active, newest)
	slices.SortStableFunc(archived, newest)
	out := make([]AgentRefCandidate, 0, len(active)+len(archived))
	for _, a := range append(active, archived...) {
		out = append(out, AgentRefCandidate{Ref: a.ID, Title: a.Title, Detail: titles[a.WorkspaceID], Archived: a.Archived})
	}
	if utf8.RuneCountInString(q) >= 2 {
		s.refreshRemoteAgentRefs()
		for _, h := range s.HubHosts.GetUntracked() {
			list, ok := s.Chat.remoteRefs.hosts[h.ID]
			if !ok || h.Disabled {
				continue
			}
			remote := slices.Clone(list.agents)
			slices.SortStableFunc(remote, newest)
			for _, a := range remote {
				if matches(a.Title, list.name) {
					out = append(out, AgentRefCandidate{Ref: protocol.AgentRef(list.serverID, a.ID), Title: a.Title, Detail: list.name, Archived: a.Archived, Remote: true})
				}
			}
		}
	}
	if len(out) > agentRefCandidatesMax {
		out = out[:agentRefCandidatesMax]
	}
	return out
}

// refreshRemoteAgentRefs fetches the agent lists of the online connected hosts through the active daemon's host links, unless a fetch is running or the last one is recent. Sessions without the owner's access cannot route calls; their suggestions keep to this host. The lists are offered from the next query on, since the composer asks for suggestions once per query.
func (s *AppState) refreshRemoteAgentRefs() {
	r := &s.Chat.remoteRefs
	cl := s.Client()
	if cl == nil || r.loading || time.Since(r.fetched) < remoteAgentRefsTTL {
		return
	}
	self := s.ServerInfo.GetUntracked().ServerID
	var hosts []protocol.ConnectedHost
	for _, h := range s.HubHosts.GetUntracked() {
		if h.Status == "online" && !h.Disabled && h.ServerID != "" && h.ServerID != self {
			hosts = append(hosts, h)
		}
	}
	if len(hosts) == 0 {
		return
	}
	r.loading = true
	go func() {
		lists := map[string]remoteAgentList{}
		for _, h := range hosts {
			ctx, cancel := context.WithTimeout(context.Background(), remoteAgentRefsTimeout)
			var agents []protocol.AgentSnapshot
			err := cl.RouteCall(ctx, h.ID, protocol.MsgFetchAgentsReq, map[string]any{"includeArchived": true}, &agents)
			cancel()
			if err == nil {
				lists[h.ID] = remoteAgentList{serverID: h.ServerID, name: h.Name, agents: agents}
			}
		}
		s.Scope.Post(func() {
			r.loading = false
			r.fetched = time.Now()
			r.hosts = lists
		})
	}()
}

// remoteAgentTitle returns the title of an agent of a connected host from the suggestion lists.
func (s *AppState) remoteAgentTitle(serverID, agentID string) (string, bool) {
	for _, list := range s.Chat.remoteRefs.hosts {
		if list.serverID != serverID {
			continue
		}
		for _, a := range list.agents {
			if a.ID == agentID {
				return a.Title, true
			}
		}
	}
	return "", false
}

// AttachAgentRef adds a reference to another agent to the composer on screen: an agent of this host, archived or not, or of a connected host (<serverId>/<agentId>). The agent receives its identity only, with instructions to read it through read_agent or get_agent_activity.
func (s *AppState) AttachAgentRef(ref string) {
	serverID, agentID, ok := s.normalizeAgentRef(ref)
	if !ok {
		return
	}
	key := protocol.AgentRef(serverID, agentID)
	att := protocol.AgentAttachment{Type: protocol.AttachmentAgentRef, Path: key, MimeType: "application/kaji-agent-ref"}
	if serverID == "" {
		if agentID == s.SelectedAgentID.GetUntracked() {
			return
		}
		i := slices.IndexFunc(s.Agents.GetUntracked(), func(a protocol.AgentSnapshot) bool { return a.ID == agentID })
		if i < 0 {
			return
		}
		att.Name = s.Agents.GetUntracked()[i].Title
	} else {
		if _, ok := s.connectedHost(serverID); !ok {
			return
		}
		title, known := s.remoteAgentTitle(serverID, agentID)
		att.Name = title
		if !known {
			// A pasted or typed link names an agent the suggestions have not listed: the chip shows its ID until the host answers.
			att.Name = agentID
			s.lookupRemoteAgentRef(serverID, agentID, key)
		}
	}
	delete(s.Chat.removedAgentRefs, key)
	s.attachOnce(att)
}

// lookupRemoteAgentRef asks the connected host serverID for an agent's title and renames the chip key, which the composer on screen may still hold.
func (s *AppState) lookupRemoteAgentRef(serverID, agentID, key string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), remoteAgentRefsTimeout)
		defer cancel()
		var ag protocol.AgentSnapshot
		if err := cl.RouteCall(ctx, serverID, protocol.MsgFetchAgentReq, map[string]string{"agentId": agentID}, &ag); err != nil || ag.Title == "" {
			return
		}
		s.Scope.Post(func() {
			atts := slices.Clone(s.PendingAttachments.GetUntracked())
			for i, a := range atts {
				if a.Type == protocol.AttachmentAgentRef && a.Path == key {
					atts[i].Name = ag.Title
					s.PendingAttachments.Set(atts)
					return
				}
			}
		})
	}()
}

// attachMentionedAgents attaches the agents the draft mentions with AgentMention, except those the user detached while their mention stays. An @ suggestion, a dropped agent, Reference in prompt and a pasted agent link all put the mention into the draft, so the draft's mentions are the one source of what is attached.
func (s *AppState) attachMentionedAgents(draft string) {
	present := map[string]bool{}
	for _, m := range protocol.AgentRefTokenPattern.FindAllStringSubmatch(draft, -1) {
		if serverID, agentID, ok := s.normalizeAgentRef(m[1]); ok {
			present[protocol.AgentRef(serverID, agentID)] = true
		}
	}
	for id := range s.Chat.removedAgentRefs {
		if !present[id] {
			delete(s.Chat.removedAgentRefs, id)
		}
	}
	for ref := range present {
		if !s.Chat.removedAgentRefs[ref] {
			s.AttachAgentRef(ref)
		}
	}
}

// agentLinkInDraft finds agent links (kaji://h/<serverId>/agent/<agentId>, or paseo://) in a draft, with any query or fragment, which makes a link a prompt link instead.
var agentLinkInDraft = regexp.MustCompile(`(?:kaji|paseo)://h/[^\s/?#]+/agent/[^\s/?#]+(?:[/?#]\S*)?`)

// rewriteAgentLinks turns the agent links a draft edit brings in into @agent mentions, which attach the agents as chips. A link is rewritten once it is complete: followed by whitespace, or pasted whole at the end of the draft; one typed character by character waits for the space after it. Prompt links and links to hosts that are not connected stay as written.
func (s *AppState) rewriteAgentLinks(prev, next string) string {
	locs := agentLinkInDraft.FindAllStringIndex(next, -1)
	for k := len(locs) - 1; k >= 0; k-- {
		start, end := locs[k][0], locs[k][1]
		link := next[start:end]
		if end < len(next) {
			if r, _ := utf8.DecodeRuneInString(next[end:]); !unicode.IsSpace(r) {
				continue
			}
		} else if strings.Contains(prev, link[:len(link)-1]) {
			continue
		}
		dl := ParseAgentDeepLink(link)
		if dl == nil || !protocol.ValidAgentRefPart(dl.ServerID) || !protocol.ValidAgentRefPart(dl.AgentID) {
			continue
		}
		serverID, agentID, _ := s.normalizeAgentRef(protocol.AgentRef(dl.ServerID, dl.AgentID))
		if serverID != "" {
			if _, ok := s.connectedHost(serverID); !ok {
				continue
			}
		}
		next = next[:start] + AgentMention(protocol.AgentRef(serverID, agentID)) + next[end:]
	}
	return next
}

// AgentLink is the link that opens agentID on the active host, kaji://h/<serverId>/agent/<agentId>; pasted into a composer it becomes a mention.
func (s *AppState) AgentLink(agentID string) string {
	return BuildAgentDeepLink(s.ServerInfo.GetUntracked().ServerID, agentID)
}

// CopyAgentLink puts agentID's link on the clipboard with a notice.
func (s *AppState) CopyAgentLink(agentID string) {
	if agentID == "" {
		return
	}
	s.Scope.SetClipboard(s.AgentLink(agentID))
	s.NotifyInfo(locales.ComposerAgentLinkCopied(s.Scope))
}

// MentionAgent adds a mention of agentID to the end of the composer on screen, which attaches the agent; the agent on screen cannot mention itself.
func (s *AppState) MentionAgent(agentID string) {
	if agentID == "" || agentID == s.SelectedAgentID.GetUntracked() {
		return
	}
	draft := s.ComposerDraft.GetUntracked()
	if draft != "" && !strings.HasSuffix(draft, " ") && !strings.HasSuffix(draft, "\n") {
		draft += " "
	}
	s.UpdateComposerDraft(draft + AgentMention(agentID) + " ")
}

// WorkspaceAgentID is the agent a workspace row stands for: its most recently updated active top-level agent, else its most recently updated agent (an archived workspace keeps its archived agents).
func (s *AppState) WorkspaceAgentID(wsID string) string {
	var best, fallback *protocol.AgentSnapshot
	agents := s.Agents.Get()
	for i := range agents {
		a := &agents[i]
		if a.WorkspaceID != wsID {
			continue
		}
		if fallback == nil || a.UpdatedAt.After(fallback.UpdatedAt) {
			fallback = a
		}
		if !a.Archived && a.ParentAgentID == "" && (best == nil || a.UpdatedAt.After(best.UpdatedAt)) {
			best = a
		}
	}
	switch {
	case best != nil:
		return best.ID
	case fallback != nil:
		return fallback.ID
	}
	return ""
}

// AgentRefChipLink is the deep link a sent message's agent reference chip opens.
func (s *AppState) AgentRefChipLink(ref string) AgentDeepLink {
	serverID, agentID, _ := protocol.ParseAgentRef(ref)
	if serverID == "" {
		serverID = s.ServerInfo.GetUntracked().ServerID
	}
	return AgentDeepLink{ServerID: serverID, AgentID: agentID}
}
