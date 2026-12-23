//go:build !js && !ios && !android

package state

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/updater"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
)

// NSGo owns discovery, signature verification of the app feed, phased rollouts and installation on quit. Take only the companion of the release it offered.
func (s *AppState) WatchBackendReleases(cx *core.Scope) {
	if s.opts.BackendKey.Ed25519() == nil {
		return
	}
	u := s.Lifecycle.Updates
	// CheckDaily owns the check interval and retry policy, including when a desktop app stays open overnight.
	var check func()
	check = func() {
		updater.CheckDaily(cx)
		cx.AfterFunc(time.Hour, check)
	}
	cx.AfterFunc(time.Hour, check)
	var lastVersion string
	var lastCheck time.Time
	cx.Effect(func() {
		st := updater.Status(cx)
		current := s.ServerInfo.Get().Version
		version := st.Available.Version
		up := u.Current.Get()
		if up.release != nil && up.Phase == UpdateWaiting && (version != up.To || !st.AutomaticChecks || !st.AutomaticDownloads) {
			lastVersion = ""
			u.Current.Set(DaemonUpdate{})
			return
		}
		if !s.backendEligible(st) || up.Phase != "" || !backendrelease.Newer(version, current) || u.failed.Get() == version {
			return
		}
		if lastVersion == version && lastCheck.Equal(st.LastCheck) {
			return
		}
		ld := s.localHandle()
		if ld == nil || ld.PendingUpdate() != nil {
			return
		}
		lastVersion, lastCheck = version, st.LastCheck
		ctx, cancel := context.WithTimeout(u.lifetime, 30*time.Second)
		go func() {
			defer cancel()
			sel, err := devrelease.LoadDaemonSelection(s.opts.LocalHomeDir)
			if err != nil || !backendrelease.CanUpdate(sel.Current, core.App().Version) {
				return
			}
			release, err := backendrelease.Check(ctx, s.opts.BackendKey, version)
			if err != nil {
				slog.Warn("Checking signed backend release", "error", err)
				return
			}
			s.Scope.Post(func() {
				up := DaemonUpdate{release: &release, From: current, To: version, Phase: UpdateWaiting}
				if s.localHandle() == ld && u.Current.GetUntracked().Phase == "" && s.canApplyRelease(up) {
					u.Current.Set(up)
				}
			})
		}()
	})
}

func (s *AppState) backendEligible(st updater.State) bool {
	if st.Capability.Managed != updater.ManagedSelf || !st.AutomaticChecks || !st.AutomaticDownloads {
		return false
	}
	if os.Getenv("KAJI_CLI_PATH") != "" || os.Getenv("KAJI_DISABLE_LOCAL_UPDATE") == "1" || s.opts.LocalRevision != "" || s.opts.DaemonURL != "" {
		return false
	}
	if s.ActiveHostID.Get() != "local" || s.ConnStatus.Get() != "connected" || s.Lifecycle.Mode.Get() != string(localdaemon.ModeManaged) || !s.ServerInfo.Get().Features.UpdateGate {
		return false
	}
	return s.LocalUpdate == nil || s.LocalUpdate.View.Get().Phase == ""
}

func (s *AppState) canApplyRelease(up DaemonUpdate) bool {
	st := updater.Status(s.Scope)
	return s.backendEligible(st) && st.Available.Version == up.To && s.ServerInfo.Get().Version == up.From
}

// Complete all network I/O and run the isolated handshake before acquiring the live daemon's restart gate.
func (s *AppState) stageBackend(ctx context.Context, ld *localdaemon.Handle, up DaemonUpdate) (func() (localdaemon.ReplaceResult, error), error) {
	home := s.opts.LocalHomeDir
	target, err := up.release.Stage(ctx, home)
	if err != nil {
		return nil, err
	}
	info, err := devrelease.ProbeBinary(ctx, target.Binary)
	if err != nil {
		return nil, err
	}
	if info.Version != target.Version || !info.Features.UpdateGate {
		return nil, errors.New("downloaded backend failed version or capability check")
	}
	return func() (localdaemon.ReplaceResult, error) {
		previous, err := devrelease.LoadDaemonSelection(home)
		if err != nil {
			return localdaemon.ReplaceResult{}, err
		}
		if !backendrelease.CanUpdate(previous.Current, core.App().Version) || os.Getenv("KAJI_CLI_PATH") != "" {
			return localdaemon.ReplaceResult{}, errors.New("local backend selection changed")
		}
		bin, version, err := devrelease.VerifyDaemonTarget(home, target)
		if err != nil {
			return localdaemon.ReplaceResult{}, err
		}
		selected, err := devrelease.SelectDaemon(home, target)
		if err != nil {
			return localdaemon.ReplaceResult{}, err
		}
		res, err := ld.ReplaceWith(bin, version)
		if err != nil || res.RolledBack {
			return res, errors.Join(err, devrelease.SaveDaemonSelection(home, previous))
		}
		s.Scope.Post(func() {
			if u := s.LocalUpdate; u != nil {
				u.DaemonSelected = selected
			}
		})
		return res, nil
	}, nil
}
