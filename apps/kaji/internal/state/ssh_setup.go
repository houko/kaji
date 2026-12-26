package state

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// sshSetupTimeout bounds one host setup, a download on a slow link included.
const sshSetupTimeout = 10 * time.Minute

// SSHSetupLine is one entry of the setup log.
type SSHSetupLine struct {
	Kind string // "progress" | "log" | "ready" | "error"
	Text string
}

// SSHSetupRun is the latest SSH host setup: its live log and outcome (Cindy InstallProgressEvent stream).
type SSHSetupRun struct {
	Target  string
	Running bool
	Lines   []SSHSetupLine
	// Version is set once the host runs kaji.
	Version string
	// ErrCode is the typed failure (sshtunnel.BootstrapErrorCode) and Err its detail, or the whole message of an untyped failure.
	ErrCode string
	Err     string
}

// Done reports a finished run, successful or not.
func (r SSHSetupRun) Done() bool { return r.Target != "" && !r.Running }

// SSHSetupState holds the SSH host picker and the setup run shown in the add-host dialog and the per-host setup dialog.
type SSHSetupState struct {
	// ConfigHosts are the Host aliases of ~/.ssh/config.
	ConfigHosts *core.Signal[sshtunnel.ConfigHosts]
	Run         *core.Signal[SSHSetupRun]
	// Join is the host the open add dialog has saved and waits for.
	Join *core.Signal[SSHJoin]
	// HostID opens the setup dialog for a saved SSH host; empty closes it.
	HostID *core.Signal[string]
	// AsService runs the remote daemon as a launchd/systemd user service.
	AsService *core.Signal[bool]
	cancel    context.CancelFunc
	// gen identifies the current run; events of a cancelled or replaced run carry an older gen and are dropped.
	gen int
}

func newSSHSetupState(cx *core.Scope) *SSHSetupState {
	return &SSHSetupState{
		ConfigHosts: core.NewSignalFunc(cx, sshtunnel.ConfigHosts{}, nil),
		Run:         core.NewSignalFunc(cx, SSHSetupRun{}, nil),
		Join:        core.NewSignal(cx, SSHJoin{}),
		HostID:      core.NewSignal(cx, ""),
		AsService:   core.NewSignal(cx, false),
	}
}

// LoadSSHConfigHosts reads the ~/.ssh/config aliases for the host picker.
func (s *AppState) LoadSSHConfigHosts() {
	if !SSHHostsSupported() {
		return
	}
	go func() {
		hosts, err := sshtunnel.ReadUserConfigHosts()
		if err != nil {
			hosts = sshtunnel.ConfigHosts{Diagnostics: []sshtunnel.ConfigDiagnostic{{File: "~/.ssh/config", Message: err.Error()}}}
		}
		s.Scope.Post(func() { s.SSHSetup.ConfigHosts.Set(hosts) })
	}()
}

// ResetSSHSetup clears a finished run, cancels one in flight and stops waiting for the host of the add dialog, whose connection goes on in the background.
func (s *AppState) ResetSSHSetup() {
	if s.SSHSetup.cancel != nil {
		s.SSHSetup.cancel()
		s.SSHSetup.cancel = nil
	}
	s.SSHSetup.gen++
	s.SSHSetup.Run.Set(SSHSetupRun{})
	s.SSHSetup.Join.Set(SSHJoin{})
}

// OpenSSHSetup opens the setup dialog for a saved SSH host.
func (s *AppState) OpenSSHSetup(hostID string) {
	s.ResetSSHSetup()
	s.SSHSetup.HostID.Set(hostID)
}

// SetupSSHHostByID runs setup for a saved SSH host and reconnects to it once its daemon is up.
func (s *AppState) SetupSSHHostByID(hostID string) {
	for _, h := range s.Hosts.GetUntracked() {
		if h.ID == hostID && h.Transport == HostTransportSSH {
			s.SetupSSHHost(h.SSHTarget, h.SSHPort, h.DaemonPort)
			return
		}
	}
}

// SetupSSHHost installs, upgrades and starts kaji on an SSH host, streaming its log into SSHSetup.Run (runs on the UI goroutine).
func (s *AppState) SetupSSHHost(target string, sshPort, daemonPort int) {
	st := s.SSHSetup
	if st.Run.GetUntracked().Running {
		return
	}
	t, err := sshtunnel.ParseURI(target)
	if err == nil {
		if sshPort != 0 {
			t.SSHPort = sshPort
		}
		if daemonPort != 0 {
			t.DaemonPort = daemonPort
		}
		t, err = t.Normalize()
	}
	if err != nil {
		st.Run.Set(SSHSetupRun{Target: strings.TrimSpace(target), Err: err.Error()})
		return
	}
	asService := st.AsService.GetUntracked()
	fallback := core.App().Version
	if v := s.ServerInfo.GetUntracked().Version; v != "" && s.ActiveHostID.GetUntracked() == localHostID {
		fallback = v
	}
	st.Run.Set(SSHSetupRun{Target: t.Host, Running: true})
	ctx, cancel := context.WithTimeout(context.Background(), sshSetupTimeout)
	st.cancel = cancel
	st.gen++
	gen := st.gen
	update := func(fn func(r *SSHSetupRun)) {
		s.Scope.Post(func() {
			if st.gen != gen {
				return
			}
			r := st.Run.GetUntracked()
			r.Lines = append([]SSHSetupLine(nil), r.Lines...)
			fn(&r)
			st.Run.Set(r)
		})
	}
	go func() {
		defer cancel()
		unlock := s.lockHostSetup(t)
		defer unlock()
		// The host gets the version this machine runs, not the active host's: that one may be the very host to update.
		version := nonEmptyString(localdaemon.ActiveVersion(s.opts.LocalHomeDir), fallback)
		err := runSSHBootstrap(ctx, s.opts.LocalHomeDir, sshtunnel.BootstrapOptions{Target: t, Version: version, Service: asService}, func(ev sshtunnel.BootstrapEvent) {
			update(func(r *SSHSetupRun) {
				switch ev.Kind {
				case "ready":
					r.Version = ev.Message
				case "error", "installing":
					return
				}
				r.Lines = append(r.Lines, SSHSetupLine{Kind: ev.Kind, Text: ev.Message})
			})
		})
		update(func(r *SSHSetupRun) {
			st.cancel = nil
			r.Running = false
			if err == nil {
				return
			}
			r.Err = err.Error()
			var be *sshtunnel.BootstrapError
			if errors.As(err, &be) {
				// The UI explains the code itself; Err keeps only what the host or ssh said.
				r.ErrCode = string(be.Code)
				if be.Detail != "" {
					r.Err = be.Detail
				}
			}
		})
		if err == nil {
			s.Scope.Post(func() {
				s.reconnectSSHTarget(t)
				s.finishSSHJoin()
			})
		}
	}()
}

// reconnectSSHTarget retries the active host when it is the SSH host just set up, so a failed connection recovers without user action.
func (s *AppState) reconnectSSHTarget(t sshtunnel.Target) {
	active := s.ActiveHostID.GetUntracked()
	for _, h := range s.Hosts.GetUntracked() {
		if h.ID == active && h.Transport == HostTransportSSH && h.SSHTarget == t.Host && s.ConnStatus.GetUntracked() != "connected" {
			s.closeSSHProxy(h.ID)
			s.sshJoinDialing(h.ID)
			s.Reconnect()
			return
		}
	}
}

// offerSSHSetup follows a failed SSH connection whose ssh client reports nothing listening on the daemon port: a toast offers to install or start kaji there (Orca ssh-host-server-setup-failure.ts).
func (s *AppState) offerSSHSetup(host HostEntry) {
	if host.Transport != HostTransportSSH {
		return
	}
	s.hostExt.mu.Lock()
	p := s.hostExt.ssh[host.ID]
	s.hostExt.mu.Unlock()
	if p == nil {
		return
	}
	if code, ok := sshtunnel.ClassifySSHFailure(p.FailureDetail()); !ok || code != sshtunnel.ErrDaemonNotRunning {
		return
	}
	if s.SSHSetup.HostID.GetUntracked() == host.ID || s.SSHSetup.Join.GetUntracked().HostID == host.ID || s.hostUpgrading(host) {
		return
	}
	s.Toasts.Show(ui.ToastContent{
		ID:          "ssh-setup-" + host.ID,
		Type:        ui.ToastError,
		Title:       locales.HostSetupNotRunning(s.Scope, host.Name),
		Description: host.SSHTarget,
		Action:      locales.HostSetupAction(s.Scope),
		OnAction:    func() { s.OpenSSHSetup(host.ID) },
	})
}

// ActiveHostLocation tells where the active host's workspaces live: remote is false for this machine's daemon, and isSSH with t set when the host is reached over SSH, so editors can open its folders through Remote-SSH (tracks Hosts and ActiveHostID).
func (s *AppState) ActiveHostLocation() (t sshtunnel.Target, isSSH, remote bool) {
	id := s.ActiveHostID.Get()
	for _, h := range s.Hosts.Get() {
		if h.ID != id {
			continue
		}
		if h.IsLocal {
			return sshtunnel.Target{}, false, false
		}
		if h.Transport == HostTransportSSH {
			return h.sshTarget(), true, true
		}
		return sshtunnel.Target{}, false, true
	}
	return sshtunnel.Target{}, false, false
}
