//go:build !js

package agent

import (
	"context"
	"log"
	"path/filepath"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// turnCheckpoint is the running turn's start checkpoint, kept until the turn ends so its end checkpoint and diff stat land on the row that opened it.
type turnCheckpoint struct {
	turnID   string
	startRef string
	// promptRow is the timeline row that opened the turn and holds startRef; nil until it is appended.
	promptRow *protocol.TimelineRow
	// shared is set once another agent runs in the same checkout during the turn: the turn's diff then includes that agent's edits.
	shared bool
}

// checkpointCloseGrace bounds how long a stopping daemon lets turn checkpoints finish before it stops their git commands.
const checkpointCloseGrace = 5 * time.Second

// checkpointWork tracks the checkpoints being taken, so none of them outlives the daemon.
type checkpointWork struct {
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	closed  bool
	running sync.WaitGroup
}

func newCheckpointWork() *checkpointWork {
	ctx, cancel := context.WithCancel(context.Background())
	return &checkpointWork{ctx: ctx, cancel: cancel}
}

// start registers a checkpoint, which calls done once it is stored. It reports false when the daemon is stopping.
func (w *checkpointWork) start() (done func(), ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil, false
	}
	w.running.Add(1)
	return w.running.Done, true
}

// CloseCheckpoints refuses new turn checkpoints and returns once those being taken are stored. Call it before the store closes: a checkpoint that ends later is lost, and its git commands would still write to the project.
func (m *Manager) CloseCheckpoints() {
	w := m.checkpoints
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
	grace := time.AfterFunc(checkpointCloseGrace, w.cancel)
	w.running.Wait()
	grace.Stop()
	w.cancel()
}

// beginTurnCheckpoint pins the working tree as the start checkpoint of a turn agent la is starting in cwd, and marks every turn running in the same checkout, this one included, as sharing it.
func (m *Manager) beginTurnCheckpoint(la *liveAgent, agentID, cwd, turnID string) string {
	// The turn is registered before the snapshot, so two agents starting turns in one checkout at once see each other.
	cp := &turnCheckpoint{turnID: turnID}
	la.mu.Lock()
	la.turnCP = cp
	la.mu.Unlock()
	done, ok := m.checkpoints.start()
	if !ok {
		return ""
	}
	defer done()
	ref := CaptureGitCheckpoint(m.checkpoints.ctx, cwd, checkpointRef(agentID, turnID, "start"))
	if ref != "" {
		m.markSharedCheckout(la, cp, agentID, cwd)
	}
	la.mu.Lock()
	cp.startRef = ref
	la.mu.Unlock()
	return ref
}

// markSharedCheckout marks la's turn and every turn running in the same checkout as sharing it.
func (m *Manager) markSharedCheckout(la *liveAgent, cp *turnCheckpoint, agentID, cwd string) {
	m.mu.RLock()
	others := make([]*liveAgent, 0, len(m.agents))
	for id, other := range m.agents {
		if id != agentID {
			others = append(others, other)
		}
	}
	m.mu.RUnlock()
	root := filepath.Clean(cwd)
	for _, other := range others {
		other.mu.Lock()
		shared := other.turnCP != nil && other.snap.Status == protocol.AgentStatusRunning && filepath.Clean(other.snap.Cwd) == root
		if shared {
			other.turnCP.shared = true
		}
		other.mu.Unlock()
		if shared {
			la.mu.Lock()
			cp.shared = true
			la.mu.Unlock()
		}
	}
}

// notePromptRow records the row that opened the turn, which receives the end checkpoint once the turn ends.
func (m *Manager) notePromptRow(la *liveAgent, row protocol.TimelineRow) {
	la.mu.Lock()
	if cp := la.turnCP; cp != nil && cp.turnID == row.Item.TurnID {
		cp.promptRow = &row
	}
	la.mu.Unlock()
}

// settleTurnCheckpoint pins the working tree as the end checkpoint of a turn that is ending and stores it, with the turn's diff stat, on the row that opened the turn.
func (m *Manager) settleTurnCheckpoint(la *liveAgent, turnID string) {
	la.mu.Lock()
	cp := la.turnCP
	if cp == nil || cp.turnID != turnID {
		la.mu.Unlock()
		return
	}
	la.turnCP = nil
	state := *cp
	agentID, cwd, epoch := la.snap.ID, la.snap.Cwd, la.snap.Epoch
	la.mu.Unlock()

	// A rewind during the turn retired its rows under a new epoch; the old prompt row keeps no end checkpoint.
	if state.startRef == "" || state.promptRow == nil || state.promptRow.Epoch != epoch {
		return
	}
	done, ok := m.checkpoints.start()
	if !ok {
		return
	}
	defer done()
	end := CaptureGitCheckpoint(m.checkpoints.ctx, cwd, checkpointRef(agentID, turnID, "end"))
	if end == "" {
		return
	}
	row := *state.promptRow
	row.Item.EndCheckpointRef = end
	if stat := turnDiffStat(m.checkpoints.ctx, cwd, state.startRef, end); stat != nil {
		stat.SharedWorktree = state.shared
		row.Item.TurnDiff = stat
	}
	if err := m.store.UpdateTimelineRow(row); err != nil {
		return
	}
	m.invalidateTimelineView(agentID)
	// The files the turn changed join the files index under the row that opened it, so search can find this agent by file.
	if names, err := turnDiffNames(m.checkpoints.ctx, cwd, state.startRef, end); err == nil {
		if err := m.store.RecordAgentFiles(agentID, row.Sequence, time.Now().UTC(), names, protocol.AgentFileSourceDiff); err != nil {
			log.Printf("agent %s: record turn files: %v", agentID, err)
		}
	}
	m.broadcastStream(protocol.AgentStreamEvent{
		Type:      protocol.StreamTimeline,
		AgentID:   agentID,
		TurnID:    turnID,
		Row:       &row,
		Timestamp: time.Now().UTC(),
	})
}
