package state

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/cliinstall"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/apps/kaji/internal/shellenv"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DaemonLifecycle holds the desktop app's control over its local daemon (Paseo desktop daemon-manager and quit-lifecycle), daemon logs, and the command-line tool install.
type DaemonLifecycle struct {
	// KeepRunning leaves an app-managed daemon (and its sessions) running after the app quits.
	KeepRunning *core.Persisted[bool]
	// ManageBuiltIn lets the app start and stop its own daemon; off, it only connects to one already running.
	ManageBuiltIn *core.Persisted[bool]
	// OwnHome keeps an app that has a Kaji home of its own, as Kaji Studio does, on the daemon there instead of this computer's (see daemon_home.go).
	OwnHome *core.Persisted[bool]
	// QuitGuard asks for a second quit request when quitting would stop sessions or deploys running on the local daemon.
	QuitGuard *core.Persisted[bool]
	// KeepAwake is the active host's keep-awake mode and whether it holds its computer awake now.
	KeepAwake *core.Signal[protocol.KeepAwakeStatus]
	// Updates is the local daemon's pending update and the active host's busy report (see daemon_update.go).
	Updates *DaemonUpdates
	// Cluster is the active host's daemons (see daemon_cluster.go).
	Cluster *DaemonCluster
	// Storage is what the active host's daemon keeps on the disk (see daemon_storage.go).
	Storage *DaemonStorage

	// Mode is the local daemon's localdaemon.Mode, "stopped" after the user stops it, or "" before launch and for remote hosts.
	Mode   *core.Signal[string]
	PID    *core.Signal[int]
	Status *core.Signal[map[string]any]
	// Home is the Kaji home of the local daemon ("" for the default one), and Foreign whether that is this computer's daemon in another home than the app's own.
	Home    *core.Signal[string]
	Foreign *core.Signal[bool]
	// Elsewhere is the home of this computer's daemon while the app shows another one, else "".
	Elsewhere *core.Signal[string]
	// Busy names the lifecycle action in flight: "start" | "stop" | "restart" | "service" | "switch" | "".
	Busy *core.Signal[string]
	// Service is the launchd/systemd user service that can run the local daemon instead of the app.
	Service *core.Signal[DaemonServiceStatus]

	LogsOpen *core.Signal[bool]
	LogLines *core.Signal[[]string]
	LogPath  *core.Signal[string]

	CLI *core.Signal[cliinstall.Status]

	// pendingSessionLink is a session deep link waiting for its host and its session to appear.
	pendingSessionLink *core.Signal[*pendingSessionLink]
	// pressed is a pressed notification or link waiting for its session or terminal to appear.
	pressed *core.Signal[*pressedTarget]

	// prefMu guards copies of the preferences that launch code reads off the engine goroutine.
	prefMu sync.Mutex
	keep   bool
	manage bool
	own    bool
}

func (lc *DaemonLifecycle) prefs() (keep, manage, own bool) {
	lc.prefMu.Lock()
	defer lc.prefMu.Unlock()
	return lc.keep, lc.manage, lc.own
}

func newDaemonLifecycle(cx *core.Scope) *DaemonLifecycle {
	lc := &DaemonLifecycle{
		KeepRunning:        core.NewPersisted(cx, "kaji.daemon.keepRunningAfterQuit", false, core.PersistOptions{}),
		ManageBuiltIn:      core.NewPersisted(cx, "kaji.daemon.manageBuiltIn", true, core.PersistOptions{}),
		OwnHome:            core.NewPersisted(cx, "kaji.daemon.ownHome", false, core.PersistOptions{}),
		QuitGuard:          core.NewPersisted(cx, "kaji.daemon.quitGuard", true, core.PersistOptions{}),
		KeepAwake:          core.NewSignal(cx, protocol.KeepAwakeStatus{}),
		Updates:            newDaemonUpdates(cx),
		Cluster:            newDaemonCluster(cx),
		Storage:            newDaemonStorage(cx),
		Mode:               core.NewSignal(cx, ""),
		PID:                core.NewSignal(cx, 0),
		Status:             core.NewSignalFunc(cx, map[string]any(nil), nil),
		Home:               core.NewSignal(cx, ""),
		Foreign:            core.NewSignal(cx, false),
		Elsewhere:          core.NewSignal(cx, ""),
		Busy:               core.NewSignal(cx, ""),
		Service:            core.NewSignalFunc(cx, DaemonServiceStatus{}, nil),
		LogsOpen:           core.NewSignal(cx, false),
		LogLines:           core.NewSignalFunc(cx, []string(nil), nil),
		LogPath:            core.NewSignal(cx, ""),
		CLI:                core.NewSignalFunc(cx, cliinstall.Status{}, nil),
		pendingSessionLink: core.NewSignal[*pendingSessionLink](cx, nil),
		pressed:            core.NewSignal[*pressedTarget](cx, nil),
	}
	lc.keep, lc.manage, lc.own = lc.KeepRunning.Get(), lc.ManageBuiltIn.Get(), lc.OwnHome.Get()
	return lc
}

// launchLocalDaemon resolves the login-shell environment (once) and starts or adopts the local daemon, returning its WebSocket URL. It runs off the engine goroutine.
func (s *AppState) launchLocalDaemon(resolveEnv bool) (string, error) {
	if resolveEnv && shellenv.NeedsResolve() {
		shellenv.Apply(slog.Default())
	}
	lc := s.Lifecycle
	keep, manage, own := lc.prefs()
	ld, err := localdaemon.Launch(localdaemon.LaunchOptions{
		Home:          s.opts.LocalHomeDir,
		Listen:        s.opts.LocalListenAddr,
		PreferManaged: true,
		OwnHome:       own,
		ConnectOnly:   !manage,
		AppVersion:    core.App().Version,
	})
	if err != nil {
		return "", err
	}
	ld.SetKeepRunning(keep)
	if s.opts.LocalHomeDir == "" {
		localdaemon.PublishShown(ld)
	}
	s.mu.Lock()
	s.localDaemon = ld
	s.mu.Unlock()
	mode, pid, pending := string(ld.Mode()), ld.PID(), ld.PendingUpdate()
	s.Scope.Post(func() {
		lc.Home.Set(ld.Home())
		lc.Foreign.Set(ld.Foreign())
		lc.Elsewhere.Set("")
		lc.Mode.Set(mode)
		lc.PID.Set(pid)
		s.offerDaemonUpdate(pending)
		// The watch looks at once whether this is the computer's daemon.
		select {
		case s.launched <- struct{}{}:
		default:
		}
	})
	return ld.WSURL(), nil
}

func (s *AppState) localHandle() *localdaemon.Handle {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.localDaemon
}

// SetKeepDaemonRunning persists the keep-running-after-quit choice and applies it to the current daemon.
func (s *AppState) SetKeepDaemonRunning(keep bool) {
	lc := s.Lifecycle
	_ = lc.KeepRunning.Set(keep)
	lc.prefMu.Lock()
	lc.keep = keep
	lc.prefMu.Unlock()
	s.localHandle().SetKeepRunning(keep)
}

// SetManageBuiltInDaemon persists whether the app starts its own daemon; it takes effect at the next launch.
func (s *AppState) SetManageBuiltInDaemon(manage bool) {
	lc := s.Lifecycle
	_ = lc.ManageBuiltIn.Set(manage)
	lc.prefMu.Lock()
	lc.manage = manage
	lc.prefMu.Unlock()
}

// RefreshDaemonStatus fetches daemon.get_status from the active host.
func (s *AppState) RefreshDaemonStatus() {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		st, err := cl.DaemonStatus(ctx)
		if err != nil {
			return
		}
		s.Scope.Post(func() {
			if s.Client() == cl {
				s.Lifecycle.Status.Set(st)
			}
		})
	}()
}

// RestartDaemon asks the active host's daemon to restart itself, keeping terminals; the client reconnects on its own.
func (s *AppState) RestartDaemon() {
	cl := s.Client()
	lc := s.Lifecycle
	if cl == nil || lc.Busy.GetUntracked() != "" {
		return
	}
	lc.Busy.Set("restart")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := cl.RestartServer(ctx, protocol.RestartServerRequest{Reason: "desktop_restart"})
		if err != nil {
			s.Scope.Post(func() {
				lc.Busy.Set("")
				s.NotifyError(err.Error())
			})
			return
		}
		// Wait for the replacement to accept connections, then refresh status.
		for i := 0; i < 100; i++ {
			time.Sleep(200 * time.Millisecond)
			if next := s.Client(); next != nil && next != cl {
				break
			}
		}
		s.Scope.Post(func() { lc.Busy.Set("") })
		s.RefreshDaemonStatus()
	}()
}

// StopLocalDaemon stops the app's local daemon and its terminals.
func (s *AppState) StopLocalDaemon() {
	lc := s.Lifecycle
	ld := s.localHandle()
	if ld == nil || lc.Busy.GetUntracked() != "" {
		return
	}
	lc.Busy.Set("stop")
	go func() {
		// Cancel any automatic reconnect loop while the user explicitly stops the local daemon.
		s.mu.Lock()
		s.reconnectSeq++
		s.mu.Unlock()
		err := ld.Stop()
		s.mu.Lock()
		if s.localDaemon == ld {
			s.localDaemon = nil
		}
		s.mu.Unlock()
		s.Scope.Post(func() {
			lc.Busy.Set("")
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			lc.Mode.Set("stopped")
			lc.PID.Set(0)
			lc.Status.Set(nil)
		})
	}()
}

// StartLocalDaemon starts (or adopts) the local daemon again and reconnects to it.
func (s *AppState) StartLocalDaemon() {
	lc := s.Lifecycle
	if lc.Busy.GetUntracked() != "" {
		return
	}
	lc.Busy.Set("start")
	go func() {
		url, err := s.launchLocalDaemon(false)
		s.Scope.Post(func() {
			lc.Busy.Set("")
			if err != nil {
				s.NotifyError(err.Error())
			}
		})
		if err != nil {
			return
		}
		s.Scope.Post(func() {
			hosts := append([]HostEntry(nil), s.Hosts.GetUntracked()...)
			if len(hosts) > 0 && hosts[0].ID == "local" {
				hosts[0].URL = url
				s.Hosts.Set(hosts)
			}
		})
		s.ConnectHost(HostEntry{ID: "local", Name: "Local", URL: url, IsLocal: true})
		s.RefreshDaemonStatus()
	}()
}

// LoadDaemonLogs fetches the tail of the active host's daemon log into LogLines.
func (s *AppState) LoadDaemonLogs() {
	cl := s.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		res, err := cl.DaemonLogs(ctx, 200)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.Lifecycle.LogPath.Set(res.Path)
			s.Lifecycle.LogLines.Set(res.Lines)
		})
	}()
}

// FetchDaemonDiagnostics returns the active host's diagnostic report. It blocks; call it off the engine goroutine.
func (s *AppState) FetchDaemonDiagnostics() (string, error) {
	cl := s.Client()
	if cl == nil {
		return "", fmt.Errorf("not connected to a daemon")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return cl.Diagnostics(ctx)
}

// --- Command-line tool install ---

// CLIStatus describes the kaji command installed on PATH.
type CLIStatus = cliinstall.Status

func (s *AppState) cliEnv() cliinstall.Env { return cliinstall.CurrentEnv(localdaemon.BundledCLI()) }

// RefreshCLIStatus reads whether the kaji command is installed in ~/.local/bin.
func (s *AppState) RefreshCLIStatus() {
	go func() {
		st := cliinstall.GetStatus(s.cliEnv())
		s.Scope.Post(func() { s.Lifecycle.CLI.Set(st) })
	}()
}

// InstallCLI links the bundled kaji CLI into ~/.local/bin.
func (s *AppState) InstallCLI(done func(cliinstall.Status)) {
	go func() {
		st, err := cliinstall.Install(s.cliEnv())
		s.Scope.Post(func() {
			s.Lifecycle.CLI.Set(st)
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			if done != nil {
				done(st)
			}
		})
	}()
}

// UninstallCLI removes the kaji command this app installed.
func (s *AppState) UninstallCLI() {
	go func() {
		st, err := cliinstall.Uninstall(s.cliEnv())
		s.Scope.Post(func() {
			s.Lifecycle.CLI.Set(st)
			if err != nil {
				s.NotifyError(err.Error())
			}
		})
	}()
}

// --- Session deep links (kaji://h/<serverId>/session/<sessionId>, paseo://...) ---

// SessionDeepLink targets a session on a daemon, as Paseo's agent-deep-link does.
type SessionDeepLink struct {
	ServerID  string
	SessionID string
}

// sessionLinkWait is how long a session deep link waits for its host and its session.
const sessionLinkWait = time.Minute

// pendingSessionLink is a session deep link that waits, with what the app showed when it came.
type pendingSessionLink struct {
	SessionDeepLink
	host, workspace, session string
	// dialed is the host connected for the link, "" before there was one to connect.
	dialed string
}

// ParseSessionDeepLink parses kaji://h/<serverId>/session/<sessionId> (or the paseo:// form); it returns nil for any other link.
func ParseSessionDeepLink(raw string) *SessionDeepLink {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil
	}
	if (u.Scheme != "kaji" && u.Scheme != "paseo") || u.Host != "h" || u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil
	}
	var segs []string
	for _, seg := range strings.Split(u.EscapedPath(), "/") {
		if seg != "" {
			segs = append(segs, seg)
		}
	}
	if len(segs) != 3 || segs[1] != "session" {
		return nil
	}
	serverID, err1 := url.PathUnescape(segs[0])
	sessionID, err2 := url.PathUnescape(segs[2])
	serverID, sessionID = strings.TrimSpace(serverID), strings.TrimSpace(sessionID)
	if err1 != nil || err2 != nil || serverID == "" || sessionID == "" {
		return nil
	}
	return &SessionDeepLink{ServerID: serverID, SessionID: sessionID}
}

// BuildSessionDeepLink returns kaji://h/<serverId>/session/<sessionId>.
func BuildSessionDeepLink(serverID, sessionID string) string {
	return "kaji://h/" + url.PathEscape(serverID) + "/session/" + url.PathEscape(sessionID)
}

// OpenSessionDeepLink switches to the link's host and opens the session. The link waits up to sessionLinkWait for a host the app does not know by its server ID yet and for the session to load, unless the user goes elsewhere meanwhile.
func (s *AppState) OpenSessionDeepLink(link SessionDeepLink) {
	l := &pendingSessionLink{SessionDeepLink: link, host: s.ActiveHostID.GetUntracked(), workspace: s.SelectedWorkspaceID.GetUntracked(), session: s.SelectedSessionID.GetUntracked()}
	s.Lifecycle.pressed.Set(nil)
	s.Lifecycle.pendingSessionLink.Set(l)
	s.resolvePendingSessionLink()
	// The timer must outlive the handler or effect that opens the link.
	s.Scope.Run(func() {
		s.Scope.AfterFunc(sessionLinkWait, func() {
			if s.Lifecycle.pendingSessionLink.GetUntracked() == l {
				s.Lifecycle.pendingSessionLink.Set(nil)
			}
		})
	})
}

// sessionLinkHost is the host to connect for a link to server. A paired host is saved under its server ID; one added by address or SSH, and one the active daemon links to, is known by it once it has answered, or from an earlier run whose Live Activity followed it.
func (s *AppState) sessionLinkHost(server string) (HostEntry, bool) {
	followed := ""
	if s.Live != nil {
		followed = s.Live.memory.GetUntracked().Hosts[server]
	}
	for _, h := range s.Hosts.GetUntracked() {
		if h.ID == server || followed != "" && h.ID == followed {
			return h, true
		}
	}
	for _, h := range visibleRemoteHosts(s.RemoteSessions.GetUntracked(), s.ServerInfo.GetUntracked().ServerID) {
		if h.ServerID == server {
			return s.remoteHostEntry(h)
		}
	}
	return HostEntry{}, false
}

// overtaken reports whether the user went to another host, workspace or session since the link came.
func (l *pendingSessionLink) overtaken(s *AppState) bool {
	host, workspace, session := s.ActiveHostID.GetUntracked(), s.SelectedWorkspaceID.GetUntracked(), s.SelectedSessionID.GetUntracked()
	if l.host == "" {
		// The app had no host yet.
		l.host = host
	}
	return host != l.host && host != l.dialed || workspace != "" && workspace != l.workspace || session != "" && session != l.session
}

// resolvePendingSessionLink connects the queued link's host, once, and opens its session as soon as both are known; call it whenever sessions, hosts or the server change.
func (s *AppState) resolvePendingSessionLink() {
	link := s.Lifecycle.pendingSessionLink.GetUntracked()
	if link == nil {
		return
	}
	if link.overtaken(s) {
		s.Lifecycle.pendingSessionLink.Set(nil)
		return
	}
	if s.ServerInfo.GetUntracked().ServerID != link.ServerID {
		// The app dials the computer it starts on from a goroutine of its own. A link's dial that gets ahead of that one is replaced by it, and the link dials only once.
		if s.ActiveHostID.GetUntracked() != "" && s.dialed.GetUntracked().ID == "" {
			return
		}
		if h, ok := s.sessionLinkHost(link.ServerID); ok && link.dialed == "" && h.ID != s.ActiveHostID.GetUntracked() {
			link.dialed = h.ID
			go s.ConnectHost(h)
		}
		return
	}
	// The sessions kept of the host are listed before it is connected, when a workspace could not be read.
	if s.Client() == nil {
		return
	}
	for _, a := range s.Sessions.GetUntracked() {
		if a.ID == link.SessionID {
			s.Lifecycle.pendingSessionLink.Set(nil)
			s.SelectWorkspace(a.WorkspaceID)
			s.SelectSession(a.ID)
			s.ActivePane.Set(PaneChat)
			return
		}
	}
}

// WatchPendingSessionLinks resolves a queued session deep link, and a pressed notification, as soon as its host and its session arrive.
func (s *AppState) WatchPendingSessionLinks(cx *core.Scope) {
	if target := s.opts.LaunchSession; target != nil {
		s.opts.LaunchSession = nil
		s.watchLaunchSession(cx, *target)
	}
	cx.Effect(func() {
		if s.Lifecycle.pendingSessionLink.Get() == nil {
			return
		}
		_, _, _ = s.Sessions.Get(), s.ServerInfo.Get(), s.RemoteSessions.Get()
		_, _, _ = s.ActiveHostID.Get(), s.SelectedWorkspaceID.Get(), s.SelectedSessionID.Get()
		_, _ = s.dialed.Get(), s.ConnGen.Get()
		cx.Untrack(s.resolvePendingSessionLink)
	})
	cx.Effect(func() {
		if s.Lifecycle.pressed.Get() == nil {
			return
		}
		_ = s.Sessions.Get()
		_ = s.Workspaces.Get()
		_ = s.RemoteSessions.Get()
		_ = s.whereabouts()
		cx.Untrack(s.resolvePressed)
	})
}

// --- Open project routing (Finder, Open With, `kaji open`, argv) ---

// OpenProjectPath selects the workspace for dir, creating one when none matches. A file path opens its directory.
func (s *AppState) OpenProjectPath(dir string) {
	go func() {
		cl := s.WaitClient(15 * time.Second)
		if cl == nil {
			s.Scope.Post(func() { s.NotifyError(locales.DaemonNotConnected(s.Scope)) })
			return
		}
		s.Scope.Post(func() {
			for _, w := range s.Workspaces.GetUntracked() {
				if !w.Archived && sameDir(w.Cwd, dir) {
					s.SelectWorkspace(w.ID)
					return
				}
			}
			s.CreateWorkspace(protocol.CreateWorkspaceRequest{Cwd: dir})
		})
	}()
}

func sameDir(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

// A launch target is a one-shot hint. A newer choice or draft wins over delayed daemon hydration.
func (s *AppState) watchLaunchSession(cx *core.Scope, target SessionDeepLink) {
	nav, host, ws, session := s.ActiveNav.GetUntracked(), s.ActiveHostID.GetUntracked(), s.SelectedWorkspaceID.GetUntracked(), s.SelectedSessionID.GetUntracked()
	text, interaction := s.ComposerDraft.GetUntracked(), s.Home.interaction
	pending := true
	cx.Effect(func() {
		if !pending {
			return
		}
		if s.ActiveNav.Get() != nav || s.ActiveHostID.Get() != host || s.SelectedWorkspaceID.Get() != ws || s.SelectedSessionID.Get() != session || s.ComposerDraft.Get() != text || s.Home.interaction != interaction || s.Lifecycle.pendingSessionLink.Get() != nil || s.Lifecycle.pressed.Get() != nil {
			pending = false
			return
		}
		if s.ServerInfo.Get().ServerID != target.ServerID {
			return
		}
		a := s.Session(target.SessionID)
		if a == nil || a.Archived {
			return
		}
		for _, w := range s.Workspaces.Get() {
			if w.ID == a.WorkspaceID && !w.Archived {
				pending = false
				cx.Untrack(func() { s.OpenSessionDeepLink(target) })
				return
			}
		}
	})
}

// ProxyOutcome is what a test of a host's proxy came to, in the app's language.
type ProxyOutcome struct {
	// Proxy is the address that was tested, empty when the host could not say.
	Proxy, Text string
}

// TestProxy lets the active host ask another host through its proxy and hands done the outcome.
func (s *AppState) TestProxy(done func(ProxyOutcome)) {
	cl := s.Client()
	if cl == nil {
		done(ProxyOutcome{Text: "not connected to a daemon"})
		return
	}
	go func() {
		// The host gives the proxy 15 seconds.
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		res, err := cl.TestProxy(ctx)
		s.Scope.Post(func() { done(s.proxyOutcome(res, err)) })
	}()
}

func (s *AppState) proxyOutcome(res protocol.ProxyTestResponse, err error) ProxyOutcome {
	out := ProxyOutcome{Proxy: res.Proxy}
	switch {
	case err != nil:
		out.Text = err.Error()
	case res.Error != "":
		out.Text = res.Error
	case res.ExitAddress == "":
		out.Text = locales.SettingsProxyWorks(s.Scope, res.Host, strconv.FormatInt(res.Milliseconds, 10))
	default:
		out.Text = locales.SettingsProxyWorksFrom(s.Scope, res.Host, strconv.FormatInt(res.Milliseconds, 10), strings.TrimSpace(res.ExitAddress+" "+res.ExitCountry))
	}
	return out
}
