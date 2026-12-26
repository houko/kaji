//go:build !js

package providers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/daemon/usage"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// claudeSessionIdleTimeout releases a Claude process that has no turn, no background task and no running subagent.
	claudeSessionIdleTimeout = 10 * time.Minute
	// claudeInterruptGrace is how long an interrupted turn may take to settle before the process is killed.
	claudeInterruptGrace = 8 * time.Second
	// claudeStopTimeout bounds a stop_task request and the wait for the task to leave the inventory.
	claudeStopTimeout = 15 * time.Second
)

// Claude task types announced on task_started / background_tasks_changed.
const (
	claudeTaskTypeSubagent = "local_agent"
	claudeTaskTypeWorkflow = "local_workflow"
	claudeTaskTypeBash     = "local_bash"
	// claudeSubagentHandbackTool delivers an auto-mode subagent's report to its caller; the report is shown as the child's final message.
	claudeSubagentHandbackTool = "SubagentHandback"
)

// errClaudeSessionGone reports that a session closed or exited before a turn could start on it.
var errClaudeSessionGone = errors.New("claude session is no longer running")

// claudeSessionStore keeps one interactive stream-json Claude process per session so the harness, its background shells and its backgrounded subagents survive across turns.
type claudeSessionStore struct {
	mu        sync.Mutex
	bySession map[string]*claudeSession
	// noPartial are the commands of Claude Code releases that refused --include-partial-messages; their replies come a block at a time.
	noPartial map[string]bool
}

type claudeTurn struct {
	ctx            context.Context
	req            TurnRequest
	sink           EventSink
	result         TurnResult
	lastText       strings.Builder
	done           chan struct{}
	err            error
	autonomousDone func(TurnResult, error)
	// limitText is the text of a rate_limit API error envelope; the turn's error result then reports a usage limit instead of streaming it as a reply.
	limitText string
	// failure is the assistant message that reports any other API error, held back until the result says whether the turn failed with it.
	failure map[string]any
	// compacting marks a /compact turn (see claude_compact.go); compacted records that Claude Code reported the compact boundary.
	compacting bool
	compacted  bool
	// contextTokens is what the turn's latest main-thread API request held in the context window (see claudeContextTokens).
	contextTokens int
}

type claudeTaskInfo struct {
	ID          string
	Type        string
	Description string
}

type claudeToolInput struct {
	description string
	command     string
}

type claudeChildCall struct {
	name  string
	input map[string]any
}

type claudeSubagentState struct {
	declared     bool // announced through task_started, so status comes from the task protocol
	backgrounded bool
	status       protocol.ProviderSubagentStatus
	calls        map[string]claudeChildCall
	textSeq      int
	model        string // the model that wrote its last message
}

type claudeSession struct {
	provider  *ClaudeProvider
	sessionID string
	key       string
	command   string // the binary with its leading arguments, as in claudeSessionStore.noPartial

	cmd     *exec.Cmd
	cancel  context.CancelFunc
	stdin   io.WriteCloser
	writeMu sync.Mutex
	stderr  *lockedBuffer
	exited  chan struct{}
	tmpMCP  string

	mu                sync.Mutex
	providerSessionID string
	turn              *claudeTurn
	turnPtr           atomic.Pointer[claudeTurn]
	turnPtrInit       atomic.Bool
	lastReq           TurnRequest
	reporter          BackgroundReporter
	idleTimer         *time.Timer
	closing           bool
	controlWaiters    map[string]chan map[string]any
	// rejectedLimits holds the reset time of each rate-limit window a rate_limit_event rejected. It lives on the session rather than the turn: once Claude Code knows a window is rejected it refuses later turns locally without another event.
	rejectedLimits map[string]time.Time

	// Background inventory (background_tasks_changed) and the tool inputs that describe its items.
	liveTasks    []claudeTaskInfo
	taskTools    map[string]string // task_id -> tool_use_id
	toolInputs   map[string]claudeToolInput
	monitorTools map[string]bool
	published    []BackgroundWorkInput
	// confirmedTasks is liveTasks as of the last change already delivered to the reporter; stop waits on it so the inventory is published before a stop returns.
	confirmedTasks []claudeTaskInfo
	bgChanged      chan struct{}

	// Provider subagents keyed by the parent Task tool_use id.
	subagentTasks map[string]string // task_id -> subagent id
	subagents     map[string]*claudeSubagentState
	parentInputs  map[string]map[string]any // Task/Agent tool_use id -> input

	// live is the reply being written (see claude_partial.go); only the read loop uses it.
	live claudeLiveMessage
	// spoke is set once the process sent a frame; only the read loop uses it.
	spoke bool
	// lastSessionID caches providerSessionID for the read loop so unchanged session_id frames skip locking and string copies.
	lastSessionID string
}

type lockedBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Keep only the tail: a long-lived process must not grow stderr without bound.
	if l.b.Len() > 64*1024 {
		tail := l.b.String()[l.b.Len()-16*1024:]
		l.b.Reset()
		l.b.WriteString(tail)
	}
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// claudeSessionKey fingerprints everything passed on the command line; a turn with a different fingerprint needs a new process.
func claudeSessionKey(bin string, prefix []string, req TurnRequest, partial bool) string {
	mcp, _ := json.Marshal(req.McpServers)
	// Process-level environment is fixed at spawn, so launch and per-agent env overrides are part of the fingerprint too (json.Marshal sorts map keys).
	launchEnv, _ := json.Marshal(req.Launch.Env)
	turnEnv, _ := json.Marshal(req.Env)
	// --resume is excluded: reusableFor matches the live session id separately, and it changes after the first turn.
	keyReq := req
	keyReq.Resume = nil
	args := strings.Join(claudeInteractiveArgs(prefix, keyReq, partial), "\x00")
	return strings.Join([]string{bin, req.Cwd, args, string(mcp), string(launchEnv), string(turnEnv)}, "\x00")
}

func claudeInteractiveArgs(prefix []string, req TurnRequest, partial bool) []string {
	args := append(append([]string(nil), prefix...), "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--permission-prompt-tool", "stdio")
	if partial {
		args = append(args, claudePartialFlag)
	}
	args = append(args, claudeOptionArgs(req)...)
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if req.ThinkingOption != "" {
		args = append(args, "--effort", req.ThinkingOption)
	}
	if req.SystemPrompt != "" {
		args = append(args, "--append-system-prompt", req.SystemPrompt)
	}
	if req.Resume != nil && req.Resume.ProviderSessionID != "" {
		args = append(args, "--resume", req.Resume.ProviderSessionID)
	}
	// Auto passes no --permission-mode: Claude's own auto classifier stays off and every gated tool keeps going through the stdio permission prompt, where Kaji's auto review decides it.
	switch req.Mode {
	case "plan":
		args = append(args, "--permission-mode", "plan")
	case "full-access":
		args = append(args, "--permission-mode", "bypassPermissions")
	default:
		// EveryAPI's saved dangerous mode adds --dangerously-skip-permissions to a launch that names no permission mode.
		if everyAPITool(req.Launch.Command) == "claude" {
			args = append(args, "--permission-mode", "default")
		}
	}
	return args
}

// acquire returns the session's live process when it matches the turn, replacing it otherwise.
func (c *ClaudeProvider) acquireSession(bin string, prefix []string, req TurnRequest) (*claudeSession, error) {
	command := claudeCommand(bin, prefix)
	store := &c.sessions
	store.mu.Lock()
	partial := !store.noPartial[command]
	key := claudeSessionKey(bin, prefix, req, partial)
	existing := store.bySession[req.SessionID]
	if existing != nil && !existing.reusableFor(key, req) {
		delete(store.bySession, req.SessionID)
		store.mu.Unlock()
		existing.close()
		// The next process resumes the same conversation, so this one must be gone first.
		<-existing.exited
		store.mu.Lock()
		existing = store.bySession[req.SessionID]
	}
	if existing != nil {
		store.mu.Unlock()
		return existing, nil
	}
	sess, err := c.startSession(bin, prefix, key, req, partial)
	if err != nil {
		store.mu.Unlock()
		return nil, err
	}
	if store.bySession == nil {
		store.bySession = make(map[string]*claudeSession)
	}
	store.bySession[req.SessionID] = sess
	store.mu.Unlock()
	return sess, nil
}

func (s *claudeSession) reusableFor(key string, req TurnRequest) bool {
	select {
	case <-s.exited:
		return false
	default:
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key != key || s.closing {
		return false
	}
	want := ""
	if req.Resume != nil {
		want = req.Resume.ProviderSessionID
	}
	return want == s.providerSessionID
}

func (c *ClaudeProvider) startSession(bin string, prefix []string, key string, req TurnRequest, partial bool) (*claudeSession, error) {
	args := claudeInteractiveArgs(prefix, req, partial)
	tmpMCP := ""
	if len(req.McpServers) > 0 {
		if f, err := writeTempMCPConfig(req.McpServers); err == nil {
			tmpMCP = f
			args = append(args, "--mcp-config", f)
		}
	}
	pctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(pctx, bin, args...)
	// Claude Code ends its background shells when it is terminated; they run in process groups of their own, so killing it would leave them behind.
	cmd.Cancel = func() error {
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = harnessExitGrace
	cmd.Dir = req.Cwd
	req.Launch.apply(cmd)
	applyTurnEnv(cmd, req.Env)
	applyLaunch(cmd, req)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stderr := &lockedBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		cancel()
		if tmpMCP != "" {
			_ = os.Remove(tmpMCP)
		}
		return nil, fmt.Errorf("start claude interactive: %w", err)
	}
	trackHarness(cmd, req.SessionID)
	s := &claudeSession{
		provider:       c,
		sessionID:      req.SessionID,
		key:            key,
		command:        claudeCommand(bin, prefix),
		cmd:            cmd,
		cancel:         cancel,
		stdin:          stdin,
		stderr:         stderr,
		exited:         make(chan struct{}),
		tmpMCP:         tmpMCP,
		controlWaiters: make(map[string]chan map[string]any),
		taskTools:      make(map[string]string),
		toolInputs:     make(map[string]claudeToolInput),
		monitorTools:   make(map[string]bool),
		bgChanged:      make(chan struct{}),
		subagentTasks:  make(map[string]string),
		subagents:      make(map[string]*claudeSubagentState),
		parentInputs:   make(map[string]map[string]any),
	}
	if req.Resume != nil {
		s.providerSessionID = req.Resume.ProviderSessionID
	}
	go s.readLoop(stdout)
	return s, nil
}

func (c *ClaudeProvider) dropSession(s *claudeSession) {
	c.sessions.mu.Lock()
	if c.sessions.bySession[s.sessionID] == s {
		delete(c.sessions.bySession, s.sessionID)
	}
	c.sessions.mu.Unlock()
	s.close()
}

// CloseSession releases a session's Claude process together with its background shells and subagents.
func (c *ClaudeProvider) CloseSession(sessionID string) {
	c.sessions.mu.Lock()
	s := c.sessions.bySession[sessionID]
	delete(c.sessions.bySession, sessionID)
	c.sessions.mu.Unlock()
	if s != nil {
		s.close()
	}
}

// stopHelpers closes every session's Claude process on daemon shutdown. A replaced registry (force false) leaves them alone: a turn may still be running on one, and idle sessions expire on their own.
func (c *ClaudeProvider) stopHelpers(force bool) {
	if !force {
		return
	}
	c.sessions.mu.Lock()
	sessions := make([]*claudeSession, 0, len(c.sessions.bySession))
	for id, s := range c.sessions.bySession {
		sessions = append(sessions, s)
		delete(c.sessions.bySession, id)
	}
	c.sessions.mu.Unlock()
	for _, s := range sessions {
		s.close()
	}
	for _, s := range sessions {
		<-s.exited
	}
}

// StopBackgroundWork asks Claude to stop one background task (stop_task) and waits until it leaves the inventory.
func (c *ClaudeProvider) StopBackgroundWork(ctx context.Context, sessionID, itemID string) error {
	c.sessions.mu.Lock()
	s := c.sessions.bySession[sessionID]
	c.sessions.mu.Unlock()
	if s == nil || !s.canStop(itemID) {
		return errors.New("background work is no longer available")
	}
	ctx, cancel := context.WithTimeout(ctx, claudeStopTimeout)
	defer cancel()
	if _, err := s.control(ctx, "stop_task", map[string]any{"task_id": itemID}); err != nil {
		return fmt.Errorf("stop background task: %w", err)
	}
	for {
		s.mu.Lock()
		live := false
		for _, t := range s.confirmedTasks {
			if t.ID == itemID {
				live = true
				break
			}
		}
		changed := s.bgChanged
		s.mu.Unlock()
		if !live {
			return nil
		}
		select {
		case <-changed:
		case <-s.exited:
			return nil
		case <-ctx.Done():
			return errors.New("background task stop was not confirmed in time")
		}
	}
}

func (s *claudeSession) canStop(itemID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range s.buildInventoryLocked() {
		if it.ID == itemID && it.CanStop {
			return true
		}
	}
	return false
}

// close asks the process to end and does not wait for it: the read loop, which sees it exit, can be what closes the session.
func (s *claudeSession) close() {
	s.mu.Lock()
	s.closing = true
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	s.mu.Unlock()
	// Not under writeMu: a write to a process that no longer reads holds it until the process is gone.
	s.cancel()
	_ = s.stdin.Close()
}

func (s *claudeSession) writeLine(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, _ = s.stdin.Write(append(b, '\n'))
}

// control sends a control_request to Claude and waits for its control_response.
func (s *claudeSession) control(ctx context.Context, subtype string, fields map[string]any) (map[string]any, error) {
	reqID := "kaji-" + uuid.NewString()[:8]
	ch := make(chan map[string]any, 1)
	s.mu.Lock()
	s.controlWaiters[reqID] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.controlWaiters, reqID)
		s.mu.Unlock()
	}()
	request := map[string]any{"subtype": subtype}
	for k, v := range fields {
		request[k] = v
	}
	s.writeLine(map[string]any{"type": "control_request", "request_id": reqID, "request": request})
	select {
	case resp := <-ch:
		if sub, _ := resp["subtype"].(string); sub == "error" {
			msg, _ := resp["error"].(string)
			if msg == "" {
				msg = subtype + " failed"
			}
			return resp, errors.New(msg)
		}
		return resp, nil
	case <-s.exited:
		return nil, errors.New("claude process exited")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *claudeSession) interrupt() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), claudeInterruptGrace)
		defer cancel()
		_, _ = s.control(ctx, "interrupt", nil)
	}()
}

// runTurn drives one user turn over the session and blocks until its result, an abort, or process exit.
func (s *claudeSession) runTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	return s.run(&claudeTurn{ctx: ctx, req: req, sink: sink, done: make(chan struct{})})
}

// run sends turn's prompt and blocks until its result, an abort, or process exit.
func (s *claudeSession) run(turn *claudeTurn) (TurnResult, error) {
	ctx, req := turn.ctx, turn.req
	s.mu.Lock()
	if s.closing {
		// terminate already ran (or is about to), so nothing would ever settle this turn.
		s.mu.Unlock()
		return TurnResult{}, errClaudeSessionGone
	}
	if s.turn != nil {
		s.mu.Unlock()
		return TurnResult{}, errors.New("claude session is already running a turn")
	}
	s.setTurnLocked(turn)
	s.lastReq = req
	if req.Background != nil {
		s.reporter = req.Background
	}
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	s.mu.Unlock()

	// Written on the side, as a process that does not read yet would keep a stopped turn waiting here.
	written := make(chan struct{})
	go func() {
		defer close(written)
		s.writeLine(map[string]any{
			"type": "user",
			"message": map[string]any{
				"role":    "user",
				"content": claudeContent(req),
			},
		})
	}()

	select {
	case <-turn.done:
		return turn.result, turn.err
	case <-ctx.Done():
	}
	go func() {
		// An interrupt that overtook its prompt would stop nothing.
		<-written
		s.interrupt()
	}()
	grace := time.NewTimer(claudeInterruptGrace)
	defer grace.Stop()
	select {
	case <-turn.done:
	case <-grace.C:
		s.provider.dropSession(s)
		<-turn.done
	}
	s.emit(s.cancelForegroundSubagents())
	return turn.result, ctx.Err()
}

func (s *claudeSession) setTurnLocked(t *claudeTurn) {
	s.turn = t
	s.turnPtr.Store(t)
	s.turnPtrInit.Store(true)
}

func (s *claudeSession) readLoop(stdout io.Reader) {
	for raw := range stdiorpc.NewLineReader(stdout).Lines() {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 {
			continue
		}
		s.handleRawLine(line)
	}
	waitErr := s.cmd.Wait()
	untrackHarness(s.cmd)
	s.terminate(waitErr)
}

func (s *claudeSession) handleRawLine(raw []byte) {
	if s.tryHandleFastStreamEvent(raw) {
		return
	}
	var ev map[string]any
	if err := json.Unmarshal(raw, &ev); err != nil {
		return
	}
	s.handle(ev)
}

// terminate settles everything the process owned once it exits.
func (s *claudeSession) terminate(waitErr error) {
	if s.tmpMCP != "" {
		_ = os.Remove(s.tmpMCP)
	}
	s.provider.sessionsForget(s)
	refused := s.refusedPartial()
	s.mu.Lock()
	turn := s.turn
	s.setTurnLocked(nil)
	closing := s.closing
	// Mark the session closed so a turn that acquired it just before the exit is refused instead of waiting forever.
	s.closing = true
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	hadInventory := len(s.published) > 0
	s.liveTasks = nil
	s.confirmedTasks = nil
	s.published = nil
	reporter := s.reporter
	var events []SubagentEvent
	for id, st := range s.subagents {
		if st.status == protocol.ProviderSubagentRunning {
			st.status = protocol.ProviderSubagentFailed
			events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Status: protocol.ProviderSubagentFailed})
		}
	}
	close(s.bgChanged)
	s.bgChanged = make(chan struct{})
	s.mu.Unlock()
	close(s.exited)

	if reporter != nil {
		if hadInventory {
			reporter.OnBackgroundWork(nil)
		}
		for _, ev := range events {
			reporter.OnSubagent(ev)
		}
	}
	if turn != nil {
		var err error
		switch {
		case turn.ctx != nil && turn.ctx.Err() != nil:
			err = turn.ctx.Err()
		case closing:
			err = errors.New("claude session closed")
		case refused:
			// The process never read the prompt, so the turn is started again without the flag.
			err = errClaudeSessionGone
		default:
			msg := strings.TrimSpace(s.stderr.String())
			if msg == "" && waitErr != nil {
				msg = waitErr.Error()
			}
			if msg == "" {
				msg = "claude exited before the turn completed"
			}
			err = claudeExitError(msg)
		}
		s.finishTurn(turn, err)
	}
}

func (c *ClaudeProvider) sessionsForget(s *claudeSession) {
	c.sessions.mu.Lock()
	if c.sessions.bySession[s.sessionID] == s {
		delete(c.sessions.bySession, s.sessionID)
	}
	c.sessions.mu.Unlock()
}

// finishTurn settles turn; only the read loop calls it.
func (s *claudeSession) finishTurn(turn *claudeTurn, err error) {
	s.live = claudeLiveMessage{}
	if turn.lastText.Len() > 0 {
		turn.result.LastText = turn.lastText.String()
	}
	s.mu.Lock()
	if s.turn == turn {
		s.setTurnLocked(nil)
	}
	if s.providerSessionID != "" {
		turn.result.Persistence = &protocol.SessionPersistenceHandle{Provider: "claude", ProviderSessionID: s.providerSessionID}
	}
	turn.err = err
	s.armIdleLocked()
	s.mu.Unlock()
	close(turn.done)
	if turn.autonomousDone != nil {
		turn.autonomousDone(turn.result, err)
	}
}

func (s *claudeSession) armIdleLocked() {
	if s.closing {
		return
	}
	if s.idleTimer != nil {
		s.idleTimer.Stop()
	}
	s.idleTimer = time.AfterFunc(claudeSessionIdleTimeout, s.idleCheck)
}

func (s *claudeSession) idleCheck() {
	s.mu.Lock()
	busy := s.turn != nil || len(s.liveTasks) > 0
	for _, st := range s.subagents {
		if st.status == protocol.ProviderSubagentRunning {
			busy = true
		}
	}
	if busy || s.closing {
		if !s.closing {
			s.armIdleLocked()
		}
		s.mu.Unlock()
		return
	}
	s.idleTimer = nil
	// Close under the same lock as the busy check so a turn racing the release is refused and retried on a fresh process.
	s.closing = true
	s.mu.Unlock()
	s.provider.dropSession(s)
}

// activeTurn returns the running turn, opening an autonomous one when Claude starts work on its own.
func (s *claudeSession) activeTurn() *claudeTurn {
	s.mu.Lock()
	if s.turn != nil || s.closing {
		t := s.turn
		s.mu.Unlock()
		return t
	}
	starter, _ := s.reporter.(AutonomousTurnStarter)
	req := s.lastReq
	s.mu.Unlock()
	if starter == nil {
		return nil
	}
	ctx, sink, done, ok := starter.StartAutonomousTurn()
	if !ok {
		return nil
	}
	turn := &claudeTurn{ctx: ctx, req: req, sink: sink, done: make(chan struct{}), autonomousDone: done}
	s.mu.Lock()
	if s.turn != nil {
		s.mu.Unlock()
		done(TurnResult{}, nil)
		return s.currentTurn()
	}
	s.setTurnLocked(turn)
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	s.mu.Unlock()
	go func() {
		select {
		case <-ctx.Done():
		case <-turn.done:
			return
		}
		s.interrupt()
		// Like a user turn, an autonomous turn that does not settle after the interrupt releases the process so the agent leaves the running state.
		grace := time.NewTimer(claudeInterruptGrace)
		defer grace.Stop()
		select {
		case <-turn.done:
		case <-grace.C:
			s.provider.dropSession(s)
		}
	}()
	return turn
}

func (s *claudeSession) currentTurn() *claudeTurn {
	if s.turnPtrInit.Load() {
		return s.turnPtr.Load()
	}
	s.mu.Lock()
	t := s.turn
	s.mu.Unlock()
	return t
}

func (s *claudeSession) handle(ev map[string]any) {
	s.spoke = true
	if sid, _ := ev["session_id"].(string); sid != "" {
		s.mu.Lock()
		s.providerSessionID = sid
		s.mu.Unlock()
	}
	typ, _ := ev["type"].(string)
	switch typ {
	case "rate_limit_event":
		// Claude Code reports account utilization once per query after its first API response; it is the only usage a turn reports without spending the usage endpoint's rate limit.
		if turn := s.currentTurn(); turn != nil {
			observeUsage(turn.sink, usage.Observation{Provider: "claude", Windows: readClaudeRateLimitUsage(ev["rate_limit_info"])})
		}
		s.trackRateLimitRejection(ev["rate_limit_info"])
	case "control_request":
		go s.handleControlRequest(ev)
	case "control_response":
		resp, _ := ev["response"].(map[string]any)
		reqID, _ := resp["request_id"].(string)
		s.mu.Lock()
		ch := s.controlWaiters[reqID]
		s.mu.Unlock()
		if ch != nil {
			select {
			case ch <- resp:
			default:
			}
		}
	case "system":
		s.handleSystem(ev)
	case "stream_event":
		s.handlePartial(ev)
	case "assistant", "user":
		s.observeTools(ev)
		if parent, _ := ev["parent_tool_use_id"].(string); parent != "" {
			s.emit(s.handleSidechain(parent, typ, ev))
			return
		}
		if typ == "user" && !hasToolResult(ev) {
			// Plain user frames are prompt echoes or queued task notifications; neither is turn output.
			return
		}
		if turn := s.activeTurn(); turn != nil {
			if apiErr, _ := ev["error"].(string); typ == "assistant" && apiErr == "rate_limit" {
				// Claude Code reports a refused request as an assistant message carrying the error; the turn's error result settles it as a usage limit.
				turn.limitText = assistantText(ev)
				return
			} else if typ == "assistant" && apiErr != "" && apiErr != "max_output_tokens" {
				turn.failure = ev
				return
			}
			if typ == "assistant" {
				if n := claudeContextTokens(ev); n > 0 {
					turn.contextTokens = n
				}
			}
			s.dispatch(turn, typ, ev)
		}
	case "result":
		turn := s.currentTurn()
		if turn == nil {
			return
		}
		if cost, ok := ev["total_cost_usd"].(float64); ok {
			u := protocol.SessionUsage{TotalCostUSD: cost}
			claudeResultUsage(ev, &u)
			// A /compact turn's own request says nothing about the compacted context, which the compaction row reports instead.
			if window := claudeContextWindow(ev); window > 0 && turn.contextTokens > 0 && !turn.compacting {
				u.ContextWindowMaxTokens = window
				u.ContextWindowUsed = turn.contextTokens
			}
			turn.result.Usage = &u
			turn.sink.OnUsage(u)
		}
		s.emit(s.settleUndeclaredSubagents())
		if isErr, _ := ev["is_error"].(bool); turn.failure != nil && !isErr {
			// The turn went well after all, so the message was one of its replies.
			s.dispatch(turn, "assistant", turn.failure)
		}
		var err error
		if turn.autonomousDone != nil && turn.ctx.Err() != nil {
			// An aborted autonomous turn settles as canceled; user turns report their own cancellation from runTurn.
			err = turn.ctx.Err()
		} else if lostErr := claudeLostSession(ev); lostErr != nil && turn.ctx.Err() == nil {
			err = lostErr
		} else if limitErr := s.usageLimitResult(turn, ev); limitErr != nil {
			err = limitErr
		} else if apiErr := failedResult(turn, ev); apiErr != nil {
			err = apiErr
		} else if turn.compacting && !turn.compacted && turn.ctx.Err() == nil {
			err = compactNotDone(ev)
		}
		s.finishTurn(turn, err)
	}
}

func hasToolResult(ev map[string]any) bool {
	msg, _ := ev["message"].(map[string]any)
	content, _ := msg["content"].([]any)
	for _, b := range content {
		if block, _ := b.(map[string]any); block["type"] == "tool_result" {
			return true
		}
	}
	return false
}

func (s *claudeSession) handleControlRequest(ev map[string]any) {
	reqID, _ := ev["request_id"].(string)
	creq, _ := ev["request"].(map[string]any)
	if subtype, _ := creq["subtype"].(string); subtype != "can_use_tool" {
		return
	}
	toolName, _ := creq["tool_name"].(string)
	input, _ := creq["input"].(map[string]any)
	s.mu.Lock()
	turn := s.turn
	req := s.lastReq
	s.mu.Unlock()
	ctx := context.Background()
	if turn != nil {
		ctx = turn.ctx
		req = turn.req
	} else {
		// A backgrounded subagent can ask for a tool after the parent turn ended; the prompt lives until the session closes.
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-s.exited:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	s.provider.handleClaudeControlTool(ctx, reqID, toolName, input, req, s.writeLine)
}

// dispatch maps a main-thread frame to the turn's sink.
func (s *claudeSession) dispatch(turn *claudeTurn, typ string, ev map[string]any) {
	msg, _ := ev["message"].(map[string]any)
	content, _ := msg["content"].([]any)
	msgID, _ := msg["id"].(string)
	for _, blockAny := range content {
		block, _ := blockAny.(map[string]any)
		btype, _ := block["type"].(string)
		switch {
		case typ == "assistant" && btype == "thinking":
			if t, _ := block["thinking"].(string); t != "" {
				if rest := s.live.rest(msgID, btype, t); rest != "" {
					turn.sink.OnReasoningDelta(rest)
				}
			}
		case typ == "assistant" && btype == "text":
			if t, _ := block["text"].(string); t != "" {
				if rest := s.live.rest(msgID, btype, t); rest != "" {
					turn.sink.OnAssistantDelta(rest)
				}
				turn.lastText.WriteString(t)
			}
		case typ == "assistant" && btype == "tool_use":
			id, _ := block["id"].(string)
			name, _ := block["name"].(string)
			input, _ := block["input"].(map[string]any)
			detail := normalizeToolDetail(name, input)
			if detail.Type == protocol.ToolDetailSubAgent {
				detail.SubAgentID = id
				s.mu.Lock()
				s.parentInputs[id] = input
				s.mu.Unlock()
			}
			s.live.cutOff = false // what follows a tool call is a new row
			turn.sink.OnToolCallStart(id, name, detail)
		case typ == "user" && btype == "tool_result":
			callID, _ := block["tool_use_id"].(string)
			isErr, _ := block["is_error"].(bool)
			status := protocol.ToolCallCompleted
			if isErr {
				status = protocol.ToolCallFailed
			}
			turn.sink.OnToolCallUpdate(callID, status, &protocol.ToolCallDetail{
				Type:     protocol.ToolDetailPlainText,
				Output:   stringifyToolContent(block["content"]),
				Pictures: turn.req.Pictures.keep(block["content"]),
			})
		}
	}
}

// observeTools records Bash/Monitor inputs so background shells show their command and monitors their kind.
func (s *claudeSession) observeTools(ev map[string]any) {
	if t, _ := ev["type"].(string); t != "assistant" {
		return
	}
	msg, _ := ev["message"].(map[string]any)
	content, _ := msg["content"].([]any)
	changed := false
	s.mu.Lock()
	for _, b := range content {
		block, _ := b.(map[string]any)
		if block["type"] != "tool_use" {
			continue
		}
		name, _ := block["name"].(string)
		id, _ := block["id"].(string)
		if id == "" || (name != "Bash" && name != "Monitor") {
			continue
		}
		input, _ := block["input"].(map[string]any)
		next := claudeToolInput{
			description: strings.TrimSpace(firstString(input, "description")),
			command:     strings.TrimSpace(firstString(input, "command")),
		}
		if name == "Monitor" && !s.monitorTools[id] {
			s.monitorTools[id] = true
			changed = true
		}
		if s.toolInputs[id] != next {
			s.toolInputs[id] = next
			changed = true
		}
	}
	var items []BackgroundWorkInput
	publish := false
	if changed && len(s.liveTasks) > 0 {
		items, publish = s.refreshInventoryLocked()
	}
	reporter := s.reporter
	s.mu.Unlock()
	if publish && reporter != nil {
		reporter.OnBackgroundWork(items)
	}
}

func (s *claudeSession) handleSystem(ev map[string]any) {
	subtype, _ := ev["subtype"].(string)
	switch subtype {
	case "background_tasks_changed":
		rawTasks, _ := ev["tasks"].([]any)
		tasks := make([]claudeTaskInfo, 0, len(rawTasks))
		for _, rt := range rawTasks {
			m, _ := rt.(map[string]any)
			id, _ := m["task_id"].(string)
			if id == "" {
				continue
			}
			typ, _ := m["task_type"].(string)
			desc, _ := m["description"].(string)
			tasks = append(tasks, claudeTaskInfo{ID: id, Type: typ, Description: strings.TrimSpace(desc)})
		}
		s.mu.Lock()
		events := s.trackBackgroundSubagentsLocked(s.liveTasks, tasks)
		s.liveTasks = tasks
		items, publish := s.refreshInventoryLocked()
		reporter := s.reporter
		s.mu.Unlock()
		if publish && reporter != nil {
			reporter.OnBackgroundWork(items)
		}
		s.emit(events)
		s.mu.Lock()
		s.confirmedTasks = tasks
		close(s.bgChanged)
		s.bgChanged = make(chan struct{})
		s.mu.Unlock()
	case "compact_boundary":
		if turn := s.currentTurn(); turn != nil && turn.compacting {
			turn.compacted = true
			turn.result.Compaction = readClaudeCompactBoundary(ev)
		}
	case "task_started":
		s.emit(s.observeTaskStarted(ev))
	case "task_updated":
		taskID, _ := ev["task_id"].(string)
		patch, _ := ev["patch"].(map[string]any)
		s.mu.Lock()
		id := s.subagentTasks[taskID]
		st := s.subagents[id]
		var events []SubagentEvent
		if st != nil {
			if bg, ok := patch["is_backgrounded"].(bool); ok {
				if bg && !st.backgrounded {
					events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Background: true})
				}
				st.backgrounded = bg
			}
			if status := mapClaudeTaskStatus(firstString(patch, "status")); status != "" && status != st.status {
				st.status = status
				events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Status: status})
			}
		}
		s.mu.Unlock()
		s.emit(events)
	case "task_notification":
		taskID, _ := ev["task_id"].(string)
		s.mu.Lock()
		id := s.subagentTasks[taskID]
		st := s.subagents[id]
		var events []SubagentEvent
		if st != nil {
			if status := mapClaudeTaskStatus(firstString(ev, "status")); status != "" && status != st.status {
				st.status = status
				events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Status: status})
			}
		}
		s.mu.Unlock()
		s.emit(events)
	}
}

// trackBackgroundSubagentsLocked compares the list of background tasks with the one before it. A listed subagent goes on after its turn. One that left the list without an end of its own (its process died, or it was paused) no longer runs; Claude Code reports a proper end before it shortens the list.
func (s *claudeSession) trackBackgroundSubagentsLocked(before, now []claudeTaskInfo) []SubagentEvent {
	var events []SubagentEvent
	listed := make(map[string]bool, len(now))
	for _, t := range now {
		listed[t.ID] = true
		id := s.subagentTasks[t.ID]
		if st := s.subagents[id]; st != nil && !st.backgrounded {
			st.backgrounded = true
			events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Background: true})
		}
	}
	for _, t := range before {
		id := s.subagentTasks[t.ID]
		if st := s.subagents[id]; st != nil && !listed[t.ID] && st.status == protocol.ProviderSubagentRunning {
			st.status = protocol.ProviderSubagentCanceled
			events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Status: st.status})
		}
	}
	return events
}

// mapClaudeTaskStatus maps Claude task statuses onto subagent statuses; killed and stopped are cancellations, not failures.
func mapClaudeTaskStatus(status string) protocol.ProviderSubagentStatus {
	switch status {
	case "pending", "running", "paused":
		return protocol.ProviderSubagentRunning
	case "completed":
		return protocol.ProviderSubagentCompleted
	case "failed":
		return protocol.ProviderSubagentFailed
	case "killed", "stopped":
		return protocol.ProviderSubagentCanceled
	default:
		return ""
	}
}

func (s *claudeSession) observeTaskStarted(ev map[string]any) []SubagentEvent {
	taskID, _ := ev["task_id"].(string)
	toolUseID, _ := ev["tool_use_id"].(string)
	taskType, _ := ev["task_type"].(string)
	subagentType := strings.TrimSpace(firstString(ev, "subagent_type"))
	description := strings.TrimSpace(firstString(ev, "description"))
	backgrounded, _ := ev["is_backgrounded"].(bool)
	if taskID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if toolUseID != "" {
		s.taskTools[taskID] = toolUseID
	}
	// task_type separates subagents from background shells; releases without it only announce a subagent_type for subagents.
	isSubagent := taskType == claudeTaskTypeSubagent || taskType == claudeTaskTypeWorkflow || (taskType == "" && subagentType != "")
	if !isSubagent || toolUseID == "" {
		return nil
	}
	s.subagentTasks[taskID] = toolUseID
	st := s.subagentStateLocked(toolUseID)
	st.declared = true
	// The task can be on the list of background tasks before it is announced; workflows carry no flag of their own.
	st.backgrounded = backgrounded || slices.ContainsFunc(s.liveTasks, func(t claudeTaskInfo) bool { return t.ID == taskID })
	st.status = protocol.ProviderSubagentRunning
	title := subagentType
	if title == "" && taskType == claudeTaskTypeWorkflow {
		title = "Workflow"
	}
	if title == "" {
		title = firstString(s.parentInputs[toolUseID], "subagent_type", "name")
	}
	if title == "" {
		title = "Claude subagent"
	}
	if description == "" {
		description = firstString(s.parentInputs[toolUseID], "description")
	}
	return []SubagentEvent{{
		Type:        SubagentUpsert,
		ID:          toolUseID,
		Title:       title,
		Description: description,
		Status:      protocol.ProviderSubagentRunning,
		ToolCallID:  toolUseID,
		Cwd:         s.lastReq.Cwd,
		Background:  st.backgrounded,
	}}
}

func (s *claudeSession) subagentStateLocked(id string) *claudeSubagentState {
	st := s.subagents[id]
	if st == nil {
		st = &claudeSubagentState{status: protocol.ProviderSubagentRunning, calls: make(map[string]claudeChildCall)}
		s.subagents[id] = st
	}
	return st
}

// handleSidechain maps a frame a subagent emitted (parent_tool_use_id set) onto that subagent's own timeline.
func (s *claudeSession) handleSidechain(parentID, typ string, ev map[string]any) []SubagentEvent {
	msg, _ := ev["message"].(map[string]any)
	content, _ := msg["content"].([]any)
	msgID, _ := msg["id"].(string)
	s.mu.Lock()
	defer s.mu.Unlock()
	var events []SubagentEvent
	st, known := s.subagents[parentID]
	if !known {
		st = s.subagentStateLocked(parentID)
		input := s.parentInputs[parentID]
		title := firstString(input, "subagent_type", "name")
		if title == "" {
			title = "Claude subagent"
		}
		events = append(events, SubagentEvent{
			Type:        SubagentUpsert,
			ID:          parentID,
			Title:       title,
			Description: firstString(input, "description"),
			Status:      protocol.ProviderSubagentRunning,
			ToolCallID:  parentID,
			Cwd:         s.lastReq.Cwd,
		})
	}
	// The answer names the model that wrote it, which can be another one than the prompt asked for. Claude Code puts its own error messages under "<synthetic>".
	if model := firstString(msg, "model"); typ == "assistant" && model != "" && model != st.model && !strings.HasPrefix(model, "<") {
		st.model = model
		events = append(events, SubagentEvent{Type: SubagentUpsert, ID: parentID, Subtitle: claudeModelName(model)})
	}
	timeline := func(item protocol.TimelineItem) {
		it := item
		events = append(events, SubagentEvent{Type: SubagentTimeline, ID: parentID, Item: &it})
	}
	nextTextID := func(kind string) string {
		st.textSeq++
		if msgID != "" {
			return fmt.Sprintf("%s-%s-%d", msgID, kind, st.textSeq)
		}
		return fmt.Sprintf("%s-%s-%d", parentID, kind, st.textSeq)
	}
	for _, blockAny := range content {
		block, _ := blockAny.(map[string]any)
		btype, _ := block["type"].(string)
		switch {
		case typ == "assistant" && btype == "text":
			if t := strings.TrimSpace(firstString(block, "text")); t != "" {
				timeline(protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: nextTextID("text"), Text: t})
			}
		case typ == "assistant" && btype == "thinking":
			if t := strings.TrimSpace(firstString(block, "thinking")); t != "" {
				timeline(protocol.TimelineItem{Type: protocol.TimelineReasoning, ID: nextTextID("reasoning"), Text: t})
			}
		case typ == "assistant" && (btype == "tool_use" || btype == "mcp_tool_use" || btype == "server_tool_use"):
			id, _ := block["id"].(string)
			name, _ := block["name"].(string)
			input, _ := block["input"].(map[string]any)
			if id == "" || name == "" {
				continue
			}
			if name == claudeSubagentHandbackTool {
				st.calls[id] = claudeChildCall{name: name}
				if report := strings.TrimSpace(firstString(input, "message")); report != "" {
					timeline(protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, ID: id, Text: report})
				}
				continue
			}
			st.calls[id] = claudeChildCall{name: name, input: input}
			timeline(protocol.TimelineItem{
				Type:       protocol.TimelineToolCall,
				ID:         id,
				CallID:     id,
				ToolName:   name,
				ToolStatus: protocol.ToolCallRunning,
				Detail:     normalizeToolDetail(name, input),
			})
		case typ == "user" && btype == "tool_result":
			callID, _ := block["tool_use_id"].(string)
			call, ok := st.calls[callID]
			if !ok || call.name == claudeSubagentHandbackTool {
				continue
			}
			delete(st.calls, callID)
			status := protocol.ToolCallCompleted
			if isErr, _ := block["is_error"].(bool); isErr {
				status = protocol.ToolCallFailed
			}
			detail := normalizeToolDetail(call.name, call.input)
			detail.Output = stringifyToolContent(block["content"])
			detail.Pictures = s.lastReq.Pictures.keep(block["content"])
			timeline(protocol.TimelineItem{
				Type:       protocol.TimelineToolCall,
				ID:         callID,
				CallID:     callID,
				ToolName:   call.name,
				ToolStatus: status,
				Detail:     detail,
			})
		}
	}
	return events
}

// settleUndeclaredSubagents completes subagents seen only through sidechain frames when the parent turn ends; older releases announce no task lifecycle, so the turn's end is the only completion signal.
func (s *claudeSession) settleUndeclaredSubagents() []SubagentEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	var events []SubagentEvent
	for id, st := range s.subagents {
		if !st.declared && st.status == protocol.ProviderSubagentRunning {
			st.status = protocol.ProviderSubagentCompleted
			events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Status: protocol.ProviderSubagentCompleted})
		}
	}
	return events
}

// cancelForegroundSubagents marks the subagents an aborted turn was running in the foreground as canceled; backgrounded ones outlive the turn.
func (s *claudeSession) cancelForegroundSubagents() []SubagentEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	var events []SubagentEvent
	for id, st := range s.subagents {
		if st.backgrounded || st.status != protocol.ProviderSubagentRunning {
			continue
		}
		st.status = protocol.ProviderSubagentCanceled
		events = append(events, SubagentEvent{Type: SubagentUpsert, ID: id, Status: protocol.ProviderSubagentCanceled})
	}
	return events
}

func (s *claudeSession) emit(events []SubagentEvent) {
	if len(events) == 0 {
		return
	}
	s.mu.Lock()
	reporter := s.reporter
	s.mu.Unlock()
	if reporter == nil {
		return
	}
	for _, ev := range events {
		reporter.OnSubagent(ev)
	}
}

// buildInventoryLocked maps live tasks to background work. Subagents and workflows live in the subagent track instead.
func (s *claudeSession) buildInventoryLocked() []BackgroundWorkInput {
	items := make([]BackgroundWorkInput, 0, len(s.liveTasks))
	for _, t := range s.liveTasks {
		if t.Type == claudeTaskTypeSubagent || t.Type == claudeTaskTypeWorkflow {
			continue
		}
		item := BackgroundWorkInput{ID: t.ID, Kind: protocol.BackgroundWorkKindOther, Description: t.Description, CanStop: t.Type == claudeTaskTypeBash}
		if t.Type == claudeTaskTypeBash {
			item.Kind = protocol.BackgroundWorkKindShell
		}
		tool := s.taskTools[t.ID]
		if s.monitorTools[tool] {
			item.Kind = protocol.BackgroundWorkKindMonitor
		}
		if in, ok := s.toolInputs[tool]; ok {
			if in.description != "" {
				item.Description = in.description
			}
			if in.command != "" {
				item.Command = in.command
			}
		}
		items = append(items, item)
	}
	return items
}

func (s *claudeSession) refreshInventoryLocked() ([]BackgroundWorkInput, bool) {
	items := s.buildInventoryLocked()
	if len(items) == len(s.published) {
		same := true
		for i := range items {
			if items[i] != s.published[i] {
				same = false
				break
			}
		}
		if same {
			return nil, false
		}
	}
	s.published = items
	return items, true
}

// trackRateLimitRejection records or clears the rejected window a rate_limit_event describes.
func (s *claudeSession) trackRateLimitRejection(info any) {
	window, resetAt, rejected, ok := readClaudeRateLimitRejection(info)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !rejected {
		delete(s.rejectedLimits, window)
		return
	}
	if resetAt.IsZero() {
		return
	}
	if s.rejectedLimits == nil {
		s.rejectedLimits = make(map[string]time.Time)
	}
	s.rejectedLimits[window] = resetAt
}

// usageLimitResult turns an error result into a UsageLimitError when the turn hit a rate_limit error or a window is rejected. Several rejected windows reset at the latest of them, since waking earlier only hits the limit again. Windows already past their reset are reported once and then dropped: Claude Code refuses locally without a new event, so repeating a stale time would schedule immediate retries forever.
func (s *claudeSession) usageLimitResult(turn *claudeTurn, ev map[string]any) error {
	if isErr, _ := ev["is_error"].(bool); !isErr || turn.ctx.Err() != nil {
		return nil
	}
	s.mu.Lock()
	var resetAt time.Time
	for _, at := range s.rejectedLimits {
		if at.After(resetAt) {
			resetAt = at
		}
	}
	now := time.Now()
	for window, at := range s.rejectedLimits {
		if !at.After(now) {
			delete(s.rejectedLimits, window)
		}
	}
	s.mu.Unlock()
	if turn.limitText == "" && resetAt.IsZero() {
		return nil
	}
	msg, _ := ev["result"].(string)
	msg = strings.TrimSpace(msg)
	if msg == "" {
		msg = turn.limitText
	}
	if msg == "" {
		msg = "Claude usage limit reached"
	}
	return &UsageLimitError{Message: msg, ResetAt: resetAt}
}

// failedResult turns an error result into the turn's error when a request to the API failed for good: the service is down, the login or the model is refused, the credit is used up. Claude Code reports these like a reply, so the turn would otherwise look finished.
func failedResult(turn *claudeTurn, ev map[string]any) error {
	if isErr, _ := ev["is_error"].(bool); !isErr || turn.ctx.Err() != nil {
		return nil
	}
	msg, _ := ev["result"].(string)
	msg = strings.TrimSpace(msg)
	if turn.failure == nil && !(strings.Contains(msg, "API Error") && IsPassingError(msg)) {
		return nil
	}
	return errors.New(cmp.Or(msg, assistantText(turn.failure), "Claude Code could not reach the model"))
}

// assistantText joins the text blocks of an assistant frame.
func assistantText(ev map[string]any) string {
	msg, _ := ev["message"].(map[string]any)
	content, _ := msg["content"].([]any)
	var parts []string
	for _, b := range content {
		if block, _ := b.(map[string]any); block["type"] == "text" {
			if t, _ := block["text"].(string); t != "" {
				parts = append(parts, t)
			}
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}
