package state

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// elsewhereEvery is how often the app looks whether this computer's daemon is the one it shows. A service can be installed while the app runs.
const elsewhereEvery = 10 * time.Second

const elsewhereToastID = "daemon-elsewhere"

// DaemonHome is the home of the daemon that this app shows as this computer. It may be called from any goroutine.
func (s *AppState) DaemonHome() string {
	return cmp.Or(s.localHandle().Home(), s.opts.LocalHomeDir)
}

// CanLeaveHostDaemon reports whether the app shows this computer's daemon and has a home of its own to turn to instead (tracked).
func (s *AppState) CanLeaveHostDaemon() bool {
	return s.Lifecycle.Foreign.Get() && localdaemon.HasOwnHome()
}

// WatchHostDaemon keeps Lifecycle.Elsewhere, and says so in a toast when this computer's daemon came up after the app had settled for another one. Where the user chose the app's own home, only the sidebar's notice and Settings say it. An app that was told which daemon to use is left alone.
func (s *AppState) WatchHostDaemon(cx *core.Scope) {
	if !s.opts.AutoStartLocal || s.opts.DaemonURL != "" || s.opts.LocalHomeDir != "" || s.opts.LocalListenAddr != "" || !localdaemon.Supported() {
		return
	}
	ctx := cx.Context()
	go func() {
		tick := time.NewTicker(elsewhereEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.launched:
			case <-tick.C:
			}
			s.checkElsewhere()
		}
	}()
	cx.Effect(func() {
		home, local := s.Lifecycle.Elsewhere.Get(), s.ActiveHostID.Get() == localHostID
		cx.Untrack(func() {
			if home == "" || !local || s.Lifecycle.OwnHome.GetUntracked() {
				s.Toasts.Dismiss(elsewhereToastID)
				return
			}
			s.Toasts.Show(ui.ToastContent{
				ID:          elsewhereToastID,
				Type:        ui.ToastWarning,
				Title:       locales.DaemonElsewhereTitle(cx),
				Description: locales.DaemonElsewhereDetail(cx, ShownHome(home), ShownHome(s.Lifecycle.Home.Get())),
				Action:      locales.DaemonElsewhereSwitch(cx),
				OnAction:    func() { s.FollowHostDaemon(true) },
				Duration:    -1,
			})
		})
	})
}

// checkElsewhere looks up this computer's daemon off the engine goroutine.
func (s *AppState) checkElsewhere() {
	ld := s.localHandle()
	if ld == nil {
		// Nothing is shown yet, or the user stopped the daemon.
		return
	}
	home := localdaemon.Elsewhere(ld.Home())
	s.Scope.Post(func() {
		if s.localHandle() == ld {
			s.Lifecycle.Elsewhere.Set(home)
		}
	})
}

// FollowHostDaemon turns the app to this computer's daemon, or to the one of its own home, and remembers it. The daemon it leaves goes on with its sessions.
func (s *AppState) FollowHostDaemon(follow bool) {
	lc := s.Lifecycle
	if lc.Busy.GetUntracked() != "" {
		return
	}
	before := lc.OwnHome.GetUntracked()
	s.setOwnHome(!follow)
	lc.Busy.Set("switch")
	go func() {
		s.launchMu.Lock()
		url, err := s.launchLocalDaemon(false)
		if err == nil {
			s.launchedURL = url
		}
		s.launchMu.Unlock()
		s.Scope.Post(func() {
			lc.Busy.Set("")
			if err != nil {
				s.setOwnHome(before)
				s.NotifyError(err.Error())
				return
			}
			host := HostEntry{ID: localHostID, Name: "Local", URL: url, IsLocal: true}
			hosts := append([]HostEntry(nil), s.Hosts.GetUntracked()...)
			if len(hosts) > 0 && hosts[0].ID == localHostID {
				hosts[0].URL = url
				host = hosts[0]
				s.Hosts.Set(hosts)
			}
			if s.ActiveHostID.GetUntracked() == localHostID {
				// The host keeps its ID, but nothing of the daemon the app leaves may stay among the lists of the other one: the dial then treats it as a switch to another host.
				s.Scope.Batch(func() {
					s.swapHostLists("")
					s.tsync.forget(localHostID)
					s.setHostWorkspaces(localHostID, HostEntry{}, nil)
					s.ActiveHostID.Set("")
				})
				go s.ConnectHost(host)
				return
			}
			s.SyncBackgroundHosts()
		})
	}()
}

func (s *AppState) setOwnHome(own bool) {
	lc := s.Lifecycle
	_ = lc.OwnHome.Set(own)
	lc.prefMu.Lock()
	lc.own = own
	lc.prefMu.Unlock()
}

// ShownHome is a Kaji home as the user reads it, "" being the default one.
func ShownHome(home string) string {
	user, err := os.UserHomeDir()
	if home == "" {
		home = cmp.Or(os.Getenv("KAJI_HOME"), os.Getenv("PASEO_HOME"), filepath.Join(user, ".kaji"))
	}
	if err == nil && user != "" {
		if rest, ok := strings.CutPrefix(home, user+string(filepath.Separator)); ok {
			return "~" + string(filepath.Separator) + rest
		}
	}
	return home
}
