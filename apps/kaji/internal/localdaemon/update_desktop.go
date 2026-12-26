//go:build !js && !ios && !android

package localdaemon

import (
	"errors"
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/store"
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

// Replace stops the adopted daemon, keeping its terminals in their PTY workers, and starts the active kaji-cli in its place.
func (h *Handle) Replace() (ReplaceResult, error) {
	pending := h.PendingUpdate()
	if pending == nil {
		return ReplaceResult{}, errors.New("no daemon update is pending")
	}
	h.mu.Lock()
	home := h.home
	h.mu.Unlock()
	bin := ActiveCLI(home)
	if bin == "" {
		return ReplaceResult{}, ErrNoDaemonBinary
	}
	return h.ReplaceWith(bin, pending.To)
}

// ReplaceWith hot-swaps the running daemon with binary on the same listen address, keeping PTY workers alive.
// If binary does not become healthy within HealthTimeout, ReplaceWith automatically rolls back to the previous
// executable when it still exists and differs from binary. The caller ensures the daemon is idle first.
func (h *Handle) ReplaceWith(binary, targetVersion string) (ReplaceResult, error) {
	if h == nil {
		return ReplaceResult{}, errors.New("no local daemon handle")
	}
	if binary == "" || !isExecutable(binary) {
		return ReplaceResult{}, ErrNoDaemonBinary
	}
	h.mu.Lock()
	home := h.home
	addr := h.addr
	timeout := h.startTimeout
	var pending *PendingUpdate
	if h.pending != nil {
		p := *h.pending
		pending = &p
	}
	h.mu.Unlock()
	if timeout <= 0 || timeout > HealthTimeout {
		timeout = HealthTimeout
	}
	// Nothing could be started again on a home whose config or database this version refuses, so the running daemon stays.
	mgr, err := config.Open(home)
	if err != nil {
		return ReplaceResult{}, err
	}
	if err := store.CheckReadable(mgr.HomeDir()); err != nil {
		return ReplaceResult{}, err
	}
	logPath := mgr.LogPath()

	prevExe, prevVersion, listenAddr := "", "", addr
	if inst, ok, err := control.Find(home); err == nil && ok {
		prevExe = inst.Executable
		prevVersion = inst.Version
		if inst.ListenAddr != "" {
			listenAddr = inst.ListenAddr
		}
	}
	if prevExe == "" && pending != nil {
		prevExe = pending.Executable
	}
	if prevVersion == "" && pending != nil {
		prevVersion = pending.From
	}

	if err := h.stop(true); err != nil {
		return ReplaceResult{LogPath: logPath}, fmt.Errorf("stop daemon %s: %w", prevVersion, err)
	}

	args := []string{"--desktop-managed"}
	if listenAddr != "" {
		args = append([]string{"--listen", listenAddr}, args...)
	}
	res, err := control.Start(control.StartOptions{Home: home, Binary: binary, Args: args, Timeout: timeout})
	if err == nil {
		h.adopt(&Handle{addr: res.Instance.ListenAddr, pid: res.Instance.PID})
		ver := res.Instance.Version
		if ver == "" {
			ver = targetVersion
		}
		return ReplaceResult{Version: ver, LogPath: logPath}, nil
	}
	startErr := err
	stopUnhealthy(home)
	if !canRollBackTo(prevExe, binary) {
		return ReplaceResult{LogPath: logPath}, fmt.Errorf("%w (%v); see %s", ErrReplaceFailed, startErr, logPath)
	}
	res, err = control.Start(control.StartOptions{Home: home, Binary: prevExe, Args: args, Timeout: timeout})
	if err != nil {
		return ReplaceResult{LogPath: logPath}, fmt.Errorf("%w (%v), and daemon %s did not start again (%v); see %s", ErrReplaceFailed, startErr, prevVersion, err, logPath)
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

// canRollBackTo reports whether prevExe can be started again after failedBinary did not come up.
func canRollBackTo(prevExe, failedBinary string) bool {
	if prevExe == "" || !isExecutable(prevExe) {
		return false
	}
	if failedBinary == "" {
		return true
	}
	return !sameExecutable(prevExe, failedBinary)
}
