//go:build !js

package scripts

import (
	"bytes"
	"context"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A script ends with the daemon that started it, which holds its output pipe and its exit code. So when a newer daemon takes over, the old one stays until its scripts end, and the newer one adopts them: it reads their state and output through the balancer and stops them through their process group.

const (
	adoptPoll    = time.Second
	adoptTimeout = 5 * time.Second
	// adoptFailures is how many reads in a row may fail before the daemon that runs the scripts counts as gone.
	adoptFailures = 5
)

// Snapshot is a script as the daemon that started it sees it. Output is not redacted and must stay between daemons of one home.
type Snapshot struct {
	Status protocol.ScriptStatus `json:"status"`
	Config protocol.ScriptConfig `json:"config"`
	Output []byte                `json:"output,omitempty"`
	// Written is how many bytes the script wrote so far, of which Output holds the last.
	Written int64 `json:"written,omitempty"`
}

// Source reads the scripts that draining daemons still run or have just seen end.
type Source func(ctx context.Context) ([]Snapshot, error)

// HandOver stops reporting and probing the scripts, which go on running, because another daemon adopts them.
func (m *Manager) HandOver() {
	m.handedOver.Store(true)
	m.closeOnce.Do(func() { close(m.done) })
}

// Own returns the scripts this manager started, those that ended included.
func (m *Manager) Own() []Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []Snapshot{}
	for _, rs := range m.running {
		rs.mu.Lock()
		if !rs.adopted {
			st := rs.status
			st.OutputTail = ""
			out = append(out, Snapshot{Status: st, Config: rs.config, Output: bytes.Clone(rs.output), Written: rs.written})
		}
		rs.mu.Unlock()
	}
	return out
}

// Adopt shows and controls the running scripts of src from now on, as if this manager had started them.
func (m *Manager) Adopt(src Source) error {
	list, err := read(src)
	if err != nil {
		return err
	}
	adopted := make(map[string]*runningScript)
	probed := false
	m.mu.Lock()
	for _, snap := range list {
		st := snap.Status
		scope := scopeOf(st.WorkspaceID, st.Cwd)
		key := scope + ":" + st.ScriptID
		if !st.Running || m.running[key] != nil {
			continue
		}
		rs := &runningScript{config: snap.Config, status: st, plain: st.WorkspaceID == "", adopted: true, exited: make(chan struct{}), stopped: make(chan struct{})}
		if st.StartedAt != nil {
			rs.startedAt = *st.StartedAt
		}
		rs.setOutput(snap)
		m.running[key] = rs
		adopted[key] = rs
		probed = probed || st.Health != ""
		// Peers started later must be told the port the script really has.
		if st.Port > 0 {
			m.ports[key] = st.Port
			if st.Service {
				if m.servicePlans[scope] == nil {
					m.servicePlans[scope] = make(map[string]int)
				}
				m.servicePlans[scope][st.ScriptID] = st.Port
			}
		}
	}
	m.mu.Unlock()
	if probed {
		m.monitorOnce.Do(func() { go m.monitor() })
	}
	if len(adopted) > 0 {
		go m.follow(src, adopted)
	}
	return nil
}

// setOutput takes over the output of snap; a daemon that does not say how much was written counts as having kept all of it. The caller holds rs.mu or is the only one to know rs.
func (rs *runningScript) setOutput(snap Snapshot) {
	rs.outputBuf = snap.Output
	rs.output = snap.Output
	rs.written = max(snap.Written, int64(len(snap.Output)))
	rs.tailDirty = true
}

func read(src Source) ([]Snapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), adoptTimeout)
	defer cancel()
	return src(ctx)
}

// follow copies the state of adopted scripts from src until all of them ended or this manager closes or hands over.
func (m *Manager) follow(src Source, adopted map[string]*runningScript) {
	tick := time.NewTicker(adoptPoll)
	defer tick.Stop()
	failures := 0
	for len(adopted) > 0 {
		select {
		case <-m.done:
			return
		case <-tick.C:
		}
		list, err := read(src)
		if err != nil {
			if failures++; failures < adoptFailures {
				continue
			}
			list = nil
		} else {
			failures = 0
		}
		found := make(map[string]Snapshot, len(list))
		for _, snap := range list {
			found[scopeOf(snap.Status.WorkspaceID, snap.Status.Cwd)+":"+snap.Status.ScriptID] = snap
		}
		for key, rs := range adopted {
			snap, ok := found[key]
			if m.apply(rs, snap, ok) {
				delete(adopted, key)
			}
		}
	}
}

// apply takes over what the starting daemon reports about rs and tells whether the script ended. A script it no longer reports ended without an exit code.
func (m *Manager) apply(rs *runningScript, snap Snapshot, found bool) (ended bool) {
	rs.mu.Lock()
	changed := false
	if found && (snap.Written > rs.written || !bytes.Equal(snap.Output, rs.output)) {
		rs.setOutput(snap)
		changed = true
	}
	ended = !found || !snap.Status.Running
	if ended {
		changed = true
		rs.status.Running, rs.status.Healthy, rs.status.Health = false, false, ""
		rs.status.ExitCode = snap.Status.ExitCode
		if !found {
			rs.appendOutputLocked([]byte("\n[kaji] lost the daemon that ran this script\n"))
		}
		close(rs.exited)
	}
	rs.status.OutputTail = m.outputTail(rs)
	st := rs.status
	rs.mu.Unlock()
	if changed {
		m.notify(st)
	}
	return ended
}
