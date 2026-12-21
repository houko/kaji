//go:build !js && !ios && !android

package state

import (
	"context"
	"os"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/service"
)

// DaemonServiceStatus describes the user service that can run the local daemon (Cindy apps/host plist and systemd unit).
type DaemonServiceStatus struct {
	// Supported is false without launchd/systemd or without a bundled CLI for the service to run.
	Supported bool
	Installed bool
	Running   bool
	Manager   string // "launchd" | "systemd"
}

func readDaemonServiceStatus() DaemonServiceStatus {
	st := service.GetStatus()
	return DaemonServiceStatus{Supported: st.Supported && localdaemon.BundledCLI() != "", Installed: st.Installed, Running: st.Running, Manager: st.Manager}
}

// RefreshDaemonService reads whether the local daemon runs as a user service.
func (s *AppState) RefreshDaemonService() {
	go func() {
		st := readDaemonServiceStatus()
		s.Scope.Post(func() { s.Lifecycle.Service.Set(st) })
	}()
}

// SetDaemonService hands the local daemon to a launchd/systemd user service, or back to the app: the running daemon stops with its terminals kept, the other side starts it and adopts them, and the app reconnects.
func (s *AppState) SetDaemonService(on bool) {
	lc := s.Lifecycle
	if lc.Busy.GetUntracked() != "" {
		return
	}
	lc.Busy.Set("service")
	cl := s.Client()
	local := s.ActiveHostID.GetUntracked() == "local"
	go func() {
		var err error
		if on {
			_, err = service.Takeover(s.opts.LocalHomeDir, service.Spec{Binary: localdaemon.BundledCLI(), Listen: s.opts.LocalListenAddr, PathEnv: os.Getenv("PATH")}, func(ctx context.Context, _ control.Instance) error {
				if cl == nil || !local {
					return control.ErrUnresponsive
				}
				_, err := cl.ShutdownServer(ctx, cl.ServerInfo().Features.TerminalsSurviveRestart)
				return err
			})
		} else {
			_, err = service.Uninstall()
			if err == nil {
				// The service's daemon exits after bootout/disable; wait so the app does not adopt it on the way out.
				deadline := time.Now().Add(15 * time.Second)
				for time.Now().Before(deadline) {
					if _, ok, _ := control.Find(s.opts.LocalHomeDir); !ok {
						break
					}
					time.Sleep(200 * time.Millisecond)
				}
			}
		}
		st := readDaemonServiceStatus()
		if err == nil {
			s.mu.Lock()
			s.localDaemon = nil
			s.mu.Unlock()
		}
		s.Scope.Post(func() {
			lc.Service.Set(st)
			lc.Busy.Set("")
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			if local {
				s.StartLocalDaemon()
			}
		})
	}()
}
