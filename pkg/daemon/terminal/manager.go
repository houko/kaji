//go:build !js

package terminal

import (
	"bytes"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm/kaji/pkg/protocol"
)

const maxScrollbackBytes = 256 * 1024

type ptyProcess struct {
	Shell  string
	RW     io.ReadWriteCloser
	Resize func(rows, cols int) error
	Wait   func() int
	Kill   func() error
	Detach func() error // optional: disconnect without killing a detached PTY worker
}

// Subscriber receives live terminal output bytes and exit notifications.
type Subscriber struct {
	OnOutput func(slot uint8, data []byte)
	OnUpdate func(info protocol.TerminalInfo)
}

type session struct {
	mu         sync.Mutex
	info       protocol.TerminalInfo
	proc       *ptyProcess
	scrollback bytes.Buffer
	subs       map[string]Subscriber
	closed     bool
}

// Manager owns PTY terminal sessions, scrollback replay buffers, and slot assignment.
type Manager struct {
	mu             sync.RWMutex
	sessions       map[string]*session
	nextSlot       uint8
	onUpdate       func(protocol.TerminalInfo)
	workerBin      string
	workerBaseArgs []string
	stateDir       string
}

func NewManager(onUpdate func(protocol.TerminalInfo)) *Manager {
	return &Manager{
		sessions: make(map[string]*session),
		nextSlot: 1,
		onUpdate: onUpdate,
	}
}

// SetWorkerLauncher enables detached PTY workers that survive daemon restarts.
func (m *Manager) SetWorkerLauncher(bin string, baseArgs []string, stateDir string) {
	m.mu.Lock()
	m.workerBin = bin
	m.workerBaseArgs = append([]string(nil), baseArgs...)
	m.stateDir = stateDir
	m.mu.Unlock()
}

func (m *Manager) Create(req protocol.CreateTerminalRequest, profile *protocol.TerminalProfile) (protocol.TerminalInfo, error) {
	rows := req.Rows
	if rows <= 0 {
		rows = 24
	}
	cols := req.Cols
	if cols <= 0 {
		cols = 80
	}
	var shell string
	var args []string
	var env []string
	if profile != nil {
		shell = profile.Shell
		args = profile.Args
		for k, v := range profile.Env {
			env = append(env, k+"="+v)
		}
	}
	m.mu.Lock()
	slot := m.nextSlot
	m.nextSlot++
	if m.nextSlot == 0 {
		m.nextSlot = 1
	}
	workerBin := m.workerBin
	workerArgs := append([]string(nil), m.workerBaseArgs...)
	stateDir := m.stateDir
	m.mu.Unlock()

	id := "term-" + uuid.NewString()[:8]
	// `kaji hooks` reads KAJI_TERMINAL_ID to report agent CLI activity (needs input, finished) for this terminal. The PTY starters add the TERM defaults only to an empty env, so keep them now that env is never empty.
	if len(env) == 0 {
		env = append(env, "TERM=xterm-256color", "COLORTERM=truecolor")
	}
	env = append(env, "KAJI_TERMINAL_ID="+id)
	title := req.Title
	if title == "" {
		title = "Terminal"
	}
	info := protocol.TerminalInfo{
		ID:          id,
		WorkspaceID: req.WorkspaceID,
		Title:       title,
		Cwd:         req.Cwd,
		Shell:       shell,
		Rows:        rows,
		Cols:        cols,
		Slot:        slot,
		Active:      true,
		CreatedAt:   time.Now().UTC(),
	}

	var (
		proc *ptyProcess
		err  error
	)
	if workerBin != "" && stateDir != "" {
		proc, err = spawnDetachedWorker(workerBin, workerArgs, stateDir, info, args, env)
	}
	if proc == nil {
		proc, err = startPTY(shell, args, req.Cwd, env, rows, cols)
		if err != nil {
			return protocol.TerminalInfo{}, err
		}
	}
	if proc.Shell != "" {
		info.Shell = proc.Shell
	}

	m.mu.Lock()
	s := &session{
		info: info,
		proc: proc,
		subs: make(map[string]Subscriber),
	}
	m.sessions[id] = s
	m.mu.Unlock()

	go m.readLoop(s)
	if m.onUpdate != nil {
		m.onUpdate(info)
	}
	return info, nil
}

func (m *Manager) readLoop(s *session) {
	buf := make([]byte, 8192)
	for {
		n, err := s.proc.RW.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			s.mu.Lock()
			s.scrollback.Write(chunk)
			if s.scrollback.Len() > maxScrollbackBytes {
				excess := s.scrollback.Len() - maxScrollbackBytes
				s.scrollback.Next(excess)
			}
			slot := s.info.Slot
			subs := make([]Subscriber, 0, len(s.subs))
			for _, sub := range s.subs {
				if sub.OnOutput != nil {
					subs = append(subs, sub)
				}
			}
			s.mu.Unlock()
			for _, sub := range subs {
				sub.OnOutput(slot, chunk)
			}
		}
		if err != nil {
			break
		}
	}

	exitCode := 0
	if s.proc != nil && s.proc.Wait != nil {
		exitCode = s.proc.Wait()
	}
	s.mu.Lock()
	s.closed = true
	s.info.Active = false
	s.info.ExitCode = &exitCode
	info := s.info
	subs := make([]Subscriber, 0, len(s.subs))
	for _, sub := range s.subs {
		if sub.OnUpdate != nil {
			subs = append(subs, sub)
		}
	}
	s.mu.Unlock()

	for _, sub := range subs {
		sub.OnUpdate(info)
	}
	if m.onUpdate != nil {
		m.onUpdate(info)
	}
}

func (m *Manager) List(workspaceID string) []protocol.TerminalInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []protocol.TerminalInfo
	for _, s := range m.sessions {
		s.mu.Lock()
		info := s.info
		s.mu.Unlock()
		if workspaceID != "" && info.WorkspaceID != workspaceID {
			continue
		}
		out = append(out, info)
	}
	return out
}

func (m *Manager) GetBySlot(slot uint8) (protocol.TerminalInfo, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, s := range m.sessions {
		s.mu.Lock()
		info := s.info
		s.mu.Unlock()
		if info.Slot == slot {
			return info, true
		}
	}
	return protocol.TerminalInfo{}, false
}

// Attach subscribes subID to terminal id and returns the current scrollback snapshot.
func (m *Manager) Attach(id, subID string, sub Subscriber) (protocol.TerminalInfo, []byte, func(), error) {
	m.mu.RLock()
	s, ok := m.sessions[id]
	m.mu.RUnlock()
	if !ok {
		return protocol.TerminalInfo{}, nil, nil, fmt.Errorf("terminal %q not found", id)
	}
	s.mu.Lock()
	s.subs[subID] = sub
	info := s.info
	snap := append([]byte(nil), s.scrollback.Bytes()...)
	s.mu.Unlock()
	detach := func() {
		s.mu.Lock()
		delete(s.subs, subID)
		s.mu.Unlock()
	}
	return info, snap, detach, nil
}

func (m *Manager) WriteInput(id string, data []byte) error {
	m.mu.RLock()
	s, ok := m.sessions[id]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("terminal %q not found", id)
	}
	_, err := s.proc.RW.Write(data)
	return err
}

func (m *Manager) WriteInputBySlot(slot uint8, data []byte) error {
	info, ok := m.GetBySlot(slot)
	if !ok {
		return fmt.Errorf("terminal slot %d not found", slot)
	}
	return m.WriteInput(info.ID, data)
}

func (m *Manager) Resize(id string, rows, cols int) error {
	m.mu.RLock()
	s, ok := m.sessions[id]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("terminal %q not found", id)
	}
	s.mu.Lock()
	s.info.Rows = rows
	s.info.Cols = cols
	fn := s.proc.Resize
	s.mu.Unlock()
	if fn != nil {
		return fn(rows, cols)
	}
	return nil
}

func (m *Manager) ResizeBySlot(slot uint8, rows, cols int) error {
	info, ok := m.GetBySlot(slot)
	if !ok {
		return fmt.Errorf("terminal slot %d not found", slot)
	}
	return m.Resize(info.ID, rows, cols)
}

func (m *Manager) Capture(id string) (string, error) {
	m.mu.RLock()
	s, ok := m.sessions[id]
	m.mu.RUnlock()
	if !ok {
		return "", fmt.Errorf("terminal %q not found", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scrollback.String(), nil
}

func (m *Manager) Kill(id string) error {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("terminal %q not found", id)
	}
	s.mu.Lock()
	if s.proc != nil {
		if s.proc.Kill != nil {
			_ = s.proc.Kill()
		}
		if s.proc.RW != nil {
			_ = s.proc.RW.Close()
		}
	}
	s.mu.Unlock()
	return nil
}

func (m *Manager) CloseAll() {
	m.mu.RLock()
	ids := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		ids = append(ids, id)
	}
	m.mu.RUnlock()
	for _, id := range ids {
		_ = m.Kill(id)
	}
}

// DetachAll disconnects from detached PTY workers without killing their underlying
// shells (falling back to Kill for in-process PTYs) so terminals survive daemon restart.
func (m *Manager) DetachAll() {
	m.mu.Lock()
	sessions := make([]*session, 0, len(m.sessions))
	for id, s := range m.sessions {
		sessions = append(sessions, s)
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	for _, s := range sessions {
		s.mu.Lock()
		if s.proc != nil {
			if s.proc.Detach != nil {
				_ = s.proc.Detach()
			} else {
				if s.proc.Kill != nil {
					_ = s.proc.Kill()
				}
				if s.proc.RW != nil {
					_ = s.proc.RW.Close()
				}
			}
		}
		s.mu.Unlock()
	}
}
