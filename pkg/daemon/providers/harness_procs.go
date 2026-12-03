//go:build !js

package providers

import (
	"os/exec"
	"sync"
	"time"
)

// HarnessProcess is a harness process a provider started for an agent; the resource sampler attributes its process tree to the agent.
type HarnessProcess struct {
	PID       int
	AgentID   string
	StartedAt time.Time
}

var harnessProcs = struct {
	mu   sync.Mutex
	byID map[int]HarnessProcess
}{byID: make(map[int]HarnessProcess)}

// trackHarness records a started harness process of agentID. Entries are pruned by the sampler once the process is gone, so no exit hook is needed.
func trackHarness(cmd *exec.Cmd, agentID string) {
	if cmd.Process == nil || agentID == "" {
		return
	}
	harnessProcs.mu.Lock()
	harnessProcs.byID[cmd.Process.Pid] = HarnessProcess{PID: cmd.Process.Pid, AgentID: agentID, StartedAt: time.Now()}
	harnessProcs.mu.Unlock()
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
