//go:build !js

package providers

import (
	"os/exec"
	"sync"
	"time"
)

// HarnessProcess is a harness process a provider started for a session; the resource sampler attributes its process tree to the session.
type HarnessProcess struct {
	PID       int
	SessionID string
	StartedAt time.Time
}

var harnessProcs = struct {
	mu   sync.Mutex
	byID map[int]HarnessProcess
}{byID: make(map[int]HarnessProcess)}

// trackHarness records a started harness process of sessionID. The provider calls untrackHarness once it has waited for the process; the sampler also drops entries whose process is gone or was replaced.
func trackHarness(cmd *exec.Cmd, sessionID string) {
	if cmd.Process == nil || sessionID == "" {
		return
	}
	harnessProcs.mu.Lock()
	harnessProcs.byID[cmd.Process.Pid] = HarnessProcess{PID: cmd.Process.Pid, SessionID: sessionID, StartedAt: time.Now()}
	harnessProcs.mu.Unlock()
}

// untrackHarness drops cmd's entry after the provider waited for it, so the list stays bounded while the sampler is off.
func untrackHarness(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	ForgetHarnessProcess(cmd.Process.Pid)
}

// HarnessProcesses lists the recorded harness processes. A PID may have exited or been reused since; callers compare StartedAt with the process start time.
func HarnessProcesses() []HarnessProcess {
	harnessProcs.mu.Lock()
	defer harnessProcs.mu.Unlock()
	out := make([]HarnessProcess, 0, len(harnessProcs.byID))
	for _, p := range harnessProcs.byID {
		out = append(out, p)
	}
	return out
}

// ForgetHarnessProcess drops a harness process that exited or whose PID now belongs to another process.
func ForgetHarnessProcess(pid int) {
	harnessProcs.mu.Lock()
	delete(harnessProcs.byID, pid)
	harnessProcs.mu.Unlock()
}

// SetHarnessProcesses replaces the harness processes recorded for sessionID with those its worker process reports.
func SetHarnessProcesses(sessionID string, procs []HarnessProcess) {
	harnessProcs.mu.Lock()
	defer harnessProcs.mu.Unlock()
	for pid, p := range harnessProcs.byID {
		if p.SessionID == sessionID {
			delete(harnessProcs.byID, pid)
		}
	}
	for _, p := range procs {
		p.SessionID = sessionID
		harnessProcs.byID[p.PID] = p
	}
}
