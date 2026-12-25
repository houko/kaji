package state

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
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
	// QuitGuard asks for a second quit request when quitting would stop sessions running on the local daemon.
	QuitGuard *core.Persisted[bool]
	// KeepAwake is the active host's keep-awake mode and whether it holds its computer awake now.
	KeepAwake *core.Signal[protocol.KeepAwakeStatus]
	// Updates is the local daemon's pending update and the active host's busy report (see daemon_update.go).
	Updates *DaemonUpdates

	// Mode is the local daemon's localdaemon.Mode, "stopped" after the user stops it, or "" before launch and for remote hosts.
	Mode   *core.Signal[string]
	PID    *core.Signal[int]
	Status *core.Signal[map[string]any]
	// Busy names the lifecycle action in flight: "start" | "stop" | "restart" | "service" | "".
	Busy *core.Signal[string]
	// Service is the launchd/systemd user service that can run the local daemon instead of the app.
	Service *core.Signal[DaemonServiceStatus]

	LogsOpen *core.Signal[bool]
	LogLines *core.Signal[[]string]
	LogPath  *core.Signal[string]

	CLI *core.Signal[cliinstall.Status]

	// pendingSessionLink is a session deep link waiting for its session to appear.
	pendingSessionLink *core.Signal[*SessionDeepLink]

	// prefMu guards copies of the preferences that launch code reads off the engine goroutine.
	prefMu sync.Mutex
	keep   bool
	manage bool
}

func (lc *DaemonLifecycle) prefs() (keep, manage bool) {
	lc.prefMu.Lock()
	defer lc.prefMu.Unlock()
	return lc.keep, lc.manage
}

func newDaemonLifecycle(cx *core.Scope) *DaemonLifecycle {
	lc := &DaemonLifecycle{
		KeepRunning:        core.NewPersisted(cx, "kaji.daemon.keepRunningAfterQuit", false, core.PersistOptions{}),
		ManageBuiltIn:      core.NewPersisted(cx, "kaji.daemon.manageBuiltIn", true, core.PersistOptions{}),
		QuitGuard:          core.NewPersisted(cx, "kaji.daemon.quitGuard", true, core.PersistOptions{}),
		KeepAwake:          core.NewSignal(cx, protocol.KeepAwakeStatus{}),
		Updates:            newDaemonUpdates(cx),
		Mode:               core.NewSignal(cx, ""),
		PID:                core.NewSignal(cx, 0),
		Status:             core.NewSignalFunc(cx, map[string]any(nil), nil),
		Busy:               core.NewSignal(cx, ""),
		Service:            core.NewSignalFunc(cx, DaemonServiceStatus{}, nil),
		LogsOpen:           core.NewSignal(cx, false),
		LogLines:           core.NewSignalFunc(cx, []string(nil), nil),
		LogPath:            core.NewSignal(cx, ""),
		CLI:                core.NewSignalFunc(cx, cliinstall.Status{}, nil),
		pendingSessionLink: core.NewSignal[*SessionDeepLink](cx, nil),
	}
	lc.keep, lc.manage = lc.KeepRunning.Get(), lc.ManageBuiltIn.Get()
	return lc
}

// launchLocalDaemon resolves the login-shell environment (once) and starts or adopts the local daemon, returning its WebSocket URL. It runs off the engine goroutine.
func (s *AppState) launchLocalDaemon(resolveEnv bool) (string, error) {
	if resolveEnv && shellenv.NeedsResolve() {
		shellenv.Apply(slog.Default())
	}
	lc := s.Lifecycle
	keep, manage := lc.prefs()
	listen := s.opts.LocalListenAddr
	if !manage {
		addr := listen
		if addr == "" {
			addr = "127.0.0.1:6767"
		}
		s.Scope.Post(func() { lc.Mode.Set(string(localdaemon.ModeExternal)) })
		return "ws://" + addr + "/ws", nil
	}
	ld, err := localdaemon.Launch(localdaemon.LaunchOptions{
		Home:          s.opts.LocalHomeDir,
		Listen:        listen,
		PreferManaged: true,
		AppVersion:    core.App().Version,
	})
	if err != nil {
		return "", err
	}
	ld.SetKeepRunning(keep)
	s.mu.Lock()
	s.localDaemon = ld
	s.mu.Unlock()
	mode, pid, pending := string(ld.Mode()), ld.PID(), ld.PendingUpdate()
	s.Scope.Post(func() {
		lc.Mode.Set(mode)
		lc.PID.Set(pid)
		s.offerDaemonUpdate(pending)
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

// SessionDeepLink targets a session on a daemon, as Paseo's session-deep-link does.
type SessionDeepLink struct {
	ServerID  string
	SessionID string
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

// OpenSessionDeepLink switches to the link's host when it is a known remote one and opens the session, queuing the link until that session has loaded.
func (s *AppState) OpenSessionDeepLink(link SessionDeepLink) {
	if s.ServerInfo.GetUntracked().ServerID != link.ServerID {
		for _, h := range s.Hosts.GetUntracked() {
			if h.ID == link.ServerID && h.ID != s.ActiveHostID.GetUntracked() {
				go s.ConnectHost(h)
				break
			}
		}
	}
	l := link
	s.Lifecycle.pendingSessionLink.Set(&l)
	s.resolvePendingSessionLink()
}

// resolvePendingSessionLink opens the queued session once its daemon is connected and the session is known; call it whenever sessions or the server change.
func (s *AppState) resolvePendingSessionLink() {
	link := s.Lifecycle.pendingSessionLink.GetUntracked()
	if link == nil || s.ServerInfo.GetUntracked().ServerID != link.ServerID {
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

// WatchPendingSessionLinks resolves a queued session deep link as soon as its session arrives.
func (s *AppState) WatchPendingSessionLinks(cx *core.Scope) {
	if target := s.opts.LaunchSession; target != nil {
		s.opts.LaunchSession = nil
		s.watchLaunchSession(cx, *target)
	}
	cx.Effect(func() {
		_ = s.Sessions.Get()
		_ = s.ServerInfo.Get()
		_ = s.Lifecycle.pendingSessionLink.Get()
		cx.Untrack(s.resolvePendingSessionLink)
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
		if s.ActiveNav.Get() != nav || s.ActiveHostID.Get() != host || s.SelectedWorkspaceID.Get() != ws || s.SelectedSessionID.Get() != session || s.ComposerDraft.Get() != text || s.Home.interaction != interaction || s.Lifecycle.pendingSessionLink.Get() != nil {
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
