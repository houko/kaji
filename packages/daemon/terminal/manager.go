//go:build !js

package terminal

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/workerlink"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const maxScrollbackBytes = 256 * 1024

// titleDebounce lets a quick command's title settle before clients see it, as Paseo's TERMINAL_TITLE_DEBOUNCE_MS.
const titleDebounce = 150 * time.Millisecond

type ptyProcess struct {
	Shell  string
	RW     io.ReadWriteCloser
	Resize func(rows, cols int) error
	Wait   func() int
	Kill   func() error
	Detach func() error // optional: disconnect without killing a detached PTY worker
	// MetaPath is a detached worker's metadata file, which keeps what a restarted daemon restores.
	MetaPath string
	// PID is the shell's process ID, the root of every process the terminal runs; 0 when unknown.
	PID int
}

// Subscriber receives live terminal output bytes and exit notifications.
// OnOutput's data slice is only valid for the duration of the call; callers that retain it must copy.
type Subscriber struct {
	// Client names the app whose terminal shows the output, and which answers what the program asks through WriteInputBySlot. Empty for one that answers nothing.
	Client   string
	OnOutput func(slot uint8, data []byte)
	OnUpdate func(info protocol.TerminalInfo)
}

var readBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 32*1024)
		return &b
	},
}

type session struct {
	mu         sync.Mutex
	info       protocol.TerminalInfo
	proc       *ptyProcess
	scrollback scrollbackRing
	subs       map[string]*Subscriber
	subList    []*Subscriber
	closed     bool

	// token authenticates the activity reports of the agent hooks running in this terminal.
	token        string
	activity     activityTracker
	pendingTitle string
	titleTimer   *time.Timer
	osc          oscScanner
	oscChanged   bool
	emu          *screenEmulator
	answers      answerBook
	// released is set once the session is killed or detached, after which a pending title no longer applies.
	released bool
}

// Manager owns PTY terminal sessions, scrollback replay buffers, and slot assignment.
type Manager struct {
	mu             sync.RWMutex
	sessions       map[string]*session
	slots          [256]*session
	slotCount      int
	nextSlot       uint8
	onUpdate       func(protocol.TerminalInfo)
	workerBin      string
	workerLink     workerlink.Dialer
	workerBaseArgs []string
	stateDir       string
	activityURL    string
	hookCLI        string
	onActivity     func(info protocol.TerminalInfo, previous *protocol.TerminalActivity)
}

func NewManager(onUpdate func(protocol.TerminalInfo)) *Manager {
	return &Manager{
		sessions: make(map[string]*session),
		nextSlot: 1,
		onUpdate: onUpdate,
	}
}

// SetWorkerLink sets how detached PTY workers are reached; by default directly. Call it before RestoreDetached.
func (m *Manager) SetWorkerLink(link workerlink.Dialer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.workerLink = link
}

// SetWorkerLauncher enables detached PTY workers that survive daemon restarts.
func (m *Manager) SetWorkerLauncher(bin string, baseArgs []string, stateDir string) {
	m.mu.Lock()
	m.workerBin = bin
	m.workerBaseArgs = append([]string(nil), baseArgs...)
	m.stateDir = stateDir
	m.mu.Unlock()
}

// SetActivityEndpoint sets what new terminals get in KAJI_TERMINAL_ACTIVITY_URL and KAJI_HOOK_CLI, for `kaji hooks` to report agent activity.
func (m *Manager) SetActivityEndpoint(url, hookCLI string) {
	m.mu.Lock()
	m.activityURL = url
	m.hookCLI = hookCLI
	m.mu.Unlock()
}

// SetActivityListener receives each activity transition with the activity before it.
func (m *Manager) SetActivityListener(fn func(info protocol.TerminalInfo, previous *protocol.TerminalActivity)) {
	m.mu.Lock()
	m.onActivity = fn
	m.mu.Unlock()
}

func newActivityToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (m *Manager) newSession(info protocol.TerminalInfo, proc *ptyProcess, token string) *session {
	s := &session{
		info:  info,
		proc:  proc,
		subs:  make(map[string]*Subscriber),
		token: token,
	}
	s.answers.write = func(p []byte) { _, _ = proc.RW.Write(p) }
	s.emu = newScreenEmulator(info.Cols, info.Rows, s.answers.fromEmulator)
	s.osc.onTitle = func(title string) {
		if s.info.Named || title == "" {
			return
		}
		if s.pendingTitle == title && s.titleTimer != nil {
			s.titleTimer.Reset(titleDebounce)
			return
		}
		s.pendingTitle = title
		if s.titleTimer != nil {
			s.titleTimer.Reset(titleDebounce)
		} else {
			s.titleTimer = time.AfterFunc(titleDebounce, func() { m.applyPendingTitle(s) })
		}
	}
	s.osc.onCommand = func(marker byte, _ *int) {
		running := s.info.CommandRunning
		switch marker {
		case 'C':
			running = true
		case 'A', 'D':
			running = false
		}
		if running != s.info.CommandRunning {
			s.info.CommandRunning = running
			s.oscChanged = true
		}
	}
	return s
}

func (m *Manager) applyPendingTitle(s *session) {
	s.mu.Lock()
	title := s.pendingTitle
	s.pendingTitle = ""
	if s.released || s.info.Named || title == "" || title == s.info.Title {
		s.mu.Unlock()
		return
	}
	s.info.Title = title
	info := s.info
	s.mu.Unlock()
	if m.onUpdate != nil {
		m.onUpdate(info)
	}
}

func (m *Manager) Create(req protocol.CreateTerminalRequest, profile *protocol.TerminalProfile) (protocol.TerminalInfo, error) {
	if req.Cwd != "" {
		// Starting the shell there would fail as if the shell were missing.
		if info, err := os.Stat(req.Cwd); errors.Is(err, os.ErrNotExist) || err == nil && !info.IsDir() {
			return protocol.TerminalInfo{}, fmt.Errorf("the folder %s does not exist", req.Cwd)
		}
	}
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
	workerBin, workerLink := m.workerBin, m.workerLink
	workerArgs := append([]string(nil), m.workerBaseArgs...)
	stateDir := m.stateDir
	activityURL := m.activityURL
	hookCLI := m.hookCLI
	m.mu.Unlock()

	id := "term-" + uuid.NewString()[:8]
	title := strings.TrimSpace(req.Title)
	named := title != ""
	if title == "" && profile != nil && profile.Name != "" && !profile.Default {
		title = profile.Name
	}
	if title == "" {
		title = "Terminal"
	}
	if shell == "" {
		shell = resolveDefaultShell()
	}
	// Agent hooks in this terminal report activity with these (Paseo's PASEO_TERMINAL_ID, PASEO_ACTIVITY_TOKEN, PASEO_TERMINAL_ACTIVITY_URL and PASEO_HOOK_CLI).
	token := newActivityToken()
	env = append(env, "KAJI_TERMINAL_ID="+id, "KAJI_ACTIVITY_TOKEN="+token)
	if activityURL != "" {
		env = append(env, "KAJI_TERMINAL_ACTIVITY_URL="+activityURL)
	}
	if hookCLI != "" {
		env = append(env, "KAJI_HOOK_CLI="+hookCLI)
	}
	env = append(env, shellIntegrationEnv(shell, env, stateDir)...)
	info := protocol.TerminalInfo{
		ID:          id,
		WorkspaceID: req.WorkspaceID,
		Title:       title,
		Named:       named,
		Cwd:         req.Cwd,
		Shell:       shell,
		Rows:        rows,
		Cols:        cols,
		Slot:        slot,
		Active:      true,
		CreatedAt:   time.Now().UTC(),
		ProfileID:   req.ProfileID,
	}

	var (
		proc *ptyProcess
		err  error
	)
	if workerBin != "" && stateDir != "" {
		proc, err = spawnDetachedWorker(workerLink, workerBin, workerArgs, stateDir, info, args, env, workerState{Token: token, ManualTitle: named})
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

	s := m.newSession(info, proc, token)
	m.mu.Lock()
	m.sessions[id] = s
	if m.slots[info.Slot] == nil {
		m.slotCount++
	}
	m.slots[info.Slot] = s
	m.mu.Unlock()

	go m.readLoop(s)
	if m.onUpdate != nil {
		m.onUpdate(info)
	}
	return info, nil
}

func (m *Manager) readLoop(s *session) {
	bp := readBufPool.Get().(*[]byte)
	buf := *bp
	defer readBufPool.Put(bp)
	var subsArr [4]Subscriber
	subs := subsArr[:0]
	for {
		n, err := s.proc.RW.Read(buf)
		if n > 0 {
			raw := buf[:n:n]
			s.mu.Lock()
			s.scrollback.Write(raw)
			s.answers.scan(raw, s.subs)
			if s.emu != nil {
				s.emu.Feed(raw)
			}
			s.oscChanged = false
			s.osc.write(raw)
			var changed *protocol.TerminalInfo
			if s.oscChanged {
				info := s.info
				changed = &info
			}
			slot := s.info.Slot
			subs = subs[:0]
			if len(s.subs) > 0 {
				if len(s.subList) != len(s.subs) {
					s.rebuildSubListLocked()
				}
				for _, sub := range s.subList {
					if sub.OnOutput != nil {
						subs = append(subs, *sub)
					}
				}
			}
			s.mu.Unlock()
			if len(subs) > 0 {
				for _, sub := range subs {
					sub.OnOutput(slot, raw)
				}
			}
			if changed != nil && m.onUpdate != nil {
				m.onUpdate(*changed)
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
	var exitCodePtr *int
	if exitCode >= 0 && exitCode < len(oscCommonExitCodes) {
		exitCodePtr = &oscCommonExitCodes[exitCode]
	} else {
		ec := exitCode
		exitCodePtr = &ec
	}
	s.mu.Lock()
	s.closed = true
	s.info.Active = false
	s.info.ExitCode = exitCodePtr
	s.info.CommandRunning = false
	// A terminal whose agent ended has no activity: no dot and no rollup.
	s.activity.setState("", "")
	s.info.Activity = nil
	s.info.Busy = false
	if s.titleTimer != nil {
		s.titleTimer.Stop()
	}
	info := s.info
	subs = subs[:0]
	for _, sub := range s.subs {
		if sub.OnUpdate != nil {
			subs = append(subs, *sub)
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

func (s *session) rebuildSubListLocked() {
	s.subList = s.subList[:0]
	for _, sub := range s.subs {
		s.subList = append(s.subList, sub)
	}
}

func (m *Manager) lookupBySlot(slot uint8) (*session, bool) {
	m.mu.RLock()
	if s := m.slots[slot]; s != nil {
		m.mu.RUnlock()
		return s, true
	}
	mismatch := m.slotCount != len(m.sessions)
	m.mu.RUnlock()
	if !mismatch {
		return nil, false
	}
	// Fallback for tests that populate m.sessions directly: rebuild slot index once.
	m.mu.Lock()
	defer m.mu.Unlock()
	m.slots = [256]*session{}
	m.slotCount = 0
	for _, s := range m.sessions {
		s.mu.Lock()
		sl := s.info.Slot
		s.mu.Unlock()
		if m.slots[sl] == nil {
			m.slotCount++
		}
		m.slots[sl] = s
	}
	s := m.slots[slot]
	return s, s != nil
}

func (m *Manager) GetBySlot(slot uint8) (protocol.TerminalInfo, bool) {
	s, ok := m.lookupBySlot(slot)
	if !ok {
		return protocol.TerminalInfo{}, false
	}
	s.mu.Lock()
	info := s.info
	s.mu.Unlock()
	return info, true
}

// shownByLocked reports whether an app of client shows the terminal; s.mu is held.
func (s *session) shownByLocked(client string) bool {
	for _, sub := range s.subs {
		if sub.Client == client {
			return true
		}
	}
	return false
}

// Attach subscribes subID to terminal id and returns the current scrollback snapshot.
func (m *Manager) Attach(id, subID string, sub Subscriber) (protocol.TerminalInfo, []byte, func(), error) {
	m.mu.RLock()
	s, ok := m.sessions[id]
	m.mu.RUnlock()
	if !ok {
		return protocol.TerminalInfo{}, nil, nil, fmt.Errorf("terminal %q not found", id)
	}
	// Under the session lock no output passes between the snapshot and the subscription.
	s.mu.Lock()
	s.subs[subID] = &sub
	s.rebuildSubListLocked()
	info := s.info
	var snap []byte
	if s.emu != nil {
		snap = s.emu.Snapshot()
	}
	if snap == nil {
		snap = s.scrollback.Bytes()
	}
	s.mu.Unlock()
	detach := func() {
		s.mu.Lock()
		// The same client may have attached again since.
		if s.subs[subID] == &sub {
			delete(s.subs, subID)
			// An app that attaches again does so before it leaves its earlier subscription.
			if !s.shownByLocked(sub.Client) {
				s.answers.forget(sub.Client)
			}
			s.rebuildSubListLocked()
		}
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
	if isInterruptInput(data) {
		m.updateActivity(s, func(a *activityTracker) bool { return a.interrupt() })
	}
	_, err := s.proc.RW.Write(data)
	return err
}

// WriteInputBySlot passes on what the terminal in the app of client sends: what is typed, and its answers to the program.
func (m *Manager) WriteInputBySlot(slot uint8, client string, data []byte) error {
	s, ok := m.lookupBySlot(slot)
	if !ok {
		return fmt.Errorf("terminal slot %d not found", slot)
	}
	if isInterruptInput(data) {
		m.updateActivity(s, func(a *activityTracker) bool { return a.interrupt() })
	}
	if data = s.answers.filter(client, data); len(data) == 0 {
		return nil
	}
	_, err := s.proc.RW.Write(data)
	return err
}

func (m *Manager) Resize(id string, rows, cols int) error {
	m.mu.RLock()
	s, ok := m.sessions[id]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("terminal %q not found", id)
	}
	return m.resizeSession(s, rows, cols)
}

func (m *Manager) ResizeBySlot(slot uint8, rows, cols int) error {
	s, ok := m.lookupBySlot(slot)
	if !ok {
		return fmt.Errorf("terminal slot %d not found", slot)
	}
	return m.resizeSession(s, rows, cols)
}

func (m *Manager) resizeSession(s *session, rows, cols int) error {
	s.mu.Lock()
	changed := s.info.Rows != rows || s.info.Cols != cols
	s.info.Rows = rows
	s.info.Cols = cols
	if s.emu != nil {
		s.emu.Resize(cols, rows)
	}
	fn := s.proc.Resize
	metaPath := s.proc.MetaPath
	s.mu.Unlock()
	// A restarted daemon sizes its emulator from the metadata before the worker's screen snapshot arrives, so the metadata follows the PTY's size.
	if changed && metaPath != "" && rows > 0 && cols > 0 {
		updateWorkerMeta(metaPath, func(meta *workerMeta) {
			meta.Info.Rows = rows
			meta.Info.Cols = cols
		})
	}
	if fn != nil {
		return fn(rows, cols)
	}
	return nil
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
		if m.slots[s.info.Slot] == s {
			m.slots[s.info.Slot] = nil
			m.slotCount--
		}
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
	s.release()
	s.mu.Unlock()
	return nil
}

// release frees the session's emulator and title timer; s.mu is held.
func (s *session) release() {
	s.released = true
	if s.titleTimer != nil {
		s.titleTimer.Stop()
	}
	if s.emu != nil {
		s.emu.Close()
		s.emu = nil
	}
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
	m.slots = [256]*session{}
	m.slotCount = 0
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
		s.release()
		s.mu.Unlock()
	}
}
