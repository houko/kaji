//go:build !js && !ios && !android

package localdaemon

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
)

// PendingUpdate returns the update waiting to replace the adopted daemon, or nil.
func (h *Handle) PendingUpdate() *PendingUpdate {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pending == nil {
		return nil
	}
	p := *h.pending
	return &p
}

// Replace stops the adopted daemon, keeping its terminals in their PTY workers, and starts this app's bundled CLI in its place. When the new daemon does not answer /health within HealthTimeout, the previous binary is started again if it still exists and differs from the bundled one; otherwise the error wraps ErrReplaceFailed and names the log. The caller makes sure the daemon is idle first (daemon.prepare_restart).
func (h *Handle) Replace() (ReplaceResult, error) {
	pending := h.PendingUpdate()
	if pending == nil {
		return ReplaceResult{}, errors.New("no daemon update is pending")
	}
	h.mu.Lock()
	home := h.home
	timeout := h.startTimeout
	h.mu.Unlock()
	if timeout <= 0 || timeout > HealthTimeout {
		timeout = HealthTimeout
	}
	logPath := ""
	if mgr, err := config.Open(home); err == nil {
		logPath = mgr.LogPath()
	}
	if err := h.stop(true); err != nil {
		return ReplaceResult{LogPath: logPath}, fmt.Errorf("stop daemon %s: %w", pending.From, err)
	}
	next, err := StartManaged(home, "", timeout)
	if err == nil {
		h.adopt(next)
		return ReplaceResult{Version: pending.To, LogPath: logPath}, nil
	}
	startErr := err
	if !canRollBack(pending.Executable) {
		stopUnhealthy(home)
		return ReplaceResult{LogPath: logPath}, fmt.Errorf("%w (%v); see %s", ErrReplaceFailed, startErr, logPath)
	}
	stopUnhealthy(home)
	res, err := control.Start(control.StartOptions{Home: home, Binary: pending.Executable, Args: []string{"--desktop-managed"}, Timeout: timeout})
	if err != nil {
		return ReplaceResult{LogPath: logPath}, fmt.Errorf("%w (%v), and daemon %s did not start again (%v); see %s", ErrReplaceFailed, startErr, pending.From, err, logPath)
	}
	h.adopt(&Handle{addr: res.Instance.ListenAddr, pid: res.Instance.PID})
	return ReplaceResult{Version: res.Instance.Version, RolledBack: true, LogPath: logPath}, nil
}

// stopUnhealthy stops a new daemon that started but never answered /health, so it neither holds the home's lock against the previous one nor lingers.
func stopUnhealthy(home string) {
	_, _ = control.Stop(home, control.StopOptions{Timeout: 3 * time.Second, Force: true})
}

// adopt points the handle at the daemon next now serves the home; the update is no longer pending.
func (h *Handle) adopt(next *Handle) {
	h.mu.Lock()
	h.mode = ModeManaged
	h.addr = next.addr
	h.pid = next.pid
	h.pending = nil
	h.mu.Unlock()
}

// canRollBack reports whether the previous daemon binary can be started again: it must still exist and not be the bundled CLI, which now holds the version that failed.
func canRollBack(exe string) bool {
	if exe == "" || !isExecutable(exe) {
		return false
	}
	bundled := BundledCLI()
	if bundled == "" {
		return true
	}
	a, errA := os.Stat(exe)
	b, errB := os.Stat(bundled)
	return errA == nil && errB == nil && !os.SameFile(a, b)
}
