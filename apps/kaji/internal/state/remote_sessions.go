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

// remoteSessionsPoll is how often the sessions of a host the active daemon links to are listed again: its link streams no session updates, so they are fetched through RouteCall.
const remoteSessionsPoll = 12 * time.Second

// remoteSessionsTick is how often the polled hosts are checked for a list that is due, so a host listed out of turn, as after an answer, is listed again remoteSessionsPoll after that.
const remoteSessionsTick = 3 * time.Second

// remoteSessionsStaleAfter is how old a polled host's last list may grow before the host counts as stale.
const remoteSessionsStaleAfter = 3 * remoteSessionsPoll

// remoteSessionsTimeout bounds one list or routed action on a remote host. An answer with files gets longer (remoteAnswerTimeout).
const remoteSessionsTimeout = 8 * time.Second

// remoteAnswerTimeout is how long answer req may take to reach host h. It grows with the files in it, at the rate a daemon gives a slow connection, and those of a polled host cross two links.
func remoteAnswerTimeout(h RemoteHost, req any) time.Duration {
	const slowestBytesPerSecond = 32 << 10
	size := 0
	if q, ok := req.(protocol.QuestionAnswerRequest); ok {
		for _, atts := range q.Attachments {
			for _, a := range atts {
				size += len(a.Data)
			}
		}
	}
	if h.Hub {
		size *= 2
	}
	return remoteSessionsTimeout + time.Duration(size)*time.Second/slowestBytesPerSecond
}

// RemoteHostStatus is how current a remote host's workspaces and sessions are.
type RemoteHostStatus int

const (
	// RemoteOnline is a host whose lists are live: streamed by the app's own session, or polled recently through the active daemon.
	RemoteOnline RemoteHostStatus = iota
	// RemoteStale is a polled host whose last list is older than remoteSessionsStaleAfter while its link is still up.
	RemoteStale
	// RemoteOffline is a host the app cannot reach: its session dropped, its link is down or its last list failed. Its rows keep the last lists, and its actions are off.
	RemoteOffline
)

// RemoteHost is a host other than the active one whose workspaces and sessions Home, the command center's Needs you and the Dock badge rank beside the active host's.
type RemoteHost struct {
	// ID is the saved host's ID (Hosts) or, for Hub, the active daemon's connected-host ID.
	ID    string
	Name  string
	Color string
	// ServerID is the host daemon's serverId, which tells the same host reached both ways apart.
	ServerID string
	// Hub marks a host reached through the active daemon's host link: polled, and acted on through RouteCall. Otherwise the app holds a background session of its own to it, which streams session updates.
	Hub        bool
	Status     RemoteHostStatus
	Workspaces []protocol.Workspace
	Sessions   []protocol.SessionSnapshot
	// Fetched is when the last list arrived.
	Fetched time.Time
	// Lost is when a saved host stopped answering, zero when that is not known.
	Lost time.Time
}

// remoteSessionsState is the bookkeeping of the polls, on the app's clock (Scope.Now); the UI goroutine owns it.
type remoteSessionsState struct {
	inFlight map[string]bool
	// tried is when each host's last list started, so a host whose list failed is tried again remoteSessionsPoll later while its link is up.
	tried map[string]time.Time
	// answers are the answers to each host that the lists from it can lack: those on their way, and those that were through only after the last list was asked for.
	answers map[string][]*remoteAnswer
}

// remoteAnswer is a permission decision or question answer sent to a polled host. clear takes what it answers from a snapshot of session sessionID, and through is set once the host has it.
type remoteAnswer struct {
	sessionID string
	clear     func(a *protocol.SessionSnapshot)
	through   bool
}

// clearIn runs clear on the snapshot of session sessionID in sessions.
func clearIn(sessions []protocol.SessionSnapshot, sessionID string, clear func(a *protocol.SessionSnapshot)) {
	for i := range sessions {
		if sessions[i].ID == sessionID {
			clear(&sessions[i])
		}
	}
}

func (a *remoteAnswer) isThrough() bool { return a.through }

// remoteHostStatus is a polled host's status: offline while its link is down or its last list failed, stale once that list is older than remoteSessionsStaleAfter.
func remoteHostStatus(linkOnline, failed bool, fetched, now time.Time) RemoteHostStatus {
	switch {
	case !linkOnline || failed:
		return RemoteOffline
	case now.Sub(fetched) > remoteSessionsStaleAfter:
		return RemoteStale
	}
	return RemoteOnline
}

// visibleRemoteHosts are the remote hosts the rankings show, sorted by name: a host the active daemon links to and the app also reaches with a session of its own shows once, through the session, which streams, unless only the link is up; a host that is the active daemon itself does not show.
func visibleRemoteHosts(hosts map[string]RemoteHost, self string) []RemoteHost {
	if len(hosts) == 0 {
		return nil
	}
	hasHub, hasDirect := false, false
	for _, h := range hosts {
		if h.Hub {
			hasHub = true
		} else {
			hasDirect = true
		}
		if hasHub && hasDirect {
			break
		}
	}
	var linked, direct map[string]bool
	if hasHub && hasDirect {
		linked = make(map[string]bool, len(hosts))
		for _, h := range hosts {
			if h.Hub && h.Status != RemoteOffline {
				linked[h.ServerID] = true
			}
		}
		direct = make(map[string]bool, len(hosts))
		for _, h := range hosts {
			if !h.Hub && (h.Status != RemoteOffline || !linked[h.ServerID]) {
				direct[h.ServerID] = true
			}
		}
	}
	out := make([]RemoteHost, 0, len(hosts))
	for _, h := range hosts {
		if h.ServerID != "" {
			if h.ServerID == self {
				continue
			}
			if hasHub && hasDirect {
				if h.Hub && direct[h.ServerID] || !h.Hub && !direct[h.ServerID] {
					continue
				}
			}
		}
		out = append(out, h)
	}
	if len(out) > 1 {
		slices.SortFunc(out, func(a, b RemoteHost) int {
			if c := compareFoldASCII(a.Name, b.Name); c != 0 {
				return c
			}
			return strings.Compare(a.ID, b.ID)
		})
	}
	return out
}

type remoteHostsSnapshot struct {
	list []RemoteHost
	byID map[string]int
}

func buildRemoteHostsSnapshot(hosts map[string]RemoteHost, self string) remoteHostsSnapshot {
	list := visibleRemoteHosts(hosts, self)
	if len(list) == 0 {
		return remoteHostsSnapshot{}
	}
	byID := make(map[string]int, len(list))
	for i := range list {
		byID[list[i].ID] = i
	}
	return remoteHostsSnapshot{list: list, byID: byID}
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

// routeHost picks the host an action on session sessionID goes to: the active host when it lists the session, else the remote host that does ("" and false when none does).
func routeHost(sessionID string, local []protocol.SessionSnapshot, remote []RemoteHost) (hostID string, isRemote bool) {
	if slices.ContainsFunc(local, func(a protocol.SessionSnapshot) bool { return a.ID == sessionID }) {
		return "", false
	}
	for _, h := range remote {
		if slices.ContainsFunc(h.Sessions, func(a protocol.SessionSnapshot) bool { return a.ID == sessionID }) {
			return h.ID, true
		}
	}
	return "", false
}

// --- State ---

// initRemoteSessions keeps RemoteSessions' entries for the active daemon's connected hosts in step with HubHosts, and lists those whose link is up every remoteSessionsPoll of the app's clock. The background sessions of the other saved hosts feed their own entries (runBackgroundHost).
func (s *AppState) initRemoteSessions(cx *core.Scope) {
	s.remoteSessions.inFlight, s.remoteSessions.tried = map[string]bool{}, map[string]time.Time{}
	s.remoteSessions.answers = map[string][]*remoteAnswer{}
	cx.Effect(func() {
		hubs := s.HubHosts.Get()
		self := s.ServerInfo.Get().ServerID
		cx.Untrack(func() {
			next, due := syncHubHosts(s.RemoteSessions.Get(), hubs, self)
			s.RemoteSessions.Set(next)
			for _, id := range due {
				s.pollRemoteHost(id)
			}
		})
	})
	var tick func()
	tick = func() {
		now := cx.Now()
		hubs := s.HubHosts.GetUntracked()
		remotes := s.RemoteSessions.GetUntracked()
		if len(hubs) > 0 && len(remotes) > 0 {
			linked := make(map[string]bool, len(hubs))
			for i := range hubs {
				linked[hubs[i].ID] = hubs[i].Status == "online"
			}
			for _, h := range visibleRemoteHosts(remotes, s.ServerInfo.GetUntracked().ServerID) {
				last := h.Fetched
				if t := s.remoteSessions.tried[h.ID]; t.After(last) {
					last = t
				}
				if h.Hub && linked[h.ID] && now.Sub(last) >= remoteSessionsPoll {
					s.pollRemoteHost(h.ID)
				}
			}
		}
		if len(remotes) > 0 {
			s.markStaleRemoteHosts(now)
		}
		cx.AfterFunc(remoteSessionsTick, tick)
	}
	cx.AfterFunc(remoteSessionsTick, tick)
}

// markStaleRemoteHosts marks the polled hosts whose last list grew too old.
func (s *AppState) markStaleRemoteHosts(now time.Time) {
	cur := s.RemoteSessions.GetUntracked()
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
		s.RemoteSessions.Set(next)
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
	cur := s.RemoteSessions.GetUntracked()
	h, ok := cur[id]
	if !ok {
		return
	}
	edit(&h)
	next := cloneRemoteHosts(cur)
	next[id] = h
	s.RemoteSessions.Set(next)
}

// pollRemoteHost lists a connected host's workspaces and sessions through the active daemon, unless a list of it is already running. A failure marks that host offline and leaves the others alone.
func (s *AppState) pollRemoteHost(id string) {
	cl := s.Client()
	if cl == nil || s.remoteSessions.inFlight[id] {
		return
	}
	s.remoteSessions.inFlight[id] = true
	s.remoteSessions.tried[id] = s.Scope.Now()
	known := slices.Clone(s.remoteSessions.answers[id])
	known = slices.DeleteFunc(known, func(a *remoteAnswer) bool { return !a.through })
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), remoteSessionsTimeout)
		defer cancel()
		var workspaces []protocol.Workspace
		var sessions []protocol.SessionSnapshot
		err := cl.RouteCall(ctx, id, protocol.MsgFetchWorkspacesReq, map[string]bool{"includeArchived": false}, &workspaces)
		if err == nil {
			err = cl.RouteCall(ctx, id, protocol.MsgFetchSessionsReq, map[string]any{"includeArchived": false}, &sessions)
		}
		s.Scope.Post(func() {
			delete(s.remoteSessions.inFlight, id)
			answers := s.remoteSessions.answers[id]
			if err != nil && slices.ContainsFunc(answers, func(a *remoteAnswer) bool { return !a.through }) {
				// The files of an answer on its way can hold up the list. The host is listed again when it is through.
				return
			}
			if err == nil {
				answers = slices.DeleteFunc(answers, func(a *remoteAnswer) bool { return slices.Contains(known, a) })
				s.remoteSessions.answers[id] = answers
				for _, a := range answers {
					clearIn(sessions, a.sessionID, a.clear)
				}
			}
			now := s.Scope.Now()
			s.updateRemoteHost(id, func(h *RemoteHost) {
				if err != nil {
					h.Status = RemoteOffline
					return
				}
				h.Workspaces, h.Sessions, h.Fetched = workspaces, sessions, now
				h.Status = remoteHostStatus(true, false, now, now)
			})
			if err == nil && slices.ContainsFunc(answers, (*remoteAnswer).isThrough) {
				s.pollRemoteHost(id)
			}
		})
	}()
}

// remoteHostFromSaved is the entry of saved host host, reached through the app's background session cl.
func remoteHostFromSaved(host HostEntry, cl *client.Client) RemoteHost {
	return RemoteHost{ID: host.ID, Name: nonEmptyString(host.Name, host.ID), Color: host.Color, ServerID: cl.ServerInfo().ServerID}
}

// setSavedRemoteHost records the lists of a saved host whose background session just connected.
func (s *AppState) setSavedRemoteHost(h RemoteHost, workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot) {
	h.Status, h.Fetched = RemoteOnline, s.Scope.Now()
	h.Workspaces, h.Sessions = workspaces, sessions
	next := cloneRemoteHosts(s.RemoteSessions.GetUntracked())
	next[h.ID] = h
	s.RemoteSessions.Set(next)
}

// dropRemoteHost forgets a saved host whose background session stopped for good.
func (s *AppState) dropRemoteHost(id string) {
	cur := s.RemoteSessions.GetUntracked()
	if h, ok := cur[id]; !ok || h.Hub {
		return
	}
	next := cloneRemoteHosts(cur)
	delete(next, id)
	s.RemoteSessions.Set(next)
}

// upsertRemoteSession applies a session update a background session streamed.
func (s *AppState) upsertRemoteSession(hostID string, a protocol.SessionSnapshot) {
	s.updateRemoteHost(hostID, func(h *RemoteHost) {
		list := slices.Clone(h.Sessions)
		i := slices.IndexFunc(list, func(x protocol.SessionSnapshot) bool { return x.ID == a.ID })
		switch {
		case a.Archived && i >= 0:
			list = slices.Delete(list, i, i+1)
		case a.Archived:
		case i >= 0:
			list[i] = a
		default:
			list = append(list, a)
		}
		h.Sessions = list
	})
}

// removeRemoteSession forgets a session a background session reported deleted.
func (s *AppState) removeRemoteSession(hostID, sessionID string) {
	s.updateRemoteHost(hostID, func(h *RemoteHost) {
		h.Sessions = slices.DeleteFunc(slices.Clone(h.Sessions), func(a protocol.SessionSnapshot) bool { return a.ID == sessionID })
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
	if s.remoteHostsMemo != nil {
		return s.remoteHostsMemo.Get().list
	}
	return visibleRemoteHosts(s.RemoteSessions.Get(), s.ServerInfo.Get().ServerID)
}

// RemoteHostName returns the display name of visible remote host id, falling back to id (tracked).
func (s *AppState) RemoteHostName(id string) string {
	if id == "" {
		return ""
	}
	if s.remoteHostsMemo != nil {
		snap := s.remoteHostsMemo.Get()
		if idx, ok := snap.byID[id]; ok {
			if name := snap.list[idx].Name; name != "" {
				return name
			}
		}
		return id
	}
	for _, h := range s.RemoteHosts() {
		if h.ID == id {
			if h.Name != "" {
				return h.Name
			}
			return id
		}
	}
	return id
}

// RemoteHost returns the remote host with ID id (tracked).
func (s *AppState) RemoteHost(id string) (RemoteHost, bool) {
	h, ok := s.RemoteSessions.Get()[id]
	return h, ok
}

// remoteHostOf is the remote host an action on session sessionID goes to (routeHost), false for the active host's sessions.
func (s *AppState) remoteHostOf(sessionID string) (RemoteHost, bool) {
	var hosts []RemoteHost
	var local []protocol.SessionSnapshot
	s.Scope.Untrack(func() {
		hosts, local = s.RemoteHosts(), s.Sessions.Get()
	})
	id, ok := routeHost(sessionID, local, hosts)
	if !ok {
		return RemoteHost{}, false
	}
	return s.RemoteSessions.GetUntracked()[id], true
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
	cl := s.backgroundClient(h.ID)
	if cl == nil {
		return errNotConnected
	}
	return cl.Call(ctx, msgType, req, out)
}

// routeToRemote sends a session's permission decision or question answer to the remote host h that runs it, clearing what it answers at once with clear, and lists a polled host again once it is through, as its link streams nothing; a saved host's sessions are listed again only when the answer failed. failed, if set, runs when it did.
func (s *AppState) routeToRemote(h RemoteHost, msgType string, req any, clear func(a *protocol.SessionSnapshot), sessionID string, failed func()) {
	s.updateRemoteHost(h.ID, func(rh *RemoteHost) {
		rh.Sessions = slices.Clone(rh.Sessions)
		clearIn(rh.Sessions, sessionID, clear)
	})
	answer := &remoteAnswer{sessionID: sessionID, clear: clear}
	if h.Hub {
		s.remoteSessions.answers[h.ID] = append(s.remoteSessions.answers[h.ID], answer)
	}
	go func() {
		answerCtx, cancel := context.WithTimeout(context.Background(), remoteAnswerTimeout(h, req))
		defer cancel()
		err := s.callRemoteHost(answerCtx, h, msgType, req, nil)
		ctx, cancel := context.WithTimeout(context.Background(), remoteSessionsTimeout)
		defer cancel()
		// A saved host's session streams only what changes, so after a failed answer its sessions are listed again to bring back what clear took away.
		var sessions []protocol.SessionSnapshot
		relisted := err != nil && !h.Hub && s.callRemoteHost(ctx, h, protocol.MsgFetchSessionsReq, map[string]any{"includeArchived": false}, &sessions) == nil
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				if failed != nil {
					failed()
				}
			}
			if relisted {
				s.updateRemoteHost(h.ID, func(rh *RemoteHost) { rh.Sessions = sessions })
			}
			if h.Hub {
				answer.through = true
				if err != nil {
					s.remoteSessions.answers[h.ID] = slices.DeleteFunc(s.remoteSessions.answers[h.ID], func(a *remoteAnswer) bool { return a == answer })
				}
				s.pollRemoteHost(h.ID)
			}
		})
	}()
}

// OpenRemoteAttention opens remote host hostID's workspace wsID where it waits: it switches the active host to that host, then opens the workspace on the session that waits (OpenAttention) once the host lists it.
func (s *AppState) OpenRemoteAttention(hostID, wsID string) {
	s.openOnRemoteHost(hostID, wsID, func(id string) { s.OpenAttention(id) })
}

// openOnRemoteHost switches the active host to remote host hostID and runs open on its workspace wsID once the host lists it.
func (s *AppState) openOnRemoteHost(hostID, wsID string, open func(wsID string)) {
	h, ok := s.RemoteSessions.GetUntracked()[hostID]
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
