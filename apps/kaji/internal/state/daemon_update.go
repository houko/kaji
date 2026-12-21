package state

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Idle-gated daemon updates (Alma's auto-update-idle-restart): when the app finds its managed daemon at another version, it keeps using it and replaces it only once no agent works, at most update_restart_window.max_per_day times a day, rolling back when the new version does not come up.

// Phases of a DaemonUpdate.
const (
	UpdateWaiting    = "waiting"
	UpdatePreparing  = "preparing"
	UpdateReplacing  = "replacing"
	UpdateFailed     = "failed"
	UpdateRolledBack = "rolled_back"
)

// updateRetryDelay spaces the attempts to prepare a restart after the daemon was not ready, so a daemon that keeps finding work does not get asked in a loop.
const updateRetryDelay = 30 * time.Second

// DaemonUpdate is the local daemon's pending update, shown as the sidebar's update notice; the zero value means none.
type DaemonUpdate struct {
	release *backendrelease.Release
	From    string
	To      string
	Phase   string
	// RetryAt is when the daily restart cap lets the update go ahead; zero while the cap allows it.
	RetryAt time.Time
	// Error says why the update failed; empty for a version that failed earlier.
	Error   string
	LogPath string
}

// DaemonUpdates holds the local daemon's pending update and the active host's busy report.
type DaemonUpdates struct {
	lifetime context.Context
	Current  *core.Signal[DaemonUpdate]
	// Busy is the active host's daemon.busy report; zero from daemons without the update gate.
	Busy *core.Signal[protocol.DaemonBusy]
	// ConfirmOpen shows the confirmation listing the work Restart now stops.
	ConfirmOpen *core.Signal[bool]

	// restarts are this day's update restarts, for the daily cap.
	restarts *core.Persisted[[]time.Time]
	// failed is the version whose daemon did not come up; it is not tried again until a newer one is offered.
	failed *core.Persisted[string]
	// tick re-evaluates the update when a wait (cap or retry delay) ends.
	tick      *core.Signal[int]
	notBefore time.Time
	stopWake  func() bool
}

func newDaemonUpdates(cx *core.Scope) *DaemonUpdates {
	return &DaemonUpdates{
		lifetime:    cx.Context(),
		Current:     core.NewSignal(cx, DaemonUpdate{}),
		Busy:        core.NewSignalFunc(cx, protocol.DaemonBusy{}, nil),
		ConfirmOpen: core.NewSignal(cx, false),
		restarts:    core.NewPersisted(cx, "kaji.daemon.updateRestarts", []time.Time(nil), core.PersistOptions{}),
		failed:      core.NewPersisted(cx, "kaji.daemon.failedUpdateVersion", "", core.PersistOptions{}),
		tick:        core.NewSignal(cx, 0),
	}
}

// offerDaemonUpdate shows the update Launch found pending, or clears the notice when there is none. A version that failed before waits for a newer one; its notice still offers Restart now.
func (s *AppState) offerDaemonUpdate(p *localdaemon.PendingUpdate) {
	u := s.Lifecycle.Updates
	if p == nil {
		u.Current.Set(DaemonUpdate{})
		return
	}
	phase := UpdateWaiting
	if u.failed.Get() == p.To {
		phase = UpdateFailed
	}
	u.Current.Set(DaemonUpdate{From: p.From, To: p.To, Phase: phase})
}

// WatchDaemonUpdate replaces the local daemon with the app's version as soon as it is idle and the daily cap allows.
func (s *AppState) WatchDaemonUpdate(cx *core.Scope) {
	u := s.Lifecycle.Updates
	cx.Effect(func() {
		_ = u.tick.Get()
		up := u.Current.Get()
		ready := s.ConnStatus.Get() == "connected" && s.ActiveHostID.Get() == "local" && !s.LocalDaemonBusy()
		maxPerDay := s.DaemonConfig.Get().UpdateRestartWindow.EffectiveMaxPerDay()
		restarts := u.restarts.Get()
		if up.Phase != UpdateWaiting || !ready {
			return
		}
		if up.release != nil && !s.canApplyRelease(up) {
			return
		}
		cx.Untrack(func() { s.considerDaemonUpdate(up, maxPerDay, restarts) })
	})
}

func (s *AppState) considerDaemonUpdate(up DaemonUpdate, maxPerDay int, restarts []time.Time) {
	u := s.Lifecycle.Updates
	now := time.Now()
	if now.Before(u.notBefore) {
		s.wakeDaemonUpdate(u.notBefore)
		return
	}
	if ok, retryAt := localdaemon.UpdateRestartAllowed(restarts, maxPerDay, now); !ok {
		if !up.RetryAt.Equal(retryAt) {
			up.RetryAt = retryAt
			u.Current.Set(up)
		}
		s.wakeDaemonUpdate(retryAt)
		return
	}
	s.runDaemonUpdate(false)
}

// wakeDaemonUpdate re-evaluates the update at t.
func (s *AppState) wakeDaemonUpdate(t time.Time) {
	u := s.Lifecycle.Updates
	if u.stopWake != nil {
		u.stopWake()
	}
	u.stopWake = time.AfterFunc(time.Until(t), func() {
		s.Scope.Post(func() { u.tick.Set(u.tick.GetUntracked() + 1) })
	}).Stop
}

// LocalDaemonBusy reports whether the active host's daemon runs work a restart would cut short: its daemon.busy report, or running agents for a daemon that predates it.
func (s *AppState) LocalDaemonBusy() bool {
	if s.ServerInfo.Get().Features.UpdateGate {
		return s.Lifecycle.Updates.Busy.Get().Busy
	}
	return len(s.RunningAgentTitles()) > 0
}

// RunningAgentTitles names the agents working on a turn on the active host.
func (s *AppState) RunningAgentTitles() []string {
	var out []string
	for _, a := range s.Agents.Get() {
		if !a.Archived && (a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing) {
			out = append(out, a.Title)
		}
	}
	return out
}

// RestartDaemonForUpdate replaces the local daemon now, stopping any work it runs; the notice's Restart now calls it after the confirmation.
func (s *AppState) RestartDaemonForUpdate() {
	s.Lifecycle.Updates.ConfirmOpen.Set(false)
	s.runDaemonUpdate(true)
}

// runDaemonUpdate asks the daemon to settle (unless forced) and replaces it. It runs on the engine goroutine and does its work in the background.
func (s *AppState) runDaemonUpdate(force bool) {
	u := s.Lifecycle.Updates
	up := u.Current.GetUntracked()
	ld := s.localHandle()
	// The swap reconnects to the local host, so it runs only while that host is active.
	if up.Phase == UpdatePreparing || up.Phase == UpdateReplacing || ld == nil || s.ActiveHostID.GetUntracked() != "local" {
		return
	}
	if up.release == nil && ld.PendingUpdate() == nil || up.release != nil && !s.canApplyRelease(up) {
		return
	}
	cl := s.Client()
	gated := s.ServerInfo.GetUntracked().Features.UpdateGate
	up.Phase, up.RetryAt, up.Error = UpdatePreparing, time.Time{}, ""
	u.Current.Set(up)
	lifetime := u.lifetime
	go func() {
		replace := ld.Replace
		if up.release != nil {
			ctx, cancel := context.WithTimeout(lifetime, 5*time.Minute)
			run, err := s.stageBackend(ctx, ld, up)
			cancel()
			if err != nil {
				s.Scope.Post(func() {
					if u.Current.GetUntracked() == up {
						up.Phase, up.Error = UpdateFailed, err.Error()
						u.Current.Set(up)
					}
				})
				return
			}
			replace = run
		}
		if gated && cl != nil && !force {
			ctx, cancel := context.WithTimeout(lifetime, protocol.DefaultPrepareRestartWait+30*time.Second)
			res, err := cl.PrepareRestart(ctx, time.Now().Add(protocol.DefaultPrepareRestartWait))
			cancel()
			if err != nil || !res.Ready {
				s.Scope.Post(func() {
					if u.Current.GetUntracked() != up {
						return
					}
					u.notBefore = time.Now().Add(updateRetryDelay)
					if err == nil {
						u.Busy.Set(res.Busy)
					}
					up.Phase = UpdateWaiting
					u.Current.Set(up)
				})
				return
			}
		}
		proceed := make(chan bool, 1)
		s.Scope.Post(func() {
			if u.Current.GetUntracked() != up || s.Client() != cl || s.localHandle() != ld || s.ActiveHostID.GetUntracked() != "local" || up.release != nil && !s.canApplyRelease(up) {
				if u.Current.GetUntracked() == up {
					u.Current.Set(DaemonUpdate{})
				}
				proceed <- false
				return
			}
			up.Phase = UpdateReplacing
			u.Current.Set(up)
			now := time.Now()
			_ = u.restarts.Update(func(h []time.Time) []time.Time { return append(localdaemon.PruneRestartHistory(h, now), now) })
			proceed <- true
		})
		select {
		case <-lifetime.Done():
			return
		case ok := <-proceed:
			if !ok {
				if gated && cl != nil && !force {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					_, _ = cl.CancelPrepareRestart(ctx)
				}
				return
			}
		}
		res, err := replace()
		if err != nil && gated && cl != nil && !force {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = cl.CancelPrepareRestart(ctx)
		}
		if err == nil {
			s.reconnectLocalDaemon(ld)
		}
		s.Scope.Post(func() { s.finishDaemonUpdate(up, res, err) })
	}()
}

// finishDaemonUpdate shows how the replacement went: nothing on success, a rollback or a failure with the daemon log otherwise. A version that did not come up is remembered so it is not tried again on its own.
func (s *AppState) finishDaemonUpdate(up DaemonUpdate, res localdaemon.ReplaceResult, err error) {
	u := s.Lifecycle.Updates
	switch {
	case err != nil:
		if errors.Is(err, localdaemon.ErrReplaceFailed) {
			_ = u.failed.Set(up.To)
		}
		up.Phase, up.Error, up.LogPath = UpdateFailed, err.Error(), res.LogPath
		u.Current.Set(up)
	case res.RolledBack:
		_ = u.failed.Set(up.To)
		u.Current.Set(DaemonUpdate{From: res.Version, To: up.To, Phase: UpdateRolledBack, LogPath: res.LogPath})
	default:
		_ = u.failed.Set("")
		u.Current.Set(DaemonUpdate{})
	}
}

// DismissDaemonUpdate hides a failed or rolled-back update's notice.
func (s *AppState) DismissDaemonUpdate() {
	u := s.Lifecycle.Updates
	if p := u.Current.GetUntracked().Phase; p == UpdateFailed || p == UpdateRolledBack {
		u.Current.Set(DaemonUpdate{})
	}
}

// reconnectLocalDaemon points the local host at the daemon the handle now serves and connects to it. It runs off the engine goroutine.
func (s *AppState) reconnectLocalDaemon(ld *localdaemon.Handle) {
	url, mode, pid := ld.WSURL(), string(ld.Mode()), ld.PID()
	s.Scope.Post(func() {
		s.Lifecycle.Mode.Set(mode)
		s.Lifecycle.PID.Set(pid)
		hosts := append([]HostEntry(nil), s.Hosts.GetUntracked()...)
		if len(hosts) > 0 && hosts[0].ID == "local" {
			hosts[0].URL = url
			s.Hosts.Set(hosts)
		}
	})
	s.ConnectHost(HostEntry{ID: "local", Name: "Local", URL: url, IsLocal: true})
	s.RefreshDaemonStatus()
}

// refreshDaemonBusy loads the busy report of a newly connected host; a daemon without the update gate reports none.
func (s *AppState) refreshDaemonBusy(cl *client.Client) {
	if !cl.ServerInfo().Features.UpdateGate {
		s.Scope.Post(func() { s.Lifecycle.Updates.Busy.Set(protocol.DaemonBusy{}) })
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		b, err := cl.DaemonBusy(ctx)
		if err != nil {
			b = protocol.DaemonBusy{}
		}
		s.Scope.Post(func() {
			if s.Client() == cl {
				s.Lifecycle.Updates.Busy.Set(b)
			}
		})
	}()
}

// handleDaemonBusyChanged applies a daemon.busy.changed push.
func (s *AppState) handleDaemonBusyChanged(data json.RawMessage) {
	var b protocol.DaemonBusy
	if json.Unmarshal(data, &b) == nil {
		s.Scope.Post(func() { s.Lifecycle.Updates.Busy.Set(b) })
	}
}

// SetUpdateRestartsPerDay saves the daily cap on update restarts in the active host's daemon config.
func (s *AppState) SetUpdateRestartsPerDay(n int) {
	if s.Client() == nil {
		return
	}
	s.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.UpdateRestartWindow.MaxPerDay = n }, nil)
}
