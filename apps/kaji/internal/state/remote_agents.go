package state

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteAgentsPoll is how often the agents of a host the active daemon links to are listed again: its link streams no agent updates, so they are fetched through RouteCall.
const remoteAgentsPoll = 12 * time.Second

// remoteAgentsTick is how often the polled hosts are checked for a list that is due, so a host listed out of turn, as after an answer, is listed again remoteAgentsPoll after that.
const remoteAgentsTick = 3 * time.Second

// remoteAgentsStaleAfter is how old a polled host's last list may grow before the host counts as stale.
const remoteAgentsStaleAfter = 3 * remoteAgentsPoll

// remoteAgentsTimeout bounds one list or routed action on a remote host.
const remoteAgentsTimeout = 8 * time.Second

// RemoteHostStatus is how current a remote host's workspaces and agents are.
type RemoteHostStatus int

const (
	// RemoteOnline is a host whose lists are live: streamed by the app's own session, or polled recently through the active daemon.
	RemoteOnline RemoteHostStatus = iota
	// RemoteStale is a polled host whose last list is older than remoteAgentsStaleAfter while its link is still up.
	RemoteStale
	// RemoteOffline is a host the app cannot reach: its session dropped, its link is down or its last list failed. Its rows keep the last lists, and its actions are off.
	RemoteOffline
)

// RemoteHost is a host other than the active one whose workspaces and agents Home, the command center's Needs you and the Dock badge rank beside the active host's.
type RemoteHost struct {
	// ID is the saved host's ID (Hosts) or, for Hub, the active daemon's connected-host ID.
	ID    string
	Name  string
	Color string
	// ServerID is the host daemon's serverId, which tells the same host reached both ways apart.
	ServerID string
	// Hub marks a host reached through the active daemon's host link: polled, and acted on through RouteCall. Otherwise the app holds a background session of its own to it, which streams agent updates.
	Hub        bool
	Status     RemoteHostStatus
	Workspaces []protocol.Workspace
	Agents     []protocol.AgentSnapshot
	// Fetched is when the last list arrived.
	Fetched time.Time
}

// remoteAgentsState is the bookkeeping of the polls, on the app's clock (Scope.Now); the UI goroutine owns it.
type remoteAgentsState struct {
	inFlight map[string]bool
	// tried is when each host's last list started, so a host whose list failed is tried again remoteAgentsPoll later while its link is up.
	tried map[string]time.Time
}

// remoteHostStatus is a polled host's status: offline while its link is down or its last list failed, stale once that list is older than remoteAgentsStaleAfter.
func remoteHostStatus(linkOnline, failed bool, fetched, now time.Time) RemoteHostStatus {
	switch {
	case !linkOnline || failed:
		return RemoteOffline
	case now.Sub(fetched) > remoteAgentsStaleAfter:
		return RemoteStale
	}
	return RemoteOnline
}

// visibleRemoteHosts are the remote hosts the rankings show, sorted by name: a host the active daemon links to and the app also reaches with a session of its own shows once, through the session, which streams; a host that is the active daemon itself does not show.
func visibleRemoteHosts(hosts map[string]RemoteHost, self string) []RemoteHost {
	direct := map[string]bool{}
	for _, h := range hosts {
		if !h.Hub && h.ServerID != "" {
			direct[h.ServerID] = true
		}
	}
	out := make([]RemoteHost, 0, len(hosts))
	for _, h := range hosts {
		if h.ServerID != "" && (h.ServerID == self || (h.Hub && direct[h.ServerID])) {
			continue
		}
		out = append(out, h)
	}
	slices.SortFunc(out, func(a, b RemoteHost) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// syncHubHosts folds the active daemon's connected hosts into hosts: one entry per enabled host that is not the active daemon, renamed and marked offline as the daemon reports its link; entries of hosts it no longer lists leave. due are the hosts to list now: linked ones never listed, or listed while their link was down.
func syncHubHosts(hosts map[string]RemoteHost, hubs []protocol.ConnectedHost, self string) (next map[string]RemoteHost, due []string) {
	next = make(map[string]RemoteHost, len(hosts)+len(hubs))
	for id, h := range hosts {
		if !h.Hub {
			next[id] = h
		}
	}
	for _, c := range hubs {
		if c.Disabled || (c.ServerID != "" && c.ServerID == self) {
			continue
		}
		h, known := hosts[c.ID]
		if known && !h.Hub {
			continue
		}
		online := c.Status == "online"
		wasOffline := known && h.Status == RemoteOffline
		h.ID, h.Name, h.ServerID, h.Hub = c.ID, nonEmptyString(c.Name, c.ID), c.ServerID, true
		switch {
		case !online:
			h.Status = RemoteOffline
		case !known || h.Fetched.IsZero() || wasOffline:
			due = append(due, c.ID)
		}
		next[c.ID] = h
	}
	slices.Sort(due)
	return next, due
}

// RemoteHostKey is the key of remote host hostID's workspace wsID in Home's list and the command center's Needs you; the active host's workspaces keep their own IDs.
func RemoteHostKey(hostID, wsID string) string { return hostID + ":" + wsID }

// SplitRemoteHostKey splits a key of RemoteHostKey into its host and workspace; a key of the active host's workspace has no host.
func SplitRemoteHostKey(key string) (hostID, wsID string) {
	if h, w, ok := strings.Cut(key, ":"); ok {
		return h, w
	}
	return "", key
}

// routeHost picks the host an action on agent agentID goes to: the active host when it lists the agent, else the remote host that does ("" and false when none does).
func routeHost(agentID string, local []protocol.AgentSnapshot, remote []RemoteHost) (hostID string, isRemote bool) {
	if slices.ContainsFunc(local, func(a protocol.AgentSnapshot) bool { return a.ID == agentID }) {
		return "", false
	}
	for _, h := range remote {
		if slices.ContainsFunc(h.Agents, func(a protocol.AgentSnapshot) bool { return a.ID == agentID }) {
			return h.ID, true
		}
	}
	return "", false
}

// --- State ---

// initRemoteAgents keeps RemoteAgents' entries for the active daemon's connected hosts in step with HubHosts, and lists those whose link is up every remoteAgentsPoll of the app's clock. The background sessions of the other saved hosts feed their own entries (runBackgroundHost).
func (s *AppState) initRemoteAgents(cx *core.Scope) {
	s.remoteAgents.inFlight, s.remoteAgents.tried = map[string]bool{}, map[string]time.Time{}
	cx.Effect(func() {
		hubs := s.HubHosts.Get()
		self := s.ServerInfo.Get().ServerID
		cx.Untrack(func() {
			next, due := syncHubHosts(s.RemoteAgents.Get(), hubs, self)
			s.RemoteAgents.Set(next)
			for _, id := range due {
				s.pollRemoteHost(id)
			}
		})
	})
	var tick func()
	tick = func() {
		now := cx.Now()
		linked := map[string]bool{}
		for _, c := range s.HubHosts.GetUntracked() {
			linked[c.ID] = c.Status == "online"
		}
		for _, h := range visibleRemoteHosts(s.RemoteAgents.GetUntracked(), s.ServerInfo.GetUntracked().ServerID) {
			last := h.Fetched
			if t := s.remoteAgents.tried[h.ID]; t.After(last) {
				last = t
			}
			if h.Hub && linked[h.ID] && now.Sub(last) >= remoteAgentsPoll {
				s.pollRemoteHost(h.ID)
			}
		}
		s.markStaleRemoteHosts(now)
		cx.AfterFunc(remoteAgentsTick, tick)
	}
	cx.AfterFunc(remoteAgentsTick, tick)
}

// markStaleRemoteHosts marks the polled hosts whose last list grew too old.
func (s *AppState) markStaleRemoteHosts(now time.Time) {
	cur := s.RemoteAgents.GetUntracked()
	var next map[string]RemoteHost
	for id, h := range cur {
		if !h.Hub || h.Status != RemoteOnline {
			continue
		}
		if st := remoteHostStatus(true, false, h.Fetched, now); st != h.Status {
			if next == nil {
				next = cloneRemoteHosts(cur)
			}
			h.Status = st
			next[id] = h
		}
	}
	if next != nil {
		s.RemoteAgents.Set(next)
	}
}

func cloneRemoteHosts(m map[string]RemoteHost) map[string]RemoteHost {
	next := make(map[string]RemoteHost, len(m))
	for k, v := range m {
		next[k] = v
	}
	return next
}

// updateRemoteHost replaces host id's entry with what edit makes of it, when the entry exists.
func (s *AppState) updateRemoteHost(id string, edit func(h *RemoteHost)) {
	cur := s.RemoteAgents.GetUntracked()
	h, ok := cur[id]
	if !ok {
		return
	}
	edit(&h)
	next := cloneRemoteHosts(cur)
	next[id] = h
	s.RemoteAgents.Set(next)
}

// pollRemoteHost lists a connected host's workspaces and agents through the active daemon, unless a list of it is already running. A failure marks that host offline and leaves the others alone.
func (s *AppState) pollRemoteHost(id string) {
	cl := s.Client()
	if cl == nil || s.remoteAgents.inFlight[id] {
		return
	}
	s.remoteAgents.inFlight[id] = true
	s.remoteAgents.tried[id] = s.Scope.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), remoteAgentsTimeout)
		defer cancel()
		var workspaces []protocol.Workspace
		var agents []protocol.AgentSnapshot
		err := cl.RouteCall(ctx, id, protocol.MsgFetchWorkspacesReq, map[string]bool{"includeArchived": false}, &workspaces)
		if err == nil {
			err = cl.RouteCall(ctx, id, protocol.MsgFetchAgentsReq, map[string]any{"includeArchived": false}, &agents)
		}
		s.Scope.Post(func() {
			delete(s.remoteAgents.inFlight, id)
			now := s.Scope.Now()
			s.updateRemoteHost(id, func(h *RemoteHost) {
				if err != nil {
					h.Status = RemoteOffline
					return
				}
				h.Workspaces, h.Agents, h.Fetched = workspaces, agents, now
				h.Status = remoteHostStatus(true, false, now, now)
			})
		})
	}()
}

// remoteHostFromSaved is the entry of saved host host, reached through the app's background session cl.
func remoteHostFromSaved(host HostEntry, cl *client.Client) RemoteHost {
	return RemoteHost{ID: host.ID, Name: nonEmptyString(host.Name, host.ID), Color: host.Color, ServerID: cl.ServerInfo().ServerID}
}

// setSavedRemoteHost records the lists of a saved host whose background session just connected.
func (s *AppState) setSavedRemoteHost(h RemoteHost, workspaces []protocol.Workspace, agents []protocol.AgentSnapshot) {
	h.Status, h.Fetched = RemoteOnline, s.Scope.Now()
	h.Workspaces, h.Agents = workspaces, agents
	next := cloneRemoteHosts(s.RemoteAgents.GetUntracked())
	next[h.ID] = h
	s.RemoteAgents.Set(next)
}

// dropRemoteHost forgets a saved host whose background session stopped for good.
func (s *AppState) dropRemoteHost(id string) {
	cur := s.RemoteAgents.GetUntracked()
	if h, ok := cur[id]; !ok || h.Hub {
		return
	}
	next := cloneRemoteHosts(cur)
	delete(next, id)
	s.RemoteAgents.Set(next)
}

// upsertRemoteAgent applies an agent update a background session streamed.
func (s *AppState) upsertRemoteAgent(hostID string, a protocol.AgentSnapshot) {
	s.updateRemoteHost(hostID, func(h *RemoteHost) {
		list := slices.Clone(h.Agents)
		i := slices.IndexFunc(list, func(x protocol.AgentSnapshot) bool { return x.ID == a.ID })
		switch {
		case a.Archived && i >= 0:
			list = slices.Delete(list, i, i+1)
		case a.Archived:
		case i >= 0:
			list[i] = a
		default:
			list = append(list, a)
		}
		h.Agents = list
	})
}

// removeRemoteAgent forgets an agent a background session reported deleted.
func (s *AppState) removeRemoteAgent(hostID, agentID string) {
	s.updateRemoteHost(hostID, func(h *RemoteHost) {
		h.Agents = slices.DeleteFunc(slices.Clone(h.Agents), func(a protocol.AgentSnapshot) bool { return a.ID == agentID })
	})
}

// upsertRemoteWorkspace applies a workspace update a background session streamed; an archived workspace leaves.
func (s *AppState) upsertRemoteWorkspace(hostID string, w protocol.Workspace) {
	s.updateRemoteHost(hostID, func(h *RemoteHost) {
		list := slices.DeleteFunc(slices.Clone(h.Workspaces), func(x protocol.Workspace) bool { return x.ID == w.ID })
		if !w.Archived {
			list = append(list, w)
		}
		h.Workspaces = list
	})
}

// RemoteHosts are the remote hosts the rankings show (tracked), sorted by name.
func (s *AppState) RemoteHosts() []RemoteHost {
	return visibleRemoteHosts(s.RemoteAgents.Get(), s.ServerInfo.Get().ServerID)
}

// RemoteHost returns the remote host with ID id (tracked).
func (s *AppState) RemoteHost(id string) (RemoteHost, bool) {
	h, ok := s.RemoteAgents.Get()[id]
	return h, ok
}

// remoteHostOf is the remote host an action on agent agentID goes to (routeHost), false for the active host's agents.
func (s *AppState) remoteHostOf(agentID string) (RemoteHost, bool) {
	var hosts []RemoteHost
	var local []protocol.AgentSnapshot
	s.Scope.Untrack(func() {
		hosts, local = s.RemoteHosts(), s.Agents.Get()
	})
	id, ok := routeHost(agentID, local, hosts)
	if !ok {
		return RemoteHost{}, false
	}
	return s.RemoteAgents.GetUntracked()[id], true
}

// callRemoteHost sends one request to remote host h and decodes the reply into out: through the active daemon's link (RouteCall) for a connected host, else through the app's background session to it.
func (s *AppState) callRemoteHost(ctx context.Context, h RemoteHost, msgType string, req, out any) error {
	if h.Hub {
		cl := s.Client()
		if cl == nil {
			return errNotConnected
		}
		return cl.RouteCall(ctx, h.ID, msgType, req, out)
	}
	s.hostExt.mu.Lock()
	var cl *client.Client
	if b := s.hostExt.bg[h.ID]; b != nil {
		cl = b.cli
	}
	s.hostExt.mu.Unlock()
	if cl == nil {
		return errNotConnected
	}
	return cl.Call(ctx, msgType, req, out)
}

// routeToRemote sends an agent's permission decision or question answer to the remote host h that runs it, clearing what it answers at once with clear, and lists a polled host again once it is through, as its link streams nothing; a saved host's agents are listed again only when the answer failed.
func (s *AppState) routeToRemote(h RemoteHost, msgType string, req any, clear func(a *protocol.AgentSnapshot), agentID string) {
	s.updateRemoteHost(h.ID, func(rh *RemoteHost) {
		list := slices.Clone(rh.Agents)
		for i := range list {
			if list[i].ID == agentID {
				clear(&list[i])
			}
		}
		rh.Agents = list
	})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), remoteAgentsTimeout)
		defer cancel()
		err := s.callRemoteHost(ctx, h, msgType, req, nil)
		// A saved host's session streams only what changes, so after a failed answer its agents are listed again to bring back what clear took away.
		var agents []protocol.AgentSnapshot
		relisted := err != nil && !h.Hub && s.callRemoteHost(ctx, h, protocol.MsgFetchAgentsReq, map[string]any{"includeArchived": false}, &agents) == nil
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
			}
			if relisted {
				s.updateRemoteHost(h.ID, func(rh *RemoteHost) { rh.Agents = agents })
			}
			if h.Hub {
				s.pollRemoteHost(h.ID)
			}
		})
	}()
}

// OpenRemoteAttention opens remote host hostID's workspace wsID where it waits: it switches the active host to that host, then opens the workspace on the agent that waits (OpenAttention) once the host lists it.
func (s *AppState) OpenRemoteAttention(hostID, wsID string) {
	s.openOnRemoteHost(hostID, wsID, func(id string) { s.OpenAttention(id) })
}

// openOnRemoteHost switches the active host to remote host hostID and runs open on its workspace wsID once the host lists it.
func (s *AppState) openOnRemoteHost(hostID, wsID string, open func(wsID string)) {
	h, ok := s.RemoteAgents.GetUntracked()[hostID]
	if !ok {
		return
	}
	entry, ok := s.remoteHostEntry(h)
	if !ok {
		return
	}
	s.openOnHost(entry, wsID, open)
}

// remoteHostEntry is the host entry the app connects with to switch to remote host h: the saved host's, or one made from the active daemon's connected host.
func (s *AppState) remoteHostEntry(h RemoteHost) (HostEntry, bool) {
	if !h.Hub {
		for _, e := range s.Hosts.GetUntracked() {
			if e.ID == h.ID {
				return e, true
			}
		}
		return HostEntry{}, false
	}
	for _, c := range s.HubHosts.GetUntracked() {
		if c.ID == h.ID {
			return hubHostEntry(c), true
		}
	}
	return HostEntry{}, false
}
