//go:build !js && !ios && !android

package state

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/apps/kaji/internal/localbuild"
	"github.com/yldm/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/devrelease"
)

const (
	LocalInspecting = "inspect"
	LocalConfirm    = "confirm"
	LocalBuilding   = "build"
	LocalReady      = "ready"
	LocalChecking   = "check"
	LocalWaiting    = "wait"
)

type LocalUpdateView struct {
	Phase, Error string
	Rollback     bool
	Target       localbuild.Target
}

type LocalUpdate struct {
	View       *core.Signal[LocalUpdateView]
	Selected   localbuild.Selection
	manager    localbuild.Manager
	cancel     context.CancelFunc
	generation int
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
	v := LocalUpdateView{}
	if err != nil {
		v.Error = err.Error()
	}
	u := &LocalUpdate{View: core.NewSignal(cx, v), Selected: sel, manager: m}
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
	if v.Phase == LocalWaiting || v.Phase == LocalChecking {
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
	s.runLocalBuild(v, LocalReady, func(ctx context.Context) (localbuild.Target, error) {
		return u.manager.Build(ctx, v.Target)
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
			u.View.Set(LocalUpdateView{Phase: done, Target: target})
		})
	}()
}

func (s *AppState) LocalManaged() bool {
	mode := s.Lifecycle.Mode.Get()
	return s.ActiveHostID.Get() == "local" && (mode == string(localdaemon.ModeEmbedded) || mode == string(localdaemon.ModeManaged)) && s.ServerInfo.Get().Features.UpdateGate && s.Lifecycle.Updates.Current.Get().Phase == ""
}

func cancelLocalGate(cl *client.Client) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = cl.CancelPrepareRestart(ctx)
}

func (s *AppState) RestartLocalBuild() {
	u := s.LocalUpdate
	v := u.View.GetUntracked()
	if v.Phase != LocalReady {
		return
	}
	cl, ld := s.Client(), s.localHandle()
	if cl == nil || ld == nil || ld.Mode() == localdaemon.ModeExternal {
		return
	}
	server, agent := s.ServerInfo.GetUntracked().ServerID, s.SelectedAgentID.GetUntracked()
	u.stop()
	token := u.generation
	valid := func() bool {
		return s.ActiveNav.GetUntracked() == NavSettings && s.SettingsSection.GetUntracked() == SettingsAbout && s.Client() == cl && s.localHandle() == ld && s.ServerInfo.GetUntracked().ServerID == server && s.SelectedAgentID.GetUntracked() == agent && core.Untracked(s.Scope, s.LocalManaged)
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
				_, err = devrelease.Freeze(ctx, cl)
			}
			s.Scope.Post(func() {
				if token != u.generation || !valid() {
					if err == nil {
						go cancelLocalGate(cl)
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
					err = u.manager.Start(plan, server, agent)
					if err == nil {
						ld.PreserveForUpdate()
						s.Scope.Quit()
						return
					}
					go cancelLocalGate(cl)
				}
				v.Phase, v.Error = LocalReady, err.Error()
				u.View.Set(v)
			})
		}()
	}
	attempt()
}
