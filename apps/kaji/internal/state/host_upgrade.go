package state

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// Updates of SSH hosts: when the app connects to a host whose daemon it installed and that runs an older version, it brings the daemon to its own version over SSH. Turns in worker processes and terminals go on meanwhile; other work is waited for.

// hostUpgradeRetry spaces the checks of a host whose daemon runs work an update would interrupt.
const hostUpgradeRetry = time.Minute

// hostSetup serializes the setups of one SSH target and remembers the update that did not work.
type hostSetup struct {
	mu sync.Mutex
	// watching is set while an automatic update waits or runs, upgrading while it runs, and settled is the version not to try again; hostExt.mu guards them.
	watching, upgrading bool
	settled             string
	// failed is set when the last automatic update did not work.
	failed bool
	// client is the latest session with the host, nil when it could not be opened because the daemon is too old, and from its daemon's version.
	client *client.Client
	from   string
}

func (s *AppState) hostSetupOf(t sshtunnel.Target) *hostSetup {
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	key := t.URI()
	if n, err := t.Normalize(); err == nil {
		key = n.URI()
	}
	st := s.hostExt.setups[key]
	if st == nil {
		if s.hostExt.setups == nil {
			s.hostExt.setups = make(map[string]*hostSetup)
		}
		st = &hostSetup{}
		s.hostExt.setups[key] = st
	}
	return st
}

// lockHostSetup waits for the setup that runs on the target and keeps others off it until unlock.
func (s *AppState) lockHostSetup(t sshtunnel.Target) (unlock func()) {
	st := s.hostSetupOf(t)
	st.mu.Lock()
	return st.mu.Unlock
}

// hostUpgrading reports whether an automatic update of the host is under way, so its daemon is expected to be gone for a moment.
func (s *AppState) hostUpgrading(host HostEntry) bool {
	st := s.hostSetupOf(host.sshTarget())
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	return st.upgrading
}

// hostUpdateState reports whether an automatic update of an SSH host is under way, and whether the last one failed.
func (s *AppState) hostUpdateState(host HostEntry) (upgrading, failed bool) {
	if host.Transport != HostTransportSSH {
		return false, false
	}
	st := s.hostSetupOf(host.sshTarget())
	s.hostExt.mu.Lock()
	defer s.hostExt.mu.Unlock()
	return st.upgrading, st.failed
}

// upgradeHost follows an attempt to connect to a host: it updates an SSH host whose daemon is older than this machine's, also when the two share no protocol version any more. It returns at once.
func (s *AppState) upgradeHost(host HostEntry, cl *client.Client, connectErr error) {
	if host.Transport != HostTransportSSH || !SSHHostsSupported() {
		return
	}
	from := cl.ServerInfo().Version
	if connectErr != nil {
		var mismatch *protocol.ProtocolMismatchError
		if !errors.As(connectErr, &mismatch) || !mismatch.DaemonOutdated() {
			return
		}
		from, cl = mismatch.DaemonVersion, nil
	}
	go s.runHostUpgrade(host, cl, from)
}

func (s *AppState) runHostUpgrade(host HostEntry, cl *client.Client, from string) {
	to := localdaemon.ActiveVersion(s.opts.LocalHomeDir)
	if !backendrelease.Newer(to, from) {
		return
	}
	t := host.sshTarget()
	st := s.hostSetupOf(t)
	set := func(fn func()) {
		s.hostExt.mu.Lock()
		defer s.hostExt.mu.Unlock()
		fn()
	}
	claimed := false
	set(func() {
		st.client, st.from = cl, from
		if claimed = !st.watching && st.settled != to; claimed {
			st.watching = true
		}
	})
	if !claimed {
		return
	}
	lifetime := s.Lifecycle.Updates.lifetime
	for {
		set(func() {
			cl, from = st.client, st.from
			// A dropped session ends the wait; the next one starts it again.
			st.watching = lifetime.Err() == nil && (cl == nil || cl.Connected()) && backendrelease.Newer(to, from)
			claimed = st.watching
		})
		if !claimed {
			return
		}
		if !s.hostBusy(lifetime, cl) {
			set(func() { st.upgrading = true })
			err := s.bootstrapHostUpgrade(lifetime, host, from, to)
			blocked := upgradeBlocked(err)
			set(func() {
				st.upgrading = false
				if !blocked {
					// One attempt per version: a daemon that did not come up would fail again, and a host set up another way is not ours to change.
					st.settled, st.watching = to, false
					var be *sshtunnel.BootstrapError
					st.failed = err != nil && !(errors.As(err, &be) && be.Code == sshtunnel.ErrNotManaged)
				}
			})
			if !blocked {
				s.finishHostUpgrade(host, to, err)
				return
			}
			s.Scope.Post(func() { s.Toasts.Dismiss(hostUpgradeToast(host)) })
		}
		select {
		case <-lifetime.Done():
		case <-time.After(hostUpgradeRetry):
		}
	}
}

// hostBusy asks the host's daemon whether an update would interrupt its work. Without an answer the setup finds out itself.
func (s *AppState) hostBusy(ctx context.Context, cl *client.Client) bool {
	if cl == nil || !cl.ServerInfo().Features.UpdateGate {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b, err := cl.DaemonBusy(ctx)
	return err == nil && b.Busy
}

func (s *AppState) bootstrapHostUpgrade(ctx context.Context, host HostEntry, from, to string) error {
	t := host.sshTarget()
	unlock := s.lockHostSetup(t)
	defer unlock()
	ctx, cancel := context.WithTimeout(ctx, sshSetupTimeout)
	defer cancel()
	return runSSHBootstrap(ctx, s.opts.LocalHomeDir, sshtunnel.BootstrapOptions{Target: t, Version: to, UpdateFrom: from}, func(ev sshtunnel.BootstrapEvent) {
		if ev.Kind != "installing" {
			return
		}
		s.Scope.Post(func() {
			s.Toasts.Show(ui.ToastContent{
				ID:          hostUpgradeToast(host),
				Type:        ui.ToastInfo,
				Title:       locales.HostUpgradeRunning(s.Scope, host.Name, to),
				Description: locales.HostUpgradeKeepsWork(s.Scope),
				Duration:    -1,
			})
		})
	})
}

func hostUpgradeToast(host HostEntry) string { return "host-upgrade-" + host.ID }

func upgradeBlocked(err error) bool {
	var be *sshtunnel.BootstrapError
	return errors.As(err, &be) && be.Code == sshtunnel.ErrSessionsBlockUpdate
}

// finishHostUpgrade tells how the update ended and reconnects to the host.
func (s *AppState) finishHostUpgrade(host HostEntry, to string, err error) {
	var be *sshtunnel.BootstrapError
	if errors.As(err, &be) && be.Code == sshtunnel.ErrNotManaged {
		return
	}
	s.Scope.Post(func() {
		if err == nil {
			s.Toasts.Show(ui.ToastContent{ID: hostUpgradeToast(host), Type: ui.ToastSuccess, Title: locales.HostUpgradeDone(s.Scope, host.Name, to)})
		} else {
			s.Toasts.Show(ui.ToastContent{
				ID:          hostUpgradeToast(host),
				Type:        ui.ToastError,
				Title:       locales.HostUpgradeFailed(s.Scope, host.Name, to),
				Description: err.Error(),
				Action:      locales.HostSetupAction(s.Scope),
				OnAction:    func() { s.OpenSSHSetup(host.ID) },
			})
		}
		s.reconnectSSHTarget(host.sshTarget())
	})
}

// protocolHelp says which side to update when the app and the host's daemon share no protocol version, "" for other errors. It reads the language, so only the UI goroutine may call it.
func (s *AppState) protocolHelp(host HostEntry, err error) string {
	var mismatch *protocol.ProtocolMismatchError
	switch {
	case !errors.As(err, &mismatch):
		return ""
	case mismatch.DaemonOutdated():
		return locales.ConnDaemonOutdated(s.Scope, host.Name)
	}
	return locales.ConnAppOutdated(s.Scope, host.Name)
}
