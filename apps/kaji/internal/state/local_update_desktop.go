//go:build !js && !ios && !android

package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localbuild"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
)

const (
	LocalInspecting = "inspect"
	LocalConfirm    = "confirm"
	LocalBuilding   = "build"
	LocalReady      = "ready"
	LocalChecking   = "check"
	LocalWaiting    = "wait"
	LocalSwapping   = "swap"
)

type LocalUpdateView struct {
	Phase, Error string
	Rollback     bool
	DaemonOnly   bool
	Target       localbuild.Target
}

type LocalUpdate struct {
	View           *core.Signal[LocalUpdateView]
	Selected       localbuild.Selection
	DaemonSelected devrelease.DaemonSelection
	appVersion     string
	manager        localbuild.Manager
	cancel         context.CancelFunc
	generation     int
}

// DaemonPinned reports whether a selected backend runs instead of the bundled one.
func (u *LocalUpdate) DaemonPinned() bool { return u.selectable(u.DaemonSelected.Current) }

// PreviousDaemon is the backend that restoring returns to; it is empty when that is the bundled one.
func (u *LocalUpdate) PreviousDaemon() devrelease.DaemonTarget {
	if prev := u.DaemonSelected.Previous; u.selectable(prev) {
		return prev
	}
	return devrelease.DaemonTarget{}
}

func (u *LocalUpdate) selectable(t devrelease.DaemonTarget) bool {
	return (t.ID != "" || t.Binary != "") && !backendrelease.Superseded(t, u.appVersion)
}

func (s *AppState) LocalRevision() string { return s.opts.LocalRevision }

func (s *AppState) initLocalUpdate(cx *core.Scope) {
	if !s.opts.AutoStartLocal || s.opts.DaemonURL != "" || os.Getenv("KAJI_DISABLE_LOCAL_UPDATE") == "1" {
		return
	}
	m, err := localbuild.Open(s.opts.LocalHomeDir)
	if err != nil {
		return
	}
	sel, err := m.Load()
	dsel, derr := m.LoadDaemonSelection()
	v := LocalUpdateView{}
	if err != nil {
		v.Error = err.Error()
	} else if derr != nil {
		v.Error = derr.Error()
	}
	u := &LocalUpdate{View: core.NewSignal(cx, v), Selected: sel, DaemonSelected: dsel, appVersion: core.App().Version, manager: m}
	s.LocalUpdate = u
	cx.Cleanup(u.stop)
}

func (u *LocalUpdate) stop() {
	u.generation++
	if u.cancel != nil {
		u.cancel()
		u.cancel = nil
	}
}

func (u *LocalUpdate) Cancel() {
	v := u.View.GetUntracked()
	u.stop()
	if v.Phase == LocalWaiting || v.Phase == LocalChecking || v.Phase == LocalSwapping {
		v.Phase = LocalReady
		u.View.Set(v)
		return
	}
	u.View.Set(LocalUpdateView{})
}

func (s *AppState) InspectLocalSource(dir string) {
	s.runLocalBuild(LocalUpdateView{Phase: LocalInspecting}, LocalConfirm, func(ctx context.Context) (localbuild.Target, error) {
		return localbuild.Inspect(ctx, dir)
	})
}

func (s *AppState) BuildLocalSource() {
	u := s.LocalUpdate
	v := u.View.GetUntracked()
	if v.Phase != LocalConfirm {
		return
	}
	v.Phase = LocalBuilding
	v.DaemonOnly = false
	s.runLocalBuild(v, LocalReady, func(ctx context.Context) (localbuild.Target, error) {
		return u.manager.Build(ctx, v.Target)
	})
}

// BuildLocalDaemon builds and probes only kaji-cli so the backend can be hot-swapped without restarting the UI.
func (s *AppState) BuildLocalDaemon() {
	u := s.LocalUpdate
	v := u.View.GetUntracked()
	if v.Phase != LocalConfirm {
		return
	}
	v.Phase = LocalBuilding
	v.DaemonOnly = true
	s.runLocalBuild(v, LocalReady, func(ctx context.Context) (localbuild.Target, error) {
		return u.manager.BuildDaemon(ctx, v.Target)
	})
}

func (s *AppState) runLocalBuild(v LocalUpdateView, done string, run func(context.Context) (localbuild.Target, error)) {
	u := s.LocalUpdate
	u.stop()
	token := u.generation
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	u.cancel = cancel
	u.View.Set(v)
	go func() {
		defer cancel()
		target, err := run(ctx)
		s.Scope.Post(func() {
			if token != u.generation {
				return
			}
			if err != nil {
				u.View.Set(LocalUpdateView{Error: err.Error()})
				return
			}
			u.View.Set(LocalUpdateView{Phase: done, DaemonOnly: v.DaemonOnly, Target: target})
		})
	}()
}

func (s *AppState) LocalManaged() bool {
	mode := s.Lifecycle.Mode.Get()
	return s.ActiveHostID.Get() == "local" && mode == string(localdaemon.ModeManaged) && s.ServerInfo.Get().Features.UpdateGate && s.Lifecycle.Updates.Current.Get().Phase == ""
}

// ApplyLocalDaemon freezes the running daemon, persists the backend selection, hot-swaps kaji-cli in place,
// and reconnects the active client without restarting the UI.
func (s *AppState) ApplyLocalDaemon() {
	u := s.LocalUpdate
	v := u.View.GetUntracked()
	if v.Phase != LocalReady || !v.DaemonOnly {
		return
	}
	cl, ld := s.Client(), s.localHandle()
	if cl == nil || ld == nil || ld.Mode() == localdaemon.ModeExternal {
		return
	}
	serverID := s.ServerInfo.GetUntracked().ServerID
	prevSel, restore := u.DaemonSelected, u.PreviousDaemon()
	u.stop()
	token := u.generation
	valid := func() bool {
		return s.ActiveNav.GetUntracked() == NavSettings && s.SettingsSection.GetUntracked() == SettingsAbout && s.Client() == cl && s.localHandle() == ld && s.ServerInfo.GetUntracked().ServerID == serverID && core.Untracked(s.Scope, s.LocalManaged)
	}
	var attempt func()
	attempt = func() {
		if token != u.generation {
			return
		}
		if !valid() {
			u.Cancel()
			return
		}
		v.Phase, v.Error = LocalChecking, ""
		u.View.Set(v)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		u.cancel = cancel
		go func() {
			defer cancel()
			var bin, ver string
			var nextSel devrelease.DaemonSelection
			var dt devrelease.DaemonTarget
			var err error
			if v.Rollback {
				if restore != (devrelease.DaemonTarget{}) {
					bin, ver, err = devrelease.VerifyDaemonTarget(s.opts.LocalHomeDir, restore)
					nextSel = devrelease.DaemonSelection{Current: restore}
				} else {
					bin = localdaemon.BundledCLI()
					ver = core.App().Version
					if bin == "" {
						err = localdaemon.ErrNoDaemonBinary
					}
				}
			} else {
				dt, err = u.manager.DaemonTarget(v.Target)
				if err == nil {
					bin, ver = dt.Binary, dt.Version
				}
			}
			if err == nil {
				err = devrelease.Settle(ctx, cl)
			}
			if err != nil {
				s.Scope.Post(func() {
					if token != u.generation || !valid() {
						if token == u.generation {
							u.Cancel()
						}
						return
					}
					if errors.Is(err, devrelease.ErrBusy) {
						v.Phase = LocalWaiting
						u.View.Set(v)
						s.Scope.AfterFunc(10*time.Second, attempt)
						return
					}
					v.Phase, v.Error = LocalReady, err.Error()
					u.View.Set(v)
				})
				return
			}

			// Re-verify UI context before performing the swap.
			proceed := make(chan bool, 1)
			s.Scope.Post(func() {
				if token != u.generation || !valid() {
					proceed <- false
					if token == u.generation {
						u.Cancel()
					}
					return
				}
				v.Phase = LocalSwapping
				u.View.Set(v)
				proceed <- true
			})
			if !<-proceed {
				devrelease.ReleaseGate(cl)
				return
			}

			if v.Rollback {
				err = u.manager.SaveDaemonSelection(nextSel)
			} else {
				nextSel, err = u.manager.SelectDaemon(dt)
			}
			if err != nil {
				devrelease.ReleaseGate(cl)
				s.Scope.Post(func() {
					if token != u.generation {
						return
					}
					v.Phase, v.Error = LocalReady, err.Error()
					u.View.Set(v)
				})
				return
			}

			res, swapErr := ld.ReplaceWith(bin, ver)
			if swapErr != nil || res.RolledBack {
				_ = u.manager.SaveDaemonSelection(prevSel)
			}
			if swapErr == nil {
				s.reconnectLocalDaemon(ld)
			}
			s.Scope.Post(func() {
				if token != u.generation {
					return
				}
				if swapErr != nil {
					v.Phase, v.Error = LocalReady, swapErr.Error()
					u.View.Set(v)
					return
				}
				if res.RolledBack {
					v.Phase, v.Error = LocalReady, fmt.Sprintf("updated backend failed to start; rolled back to %s", res.Version)
					u.View.Set(v)
					return
				}
				u.DaemonSelected = nextSel
				u.View.Set(LocalUpdateView{})
			})
		}()
	}
	attempt()
}

func (s *AppState) RestartLocalBuild() {
	u := s.LocalUpdate
	v := u.View.GetUntracked()
	if v.Phase != LocalReady || v.DaemonOnly {
		return
	}
	cl, ld := s.Client(), s.localHandle()
	if cl == nil || ld == nil || ld.Mode() == localdaemon.ModeExternal {
		return
	}
	server, session := s.ServerInfo.GetUntracked().ServerID, s.SelectedSessionID.GetUntracked()
	u.stop()
	token := u.generation
	valid := func() bool {
		return s.ActiveNav.GetUntracked() == NavSettings && s.SettingsSection.GetUntracked() == SettingsAbout && s.Client() == cl && s.localHandle() == ld && s.ServerInfo.GetUntracked().ServerID == server && s.SelectedSessionID.GetUntracked() == session && core.Untracked(s.Scope, s.LocalManaged)
	}
	var attempt func()
	attempt = func() {
		if token != u.generation {
			return
		}
		if !valid() {
			u.Cancel()
			return
		}
		v.Phase, v.Error = LocalChecking, ""
		u.View.Set(v)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		u.cancel = cancel
		go func() {
			defer cancel()
			plan, err := u.manager.Prepare(u.Selected, v.Target)
			if err == nil {
				err = devrelease.Settle(ctx, cl)
			}
			s.Scope.Post(func() {
				if token != u.generation || !valid() {
					if err == nil {
						go devrelease.ReleaseGate(cl)
					}
					if token == u.generation {
						u.Cancel()
					}
					return
				}
				if errors.Is(err, devrelease.ErrBusy) {
					v.Phase = LocalWaiting
					u.View.Set(v)
					s.Scope.AfterFunc(10*time.Second, attempt)
					return
				}
				if err == nil {
					err = u.manager.Start(plan, server, session)
					if err == nil {
						// Keep the running backend alive for the restarted UI to adopt immediately, and release the restart hold so it stays responsive.
						_ = devrelease.ReleaseGate(cl)
						ld.SetKeepRunning(true)
						s.Scope.Quit()
						return
					}
					go devrelease.ReleaseGate(cl)
				}
				v.Phase, v.Error = LocalReady, err.Error()
				u.View.Set(v)
			})
		}()
	}
	attempt()
}
