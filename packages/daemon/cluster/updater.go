//go:build !js && !ios && !android

package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// firstCheck lets a daemon that just started settle before it looks for a newer one.
	firstCheck = time.Minute
	// busyRetry is how soon a busy daemon is asked again.
	busyRetry = time.Minute
)

// Updater finds newer releases for a standalone daemon, downloads and checks them, and offers them to the balancer, which decides and rolls them in. It runs in the active member, so each release brings its own updater.
type Updater struct {
	// Home keeps the record of the last attempt, and Version is the version that runs.
	Home, Version string
	Config        func() protocol.AutoUpdateConfig
	// Latest returns the version of the newest release.
	Latest func(ctx context.Context) (string, error)
	// Fetch downloads a release, checks its signature and tries it out.
	Fetch func(ctx context.Context, version string) (devrelease.DaemonTarget, error)
	// Replace offers a target to the balancer (see Client.Replace).
	Replace func(ctx context.Context, target devrelease.DaemonTarget) error
	// Failed reports a release that does not run here, once. rolledBack says that it did and is gone again. It may be nil.
	Failed func(version, reason string, rolledBack bool)
	// Changed hears of every new state, one at a time. It may be nil.
	Changed func(protocol.AutoUpdateStatus)
	Log     *slog.Logger
	// now wakes Run after Check.
	now chan struct{}

	mu     sync.Mutex
	status protocol.AutoUpdateStatus
	// asked is set until a check that a client asked for has an outcome.
	asked bool
	// ready is the release that waits for the daemon to become idle.
	ready devrelease.DaemonTarget
}

// attempt is the record of a release that was about to take over. It is written before the change and removed once the release has proven itself, so any other daemon that finds it knows that the release failed here, even after a crash.
type attempt struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
	Error   string    `json:"error,omitempty"`
	// Told is set once Failed was called for it.
	Told bool `json:"told,omitempty"`
}

func (u *Updater) recordPath() string { return filepath.Join(u.Home, "auto-update.json") }

func (u *Updater) lastAttempt() (attempt, bool) {
	var a attempt
	data, err := os.ReadFile(u.recordPath())
	if err != nil || json.Unmarshal(data, &a) != nil {
		return attempt{}, false
	}
	return a, true
}

// Status returns what the updater does.
func (u *Updater) Status() protocol.AutoUpdateStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.status
}

func (u *Updater) set(state, latest, detail string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if latest == "" {
		latest = u.status.Latest
	}
	changed := state != u.status.State || detail != u.status.Detail
	if changed {
		u.Log.Info("auto-update", "state", state, "latest", latest, "detail", detail)
	}
	now := time.Now().UTC()
	u.status = protocol.AutoUpdateStatus{State: state, Latest: latest, Detail: detail, CheckedAt: &now}
	if changed && u.Changed != nil {
		u.Changed(u.status)
	}
}

// NewUpdater prepares u to run.
func NewUpdater(u *Updater) *Updater {
	u.now = make(chan struct{}, 1)
	return u
}

// Check makes Run look for a release now and install it even when auto-update is off or the release failed before. A pinned build stays.
func (u *Updater) Check() error {
	if u.pinned() {
		return errors.New("a local build is selected with `kaji daemon swap`; it stays until another one is selected")
	}
	u.mu.Lock()
	u.asked = true
	u.mu.Unlock()
	u.set(protocol.AutoUpdateChecking, "", "")
	select {
	case u.now <- struct{}{}:
	default:
	}
	return nil
}

func (u *Updater) pinned() bool {
	sel, err := devrelease.LoadDaemonSelection(u.Home)
	return err == nil && !backendrelease.CanUpdate(sel.Current, u.Version)
}

// Skip records that version is not to be installed again, for the reason given; the returned function takes that back.
func Skip(home, version, reason string) (undo func(), err error) {
	u := Updater{Home: home}
	before, had := u.lastAttempt()
	if err := devrelease.WriteJSON(u.recordPath(), attempt{Version: version, At: time.Now().UTC(), Error: reason}); err != nil {
		return nil, err
	}
	return func() {
		if had {
			_ = devrelease.WriteJSON(u.recordPath(), before)
			return
		}
		_ = os.Remove(u.recordPath())
	}, nil
}

// Run looks for newer releases until ctx ends.
func (u *Updater) Run(ctx context.Context) {
	proven := time.NewTimer(trialPeriod)
	defer proven.Stop()
	timer := time.NewTimer(firstCheck)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-proven.C:
			u.confirm()
		case <-u.now:
			timer.Reset(u.Step(ctx))
		case <-timer.C:
			wait := u.Step(ctx)
			// Hosts must not all ask at the same moment.
			timer.Reset(wait + rand.N(wait/10+1))
		}
	}
}

// confirm forgets the attempt that led to the running version, which works.
func (u *Updater) confirm() {
	if a, ok := u.lastAttempt(); ok && a.Version == u.Version {
		_ = os.Remove(u.recordPath())
	}
}

func (u *Updater) failed(version, reason string, rolledBack bool) {
	if u.Failed != nil {
		u.Failed(version, reason, rolledBack)
	}
}

// Step looks for a newer release once, lets it take over if it can, and returns when to look again.
func (u *Updater) Step(ctx context.Context) time.Duration {
	cfg := u.Config()
	u.mu.Lock()
	asked := u.asked
	u.asked = false
	u.mu.Unlock()
	if !cfg.Enabled && !asked {
		u.set(protocol.AutoUpdateOff, "", "")
		return cfg.Interval()
	}
	if u.pinned() {
		u.set(protocol.AutoUpdatePinned, "", "the build selected with `kaji daemon swap` stays")
		return cfg.Interval()
	}
	latest, err := u.Latest(ctx)
	if err != nil {
		u.set(protocol.AutoUpdateError, "", err.Error())
		return cfg.Interval()
	}
	if !backendrelease.Newer(latest, u.Version) {
		u.set(protocol.AutoUpdateCurrent, latest, "")
		return cfg.Interval()
	}
	if a, ok := u.lastAttempt(); ok && a.Version == latest && !asked {
		detail := a.Error
		if detail == "" {
			detail = "it took over and did not keep running"
		}
		if !a.Told {
			a.Told = true
			// Without the record it would be reported again and again.
			if devrelease.WriteJSON(u.recordPath(), a) == nil {
				u.failed(latest, detail, true)
			}
		}
		u.set(protocol.AutoUpdateFailed, latest, detail+"; waiting for a newer release")
		return cfg.Interval()
	}
	if u.ready.Version != latest {
		u.set(protocol.AutoUpdateInstalling, latest, "")
		target, err := u.Fetch(ctx, latest)
		if err != nil {
			u.set(protocol.AutoUpdateError, latest, err.Error())
			return cfg.Interval()
		}
		u.ready = target
	}
	if err := devrelease.WriteJSON(u.recordPath(), attempt{Version: latest, At: time.Now().UTC()}); err != nil {
		// Without the record a broken release would be tried again and again.
		u.set(protocol.AutoUpdateError, latest, err.Error())
		return cfg.Interval()
	}
	err = u.Replace(ctx, u.ready)
	var busy *BusyError
	switch {
	case err == nil, ctx.Err() != nil:
		// This daemon has closed.
		return cfg.Interval()
	case errors.As(err, &busy):
		_ = os.Remove(u.recordPath())
		u.mu.Lock()
		u.asked = u.asked || asked
		u.mu.Unlock()
		u.set(protocol.AutoUpdateWaiting, latest, busy.Error())
		return busyRetry
	}
	_ = devrelease.WriteJSON(u.recordPath(), attempt{Version: latest, At: time.Now().UTC(), Error: err.Error(), Told: true})
	u.failed(latest, err.Error(), false)
	u.ready = devrelease.DaemonTarget{}
	u.set(protocol.AutoUpdateFailed, latest, err.Error())
	return cfg.Interval()
}
