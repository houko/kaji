package state

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// deviceName is the name this app reports to daemons in its hello, shown in their connected-devices list; KAJI_DEVICE_NAME overrides the hostname.
func deviceName() string {
	if n := strings.TrimSpace(os.Getenv("KAJI_DEVICE_NAME")); n != "" {
		return n
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		return strings.TrimSuffix(h, ".local")
	}
	return "Kaji"
}

// HostTransportSSH marks a host reached through the system ssh client (Paseo transportType "ssh").
const HostTransportSSH = "ssh"

// HostWorkspace is a workspace of a saved host other than the active one, shown in the sidebar with that host's badge (Paseo use-host-badges / aggregated workspaces).
type HostWorkspace struct {
	HostID    string
	HostName  string
	HostColor string
	// ServerID is the host daemon's serverId, which names it among the local daemon's connected hosts.
	ServerID  string
	Workspace protocol.Workspace
}

// HostGroup is a saved host other than the active one with its workspaces, as the sidebar shows it.
type HostGroup struct {
	ID, Name, Color string
	// Offline says that the host is out of reach; its workspaces are the last ones it listed.
	Offline    bool
	Workspaces []HostWorkspace
}

// hostGroupsOpen is how many other hosts the sidebar opens the groups of by itself. With more, they would push each other and the active host's workspaces out of view.
const hostGroupsOpen = 2

// HostFolded reports whether the sidebar shows only the name of host id's group (tracked): as the user left it, else when there are more than hostGroupsOpen, unless the list is filtered, which leaves only what matches.
func (sh *ShellUIState) HostFolded(id string) bool {
	for _, k := range sh.CollapsedSections.Get() {
		switch k {
		case "host:" + id:
			return true
		case "host-open:" + id:
			return false
		}
	}
	others := 0
	for _, h := range sh.app.Hosts.Get() {
		if h.ID != sh.app.ActiveHostID.Get() {
			others++
		}
	}
	return others > hostGroupsOpen && sh.app.SidebarFilter.Get() == ""
}

// ToggleHost folds or opens host id's group and remembers it across launches.
func (sh *ShellUIState) ToggleHost(id string) {
	next := "host:" + id
	sh.app.Scope.Untrack(func() {
		if sh.HostFolded(id) {
			next = "host-open:" + id
		}
	})
	_ = sh.CollapsedSections.Update(func(list []string) []string {
		list = slices.DeleteFunc(slices.Clone(list), func(k string) bool { return k == "host:"+id || k == "host-open:"+id })
		return append(list, next)
	})
}

// OtherHosts are the saved hosts besides the active one, by name, with the workspaces query leaves of each (tracked). A host in reach is there without workspaces too, so that one can start on it, but not while query narrows the list.
func (s *AppState) OtherHosts(query string) []HostGroup {
	sessions := s.RemoteSessions.Get()
	matcher := NewSearchMatcher(query)
	all := s.RemoteWorkspaces.Get()
	var out []HostGroup
	index := map[string]int{}
	for i := range all {
		hw := &all[i]
		if !matcher.Empty() && !matcher.Matches3(hw.Workspace.Title, hw.Workspace.Branch, hw.HostName) {
			continue
		}
		at, ok := index[hw.HostID]
		if !ok {
			at = len(out)
			index[hw.HostID] = at
			out = append(out, HostGroup{ID: hw.HostID, Name: hw.HostName, Color: hw.HostColor, Offline: sessions[hw.HostID].Status == RemoteOffline})
		}
		out[at].Workspaces = append(out[at].Workspaces, *hw)
	}
	if matcher.Empty() {
		for _, h := range s.RemoteHosts() {
			if _, ok := index[h.ID]; !ok && !h.Hub && h.Status != RemoteOffline {
				out = append(out, HostGroup{ID: h.ID, Name: h.Name, Color: h.Color})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b HostGroup) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.ID, b.ID))
	})
	return out
}

// MultiHost reports whether the app knows another host besides the active one (tracked).
func (s *AppState) MultiHost() bool { return len(s.Hosts.Get()) > 1 || len(s.HubHosts.Get()) > 0 }

// HostWorkspaceAttention is the attention kind of another host's workspace, as WorkspaceAttentionKind is of the active host's, and whether that host is out of reach, which leaves the kind at what it last was (tracked).
func (s *AppState) HostWorkspaceAttention(hw HostWorkspace) (kind AttentionKind, offline bool) {
	h := s.RemoteSessions.Get()[hw.HostID]
	kind, _, _ = WorkspaceAttention(hw.Workspace, h.Sessions, time.Now())
	return kind, h.Status == RemoteOffline
}

// sshProxy is a running SSH endpoint for one host; the desktop build uses pkg/sshtunnel.
type sshProxy interface {
	URL() string
	FailureDetail() string
	Close()
}

type backgroundHost struct {
	host   HostEntry
	cancel context.CancelFunc
	// cli is the live session while connected; hostExtState.mu guards it.
	cli *client.Client
	// wake ends the wait for the next dial.
	wake chan struct{}
}

// hostExtState holds connection resources that live outside the active-host client: SSH proxies and background sessions of the other saved hosts.
type hostExtState struct {
	mu  sync.Mutex
	ssh map[string]sshProxy
	bg  map[string]*backgroundHost
	// setups holds the running and finished setups by SSH target (host_upgrade.go).
	setups map[string]*hostSetup
}

// sshTarget returns the validated SSH target of a host.
func (h HostEntry) sshTarget() sshtunnel.Target {
	return sshtunnel.Target{Host: h.SSHTarget, SSHPort: h.SSHPort, DaemonPort: h.DaemonPort}
}

// hostKey identifies a host's connection configuration; a change restarts its background session. It also names the keychain entry of the host's credential, so the empty third part, once the relay address, has to stay.
func hostKey(h HostEntry) string {
	return strings.Join([]string{h.URL, h.Token, "", h.PubKey, h.Transport, h.SSHTarget, fmt.Sprint(h.SSHPort), fmt.Sprint(h.DaemonPort)}, "|")
}

// errHostNeedsPairing reports a saved host that was only reachable through the relay Kaji no longer has.
var errHostNeedsPairing = errors.New("host has no address; pair it again over Tailscale")

func (h HostEntry) needsPairing() bool {
	return h.URL == "" && !h.IsLocal && h.Transport != HostTransportSSH
}

// lacksTunnelPassword reports an AnyTLS host whose password the keychain no longer has.
func (h HostEntry) lacksTunnelPassword() bool {
	return h.Transport == HostTransportAnyTLS && h.TunnelPassword == ""
}

// canReconnect reports whether h can be dialed without the user: it has an address and the credential its pairing stored.
func (h HostEntry) canReconnect() bool {
	return !h.needsPairing() && !h.lacksTunnelPassword() && (h.Token != "" || !h.HasCredential && h.Transport != protocol.SessionTransportTailscale)
}

// listedInBackground reports whether a background session keeps h listed while another host is active. Only the foreground connection may exchange an invitation for a durable device credential.
func (h HostEntry) listedInBackground() bool {
	return h.URL != "" && h.canReconnect() && !strings.HasPrefix(h.Token, protocol.InvitationTokenPrefix)
}

// ActiveHostNeedsPairing reports whether only pairing the current host again brings it back: it has no address left to dial, its credential is gone, or it no longer takes it (tracked).
func (s *AppState) ActiveHostNeedsPairing() bool {
	id := s.ActiveHostID.Get()
	if id != "" && s.RefusedHostID.Get() == id {
		return true
	}
	for _, h := range s.Hosts.Get() {
		if h.ID == id {
			return h.needsPairing() || h.lacksTunnelPassword() || h.HasCredential && h.Token == "" && h.Transport != HostTransportSSH
		}
	}
	return false
}

// decodeSavedHosts reads the persisted hosts. A host paired through the former relay kept the relay's address as its own, which must never be dialed: it would hand the host's credential to the relay.
func decodeSavedHosts(raw string) []HostEntry {
	var saved []struct {
		HostEntry
		RelayURL string `json:"relayUrl"`
	}
	if json.Unmarshal([]byte(raw), &saved) != nil {
		return nil
	}
	hosts := make([]HostEntry, 0, len(saved))
	for _, h := range saved {
		if h.RelayURL != "" && h.URL == h.RelayURL {
			h.URL = ""
		}
		hosts = append(hosts, h.HostEntry)
	}
	return hosts
}

// resolveDialURL returns the WebSocket URL for a host, starting its SSH proxy when the host uses SSH.
func (s *AppState) resolveDialURL(host HostEntry) (string, error) {
	if host.Transport != HostTransportSSH {
		if host.needsPairing() {
			return "", errHostNeedsPairing
		}
		return host.dialURL()
	}
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	if s.hostExt.ssh == nil {
		s.hostExt.ssh = make(map[string]sshProxy)
	}
	if p := s.hostExt.ssh[host.ID]; p != nil {
		return p.URL(), nil
	}
	p, err := startSSHProxy(host.sshTarget())
	if err != nil {
		return "", err
	}
	s.hostExt.ssh[host.ID] = p
	return p.URL(), nil
}

// sshFailure enriches a connect error with the ssh client's own explanation.
func (s *AppState) sshFailure(host HostEntry, err error) error {
	if host.Transport != HostTransportSSH || err == nil {
		return err
	}
	s.hostExt.mu.Lock()
	p := s.hostExt.ssh[host.ID]
	s.hostExt.mu.Unlock()
	if p != nil {
		if detail := p.FailureDetail(); detail != "" {
			return fmt.Errorf("ssh %s: %s", host.SSHTarget, detail)
		}
	}
	return err
}

func (s *AppState) closeSSHProxy(hostID string) {
	s.hostExt.mu.Lock()
	p := s.hostExt.ssh[hostID]
	delete(s.hostExt.ssh, hostID)
	s.hostExt.mu.Unlock()
	if p != nil {
		p.Close()
	}
}

func (s *AppState) shutdownHostExt() {
	s.hostExt.mu.Lock()
	proxies := s.hostExt.ssh
	bgs := s.hostExt.bg
	s.hostExt.ssh = nil
	s.hostExt.bg = nil
	s.hostExt.mu.Unlock()
	for _, b := range bgs {
		b.cancel()
	}
	for _, p := range proxies {
		p.Close()
	}
}

// AddSSHHost saves a host reached over SSH, one that is saved already only once, and connects to it; password is the remote daemon's password (sent verbatim as the auth token, as the daemon compares it), not an SSH login password, since the SSH leg uses the system client's keys and agent.
func (s *AppState) AddSSHHost(name, target string, sshPort, daemonPort int, password string) error {
	t, err := sshtunnel.ParseURI(target)
	if err != nil {
		return err
	}
	if sshPort != 0 {
		t.SSHPort = sshPort
	}
	if daemonPort != 0 {
		t.DaemonPort = daemonPort
	}
	if t, err = t.Normalize(); err != nil {
		return err
	}
	named := strings.TrimSpace(name) != ""
	if !named {
		name = t.Host
	}
	host := HostEntry{
		ID:         "host-" + uuid.NewString()[:8],
		Name:       strings.TrimSpace(name),
		URL:        t.URI(),
		Token:      password,
		Color:      "amber",
		Transport:  HostTransportSSH,
		SSHTarget:  t.Host,
		SSHPort:    t.SSHPort,
		DaemonPort: t.DaemonPort,
	}
	hosts := s.Hosts.GetUntracked()
	if i := slices.IndexFunc(hosts, func(h HostEntry) bool { return h.Transport == HostTransportSSH && h.sshTarget() == t }); i >= 0 {
		known := hosts[i]
		if named {
			known.Name = host.Name
		}
		if password != "" {
			known.Token, known.HasCredential = password, false
		}
		host = known
	}
	s.saveAndConnectHost(host)
	return nil
}

// afterHostConnected runs once the active host is connected: it observes connected clients, loads the host's keep-awake status and busy report and refreshes the background sessions of the other saved hosts.
func (s *AppState) afterHostConnected(cl *client.Client) {
	s.refreshKeepAwake(cl)
	s.refreshDaemonBusy(cl)
	s.refreshScheduleRuntime(cl)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if snap, err := cl.ListConnectedClients(ctx, false, true); err == nil {
			s.Scope.Post(func() { s.ConnectedClients.Set(snap.Sessions) })
		}
		s.Shell.refreshChangeRequestWatches(ctx)
	}()
	s.Scope.Post(s.SyncBackgroundHosts)
	s.Scope.Post(s.Mirror.Refresh)
	s.Resources.loadPressure(cl)
	s.RemoteDesktop.afterConnect(cl)
	s.StudioCompany.load(cl)
}

// handleHostExtEvent receives push events without a dedicated client handler.
func (s *AppState) handleHostExtEvent(sm protocol.SessionMessage) {
	switch sm.Type {
	case protocol.MsgDaemonClientsChanged:
		var snap protocol.ConnectedClientsSnapshot
		if json.Unmarshal(sm.Data, &snap) == nil {
			s.Scope.Post(func() { s.ConnectedClients.Set(snap.Sessions) })
		}
	case protocol.MsgHubHostsChanged:
		var hosts []protocol.ConnectedHost
		if json.Unmarshal(sm.Data, &hosts) == nil {
			s.Scope.Post(func() {
				s.HubHosts.Set(hosts)
				if s.ActiveHostID.GetUntracked() == localHostID {
					s.Mirror.Hosts.Set(hosts)
				}
			})
		}
	case protocol.MsgMirrorChanged:
		s.Scope.Post(func() {
			if s.ActiveHostID.GetUntracked() == localHostID {
				s.Mirror.handleLocalEvent(sm)
			}
		})
	case protocol.MsgTunnelExposureChanged:
		s.RefreshTunnelsAndHub()
	case protocol.MsgStudioProfileEvent:
		s.StudioCompany.handleEvent(sm.Data)
	case protocol.MsgKeepAwakeChanged:
		s.handleKeepAwakeChanged(sm.Data)
	case protocol.MsgDaemonBusyChanged:
		s.handleDaemonBusyChanged(sm.Data)
	case protocol.MsgScheduleRuntimeSnapshot:
		s.handleScheduleRuntime(sm.Data)
	case protocol.MsgAgentWorkerEvent:
		s.handleAgentWorker(sm.Data)
	case protocol.MsgSessionPRRefsEvent:
		var update protocol.SessionPRRefsUpdate
		if json.Unmarshal(sm.Data, &update) == nil {
			s.Scope.Post(func() { s.applySessionPRRefs(update) })
		}
	case protocol.MsgChangeRequestWatchesEvent:
		var watches []protocol.ChangeRequestWatch
		if json.Unmarshal(sm.Data, &watches) == nil {
			s.Scope.Post(func() { s.Shell.ChangeRequestWatches.Set(watches) })
		}
	case protocol.MsgBoardChangedEvent:
		var ev protocol.BoardChanged
		if json.Unmarshal(sm.Data, &ev) == nil {
			s.Scope.Post(func() { s.Boards.apply(ev) })
		}
	case protocol.MsgReviewNotesEvent:
		var update protocol.ReviewNotesUpdate
		if json.Unmarshal(sm.Data, &update) == nil {
			s.Scope.Post(func() { s.ReviewNotes.apply(update) })
		}
	case protocol.MsgReviewUpdatedEvent:
		var run protocol.ReviewRun
		if json.Unmarshal(sm.Data, &run) == nil {
			s.Scope.Post(func() { s.Reviews.apply(run) })
		}
	case protocol.MsgPromptsChangedEvent:
		s.Scope.Post(s.Prompts.Refresh)
	case protocol.MsgRulesChangedEvent:
		s.Scope.Post(s.LoadRules)
	case protocol.MsgRemoteDesktopSessionsEvent:
		var st protocol.RemoteDesktopStatus
		if json.Unmarshal(sm.Data, &st) == nil {
			s.Scope.Post(func() { s.RemoteDesktop.applySessionsEvent(st) })
		}
	case protocol.MsgCanvasFrameEvent:
		s.applyCanvasFrame(sm)
	case protocol.MsgHostPressureEvent:
		var ev protocol.HostPressureEvent
		if json.Unmarshal(sm.Data, &ev) == nil {
			s.Scope.Post(func() { s.Resources.applyPressureEvent(ev) })
		}
	case protocol.MsgSessionMoveProgress:
		var snap protocol.SessionMoveSnapshot
		if json.Unmarshal(sm.Data, &snap) == nil {
			s.Scope.Post(func() { s.SessionMove.applyProgress(snap) })
		}
	}
}

// DisconnectClient closes another session on the active daemon.
func (s *AppState) DisconnectClient(sessionID string) {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.DisconnectClient(ctx, protocol.DisconnectClientRequest{SessionID: sessionID}); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
		}
	}()
}

// swapHostLists gives the lists and the selection to host id, "" for none, which is about to become the active one: until it answers they hold what its background session read last. What the active host listed stays in reach among the other hosts, when a background session goes on listing it.
func (s *AppState) swapHostLists(id string) {
	active, next := s.ActiveHostID.GetUntracked(), s.RemoteSessions.GetUntracked()[id]
	from, saved := s.savedHost(active)
	left := RemoteHost{ID: from.ID, Name: nonEmptyString(from.Name, from.ID), Color: from.Color, ServerID: s.ServerInfo.GetUntracked().ServerID, Status: RemoteOffline, Lost: s.LostAt.GetUntracked()}
	if s.ConnStatus.GetUntracked() == "connected" {
		left.Lost = s.Scope.Now()
	}
	left.Workspaces = slices.DeleteFunc(slices.Clone(s.Workspaces.GetUntracked()), func(w protocol.Workspace) bool { return w.Archived })
	left.Sessions = slices.DeleteFunc(slices.Clone(s.Sessions.GetUntracked()), func(a protocol.SessionSnapshot) bool { return a.Archived })

	s.leaveWorkspace()
	// Clones, as an update changes the list of the active host in place.
	s.Workspaces.Set(slices.Clone(next.Workspaces))
	s.Sessions.Set(slices.Clone(next.Sessions))
	s.Labels.Set(nil)
	s.Schedules.Set(nil)
	s.Terminals.Set(nil)
	s.Bots.StudioItems.Set(nil)
	// The connected hosts belong to the daemon the app leaves; the new one lists its own once connected.
	s.HubHosts.Set(nil)
	// With the server ID of the host the app leaves, that one would not count among the other hosts.
	s.ServerInfo.Set(protocol.ServerInfoPayload{})
	s.tsync.switchHost(active, id)

	if saved && from.listedInBackground() && len(left.Workspaces) > 0 {
		s.setHostWorkspaces(from.ID, from, left.Workspaces)
		hosts := cloneRemoteHosts(s.RemoteSessions.GetUntracked())
		hosts[from.ID] = left
		s.RemoteSessions.Set(hosts)
	}
}

// SyncBackgroundHosts keeps one session open to every saved host except the active one, so their workspaces stay listed and live (runs on the UI goroutine).
func (s *AppState) SyncBackgroundHosts() {
	active := s.ActiveHostID.GetUntracked()
	want := make(map[string]HostEntry)
	for _, h := range s.Hosts.GetUntracked() {
		if h.ID != active && h.listedInBackground() {
			want[h.ID] = h
		}
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return
	}
	s.hostExt.mu.Lock()
	if s.hostExt.bg == nil {
		s.hostExt.bg = make(map[string]*backgroundHost)
	}
	var stopped, started []string
	for id, b := range s.hostExt.bg {
		h, ok := want[id]
		if !ok || hostKey(h) != hostKey(b.host) || h.TunnelPassword != b.host.TunnelPassword || h.Name != b.host.Name {
			b.cancel()
			delete(s.hostExt.bg, id)
			stopped = append(stopped, id)
		}
	}
	for id, h := range want {
		if _, ok := s.hostExt.bg[id]; ok {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		b := &backgroundHost{host: h, cancel: cancel, wake: make(chan struct{}, 1)}
		s.hostExt.bg[id] = b
		started = append(started, id)
		go s.runBackgroundHost(ctx, h, b.wake)
	}
	s.hostExt.mu.Unlock()
	for _, id := range stopped {
		if _, still := want[id]; !still {
			s.setHostWorkspaces(id, HostEntry{}, nil)
			s.setHostDialing(id, false)
		}
	}
	for _, id := range started {
		s.setHostDialing(id, true)
	}
}

// setHostDialing records whether the first dial of saved host id's background session is still under way.
func (s *AppState) setHostDialing(id string, dialing bool) {
	cur := s.DialingHosts.GetUntracked()
	if cur[id] == dialing {
		return
	}
	next := map[string]bool{}
	maps.Copy(next, cur)
	if dialing {
		next[id] = true
	} else {
		delete(next, id)
	}
	s.DialingHosts.Set(next)
}

// hostUnreached records that saved host id does not answer its background session. Its rows stay, greyed and without actions, until the session is back.
func (s *AppState) hostUnreached(id string) {
	s.setHostDialing(id, false)
	if h, ok := s.RemoteSessions.GetUntracked()[id]; !ok || h.Hub || h.Status == RemoteOffline {
		return
	}
	s.updateRemoteHost(id, func(h *RemoteHost) { h.Status, h.Lost = RemoteOffline, s.Scope.Now() })
}

// runBackgroundHost keeps a session with host open until SyncBackgroundHosts, which also drops the host's rows, ends it.
func (s *AppState) runBackgroundHost(ctx context.Context, host HostEntry, wake <-chan struct{}) {
	// The host can be the active one, or have another session, by the time a post of an ended session runs.
	post := func(fn func()) {
		s.Scope.Post(func() {
			if ctx.Err() == nil {
				fn()
			}
		})
	}
	attempt := 0
	for ctx.Err() == nil {
		dialURL, err := s.resolveDialURL(host)
		var cl *client.Client
		disconnected := make(chan struct{})
		var once sync.Once
		if err == nil {
			cl = client.New(client.Options{
				URL:        dialURL,
				ClientType: protocol.ClientDesktop,
				AuthToken:  s.authTokenFor(host, dialURL),
				Dialer:     s.tailnetDialer(host),
				ClientName: deviceName(),
				Platform:   runtime.GOOS,
			}, client.EventHandlers{
				OnWorkspaceUpdate: func(w protocol.Workspace) {
					post(func() {
						s.upsertHostWorkspace(host, w)
						s.upsertRemoteWorkspace(host.ID, w)
					})
				},
				// The session streams the host's sessions, which Home ranks beside the active host's (RemoteSessions).
				OnSessionUpdate: func(a protocol.SessionSnapshot) {
					post(func() { s.upsertRemoteSession(host.ID, a) })
				},
				OnSessionDeleted: func(id string) {
					post(func() { s.removeRemoteSession(host.ID, id) })
				},
				OnEvent: func(sm protocol.SessionMessage) {
					// Mirrors live on the local daemon, which is a background host while another one is active.
					if host.ID == localHostID {
						s.Scope.Post(func() { s.Mirror.handleLocalEvent(sm) })
					}
				},
				OnDisconnect: func(error) { once.Do(func() { close(disconnected) }) },
			})
			cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err = cl.Connect(cctx)
			cancel()
			s.upgradeHost(host, cl, err)
		}
		if err == nil {
			lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			list, lerr := cl.ListWorkspaces(lctx, false)
			var sessions []protocol.SessionSnapshot
			if lerr == nil {
				sessions, lerr = cl.ListSessions(lctx, "", false)
			}
			cancel()
			if lerr == nil {
				attempt = 0
				s.setBackgroundClient(host.ID, cl, true)
				remote := remoteHostFromSaved(host, cl)
				post(func() {
					s.setHostWorkspaces(host.ID, host, list)
					s.setSavedRemoteHost(remote, list, sessions)
					s.setHostDialing(host.ID, false)
					s.Outbox.Flush(host.ID)
				})
				if host.ID == localHostID {
					s.Scope.Post(func() { s.Mirror.load(cl) })
				}
				select {
				case <-ctx.Done():
				case <-disconnected:
				}
				s.setBackgroundClient(host.ID, cl, false)
			}
			_ = cl.Close()
		}
		post(func() { s.hostUnreached(host.ID) })
		attempt++
		delay := time.Duration(min(attempt, 30)) * time.Second
		select {
		case <-ctx.Done():
			return
		case <-wake:
			attempt = 0
		case <-time.After(delay):
		}
	}
}

// setBackgroundClient records the live session of a background host, or forgets it once it drops; a replaced host entry keeps its own session.
func (s *AppState) setBackgroundClient(hostID string, cl *client.Client, live bool) {
	s.hostExt.mu.Lock()
	if b := s.hostExt.bg[hostID]; b != nil {
		switch {
		case live:
			b.cli = cl
		case b.cli == cl:
			b.cli = nil
		}
	}
	s.hostExt.mu.Unlock()
}

// backgroundClient is the live session of background host id, nil while it is not connected.
func (s *AppState) backgroundClient(id string) *client.Client {
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	if b := s.hostExt.bg[id]; b != nil {
		return b.cli
	}
	return nil
}

// hostClient is the connection to saved host id, as the active host or in the background, nil while there is none.
func (s *AppState) hostClient(id string) *client.Client {
	if cl := s.clientOf(id); cl != nil {
		return cl
	}
	return s.backgroundClient(id)
}

// backgroundServerID returns the serverId of a background host's live session, "" while it is not connected.
func (s *AppState) backgroundServerID(hostID string) string {
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	if b := s.hostExt.bg[hostID]; b != nil && b.cli != nil {
		return b.cli.ServerInfo().ServerID
	}
	return ""
}

func sortHostWorkspaces(list []HostWorkspace) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].HostName != list[j].HostName {
			return list[i].HostName < list[j].HostName
		}
		return list[i].Workspace.UpdatedAt.After(list[j].Workspace.UpdatedAt)
	})
}

// setHostWorkspaces replaces one host's entries in RemoteWorkspaces; a nil list removes them, and the host's RemoteSessions entry with them.
func (s *AppState) setHostWorkspaces(hostID string, host HostEntry, list []protocol.Workspace) {
	if list == nil {
		s.dropRemoteHost(hostID)
	}
	serverID := s.backgroundServerID(hostID)
	cur := s.RemoteWorkspaces.GetUntracked()
	next := make([]HostWorkspace, 0, len(cur)+len(list))
	for _, hw := range cur {
		if hw.HostID != hostID {
			next = append(next, hw)
		}
	}
	for _, w := range list {
		if w.Archived {
			continue
		}
		next = append(next, HostWorkspace{HostID: hostID, HostName: host.Name, HostColor: host.Color, ServerID: serverID, Workspace: w})
	}
	sortHostWorkspaces(next)
	s.RemoteWorkspaces.Set(next)
}

func (s *AppState) upsertHostWorkspace(host HostEntry, w protocol.Workspace) {
	cur := s.RemoteWorkspaces.GetUntracked()
	next := make([]HostWorkspace, 0, len(cur)+1)
	for _, hw := range cur {
		if hw.HostID == host.ID && hw.Workspace.ID == w.ID {
			continue
		}
		next = append(next, hw)
	}
	if !w.Archived {
		next = append(next, HostWorkspace{HostID: host.ID, HostName: host.Name, HostColor: host.Color, ServerID: s.backgroundServerID(host.ID), Workspace: w})
	}
	sortHostWorkspaces(next)
	s.RemoteWorkspaces.Set(next)
}

// OpenHostWorkspace switches the active host to hw's host and selects the workspace once it is hydrated.
func (s *AppState) OpenHostWorkspace(hw HostWorkspace) {
	if host, ok := s.savedHost(hw.HostID); ok {
		s.openOnHost(host, hw.Workspace.ID, s.SelectWorkspace)
	}
}

// NewWorkspaceOnHost switches the active host to the saved host id and opens what starts a workspace, for that host, once it is connected.
func (s *AppState) NewWorkspaceOnHost(id string) {
	host, ok := s.savedHost(id)
	if !ok {
		return
	}
	s.switchHost(host, func() bool {
		if s.ActiveHostID.GetUntracked() != id || s.ConnStatus.GetUntracked() != "connected" {
			return false
		}
		if s.CompactLayout.GetUntracked() {
			s.Shell.OpenCompose(ComposeTarget{})
		} else {
			s.NewWorkspaceOpen.Set(true)
		}
		return true
	})
}

// openOnHost switches the active host to host and runs open on workspace wsID once the host lists it.
func (s *AppState) openOnHost(host HostEntry, wsID string, open func(wsID string)) {
	s.switchHost(host, func() bool {
		if s.workspaceByID(wsID) == nil {
			return false
		}
		open(wsID)
		return true
	})
}

// switchHost switches the active host to host and runs arrive until it reports that it did what the switch was for, for at most 10 seconds.
func (s *AppState) switchHost(host HostEntry, arrive func() bool) {
	if host.ID != s.ActiveHostID.GetUntracked() {
		s.Scope.Batch(func() {
			s.leaveWorkspace()
			s.Shell.leaveHostPages()
		})
	}
	// Leaving the current view while the host connects cancels the pending selection, so a late hydration never pulls the user back. The view is read once the pages left above have closed, which is not the user leaving.
	var startNav NavSection
	s.Scope.Post(func() { startNav = s.ActiveNav.GetUntracked() })
	go func() {
		s.ConnectHost(host)
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			found := make(chan bool, 1)
			s.Scope.Post(func() {
				if s.ActiveNav.GetUntracked() != startNav {
					found <- true
					return
				}
				found <- arrive()
			})
			select {
			case ok := <-found:
				if ok {
					return
				}
			case <-time.After(2 * time.Second):
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
}
