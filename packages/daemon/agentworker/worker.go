//go:build !js

package agentworker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/signal"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/sourcegraph/jsonrpc2"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/daemon/usage"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// idleExit is how long a worker with no turn, no harness process and nothing left to deliver stays before it exits.
	idleExit = time.Minute
	// undeliveredExit bounds how long a worker keeps finished work for a daemon that never comes back.
	undeliveredExit = 7 * 24 * time.Hour
	// watchInterval is how often a worker looks at its harness processes and whether it can exit.
	watchInterval = time.Second
	// stopWait bounds how long an ending worker waits for its turns to stop their harness; it stays below the daemon's exitTimeout.
	stopWait = 4 * time.Second
	// steerBacklog is how many messages a turn holds until its provider takes them.
	steerBacklog = 64
)

// Options configures a worker process.
type Options struct {
	SessionID  string
	SocketPath string
	MetaPath   string
	// Build identifies the Kaji build the worker runs.
	Build string
	// IdleExit overrides how long an idle worker stays; zero keeps the default.
	IdleExit time.Duration
}

// workerMeta is the file that lets a later daemon find the worker.
type workerMeta struct {
	SessionID  string `json:"sessionId"`
	SocketPath string `json:"socketPath"`
	Build      string `json:"build"`
	PID        int    `json:"pid"`
}

// errClosing answers a daemon that reaches a worker on its way out.
var errClosing = &jsonrpc2.Error{Code: codeShuttingDown, Message: "the agent worker is shutting down"}

type worker struct {
	opts Options

	mu                 sync.Mutex
	cond               *sync.Cond // signals new log entries and connection changes
	log                []entry
	sessionScopedCount atomic.Int32
	askEntryCount      int
	seq                uint64
	turns              map[string]*workerTurn
	order              []string // turn IDs, oldest first
	asks               map[string]chan answerParams
	prov               providers.Provider
	adapter            providers.Adapter
	running            sync.WaitGroup // turns whose provider has not returned
	conn               *stdiorpc.Conn
	lost               chan struct{} // closed when conn is replaced or ends
	closing            bool
	exit               chan struct{}
	exitOnce           sync.Once

	background []providers.BackgroundWorkInput
	subagents  map[string]bool // running
	harness    []providers.HarnessProcess
	// turnEnded is when the last turn ended.
	turnEnded time.Time
}

type workerTurn struct {
	id         string
	profileID  string
	autonomous bool
	cancel     context.CancelFunc
	steer      chan string // nil when nobody steers the turn
	done       bool
}

// Run hosts one session's provider session until it has nothing left to do.
func Run(opts Options) error {
	if opts.SessionID == "" || opts.SocketPath == "" || opts.MetaPath == "" {
		return errors.New("session, socket and meta are required")
	}
	if opts.IdleExit <= 0 {
		opts.IdleExit = idleExit
	}
	lowerSession()
	ln, err := net.Listen("unix", opts.SocketPath)
	if err != nil {
		return err
	}
	defer removeFiles(opts.SocketPath, opts.MetaPath)
	defer ln.Close()
	if err := os.Chmod(opts.SocketPath, 0o600); err != nil {
		return err
	}
	meta, err := json.Marshal(workerMeta{SessionID: opts.SessionID, SocketPath: opts.SocketPath, Build: opts.Build, PID: os.Getpid()})
	if err != nil {
		return err
	}
	if err := os.WriteFile(opts.MetaPath, meta, 0o600); err != nil {
		return err
	}

	w := &worker{
		opts:      opts,
		turns:     make(map[string]*workerTurn),
		asks:      make(map[string]chan answerParams),
		subagents: make(map[string]bool),
		exit:      make(chan struct{}),
	}
	w.cond = sync.NewCond(&w.mu)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(sig)
	go func() {
		select {
		case <-sig:
			w.stop()
		case <-w.exit:
		}
	}()
	go w.watch()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			w.serve(c)
		}
	}()
	<-w.exit
	w.mu.Lock()
	prov := w.prov
	for _, t := range w.turns {
		if t.cancel != nil {
			t.cancel()
		}
	}
	w.mu.Unlock()
	closeSession(prov, opts.SessionID)
	// Most providers end their harness when the turn returns; one that outlives its turns was just asked to end.
	ended := make(chan struct{})
	go func() {
		w.running.Wait()
		for len(providers.HarnessProcesses()) > 0 {
			time.Sleep(20 * time.Millisecond)
		}
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(stopWait):
	}
	return nil
}

// closeSession ends the harness session prov keeps between turns, if it keeps one.
func closeSession(prov providers.Provider, sessionID string) {
	if c, ok := prov.(providers.SessionCloser); ok {
		c.CloseSession(sessionID)
	}
}

// stop ends the worker. No turn can start any more.
func (w *worker) stop() {
	w.mu.Lock()
	w.closing = true
	w.mu.Unlock()
	w.exitOnce.Do(func() { close(w.exit) })
}

// watch reports the harness processes and ends the worker once it is idle for long enough.
func (w *worker) watch() {
	t := time.NewTicker(watchInterval)
	defer t.Stop()
	idleSince, finishedSince := time.Now(), time.Now()
	for {
		select {
		case <-w.exit:
			return
		case <-t.C:
		}
		procs := providers.HarnessProcesses()
		w.mu.Lock()
		if (len(procs) != 0 || len(w.harness) != 0) && !slices.Equal(pids(procs), pids(w.harness)) {
			w.harness = procs
			w.appendLocked(entry{Kind: kindHarness, extra: &entryExtra{Harness: procs}})
		}
		running := len(procs) > 0
		for _, turn := range w.turns {
			running = running || !turn.done
		}
		idle := !running && len(w.log) == 0
		if !idle {
			idleSince = time.Now()
		}
		if running || w.conn != nil {
			finishedSince = time.Now()
		}
		quit := time.Since(idleSince) >= w.opts.IdleExit || time.Since(finishedSince) >= undeliveredExit
		if quit {
			w.closing = true
		}
		w.mu.Unlock()
		if quit {
			w.stop()
			return
		}
	}
}

func pids(procs []providers.HarnessProcess) []int {
	out := make([]int, 0, len(procs))
	for _, p := range procs {
		out = append(out, p.PID)
	}
	slices.Sort(out)
	return out
}

// appendLocked adds e to the log and wakes the sender. Caller holds w.mu.
func (w *worker) appendLocked(e entry) {
	w.seq++
	e.Seq = w.seq
	if e.sessionScoped() {
		w.sessionScopedCount.Add(1)
	}
	if e.Kind == kindPermission || e.Kind == kindQuestion {
		w.askEntryCount++
	}
	w.log = append(w.log, e)
	w.cond.Broadcast()
}

// deleteLogLocked removes every entry matching drop and keeps w.sessionScopedCount and w.askEntryCount accurate. Caller holds w.mu.
func (w *worker) deleteLogLocked(drop func(e entry) bool) {
	w.log = slices.DeleteFunc(w.log, func(e entry) bool {
		if !drop(e) {
			return false
		}
		if e.sessionScoped() {
			w.sessionScopedCount.Add(-1)
		}
		if e.Kind == kindPermission || e.Kind == kindQuestion {
			w.askEntryCount--
		}
		return true
	})
}

func (w *worker) append(e entry) {
	w.mu.Lock()
	w.appendLocked(e)
	w.mu.Unlock()
}

// serve handles one daemon connection; the latest one that attaches receives the log.
func (w *worker) serve(c net.Conn) {
	lost := make(chan struct{})
	ready := make(chan struct{})
	var conn *stdiorpc.Conn
	conn = stdiorpc.New(c, c, stdiorpc.Options{Name: "agent worker", Handle: func(r *stdiorpc.Request) {
		<-ready
		w.handle(conn, lost, r)
	}})
	close(ready)
	go func() {
		<-conn.Drained()
		w.mu.Lock()
		if w.conn == conn {
			w.conn = nil
			close(lost)
			w.cond.Broadcast()
		}
		w.mu.Unlock()
		_ = c.Close()
	}()
}

func (w *worker) handle(conn *stdiorpc.Conn, lost chan struct{}, r *stdiorpc.Request) {
	switch r.Method {
	case methodAttach:
		w.mu.Lock()
		if w.closing {
			w.mu.Unlock()
			_ = r.Reply(nil, errClosing)
			return
		}
		if w.conn != nil && w.conn != conn {
			old := w.conn
			close(w.lost)
			go old.Close()
		}
		w.conn, w.lost = conn, lost
		w.compactLocked()
		if w.sessionScopedCount.Load() > 0 {
			w.deleteLogLocked(func(e entry) bool { return e.Kind == kindReplayed })
		}
		w.appendLocked(entry{Kind: kindReplayed})
		state := attachState{Wire: wireVersion, Build: w.opts.Build, PID: os.Getpid(), Background: w.background, Harness: w.harness}
		state.IdleSince = w.turnEnded
		for _, id := range w.order {
			t := w.turns[id]
			if !t.done {
				state.IdleSince = time.Time{}
			}
			state.Turns = append(state.Turns, turnState{ID: id, ProfileID: t.profileID, Autonomous: t.autonomous})
		}
		for id := range w.subagents {
			state.Subagents = append(state.Subagents, id)
		}
		w.mu.Unlock()
		_ = r.Reply(state, nil)
		go w.send(conn)
	case methodStart:
		p, err := decode[startParams](r.Params)
		if err == nil {
			err = w.start(p)
		}
		_ = r.Reply(struct{}{}, err)
	case methodCancel:
		p, err := decode[turnParams](r.Params)
		w.mu.Lock()
		if t := w.turns[p.TurnID]; t != nil && t.cancel != nil {
			t.cancel()
		}
		w.mu.Unlock()
		_ = r.Reply(struct{}{}, err)
	case methodSettle:
		p, err := decode[turnParams](r.Params)
		w.settle(p.TurnID)
		_ = r.Reply(struct{}{}, err)
	case methodSteer:
		p, err := decode[steerParams](r.Params)
		if err == nil {
			err = w.steer(p)
		}
		_ = r.Reply(struct{}{}, err)
	case methodAnswer:
		p, err := decode[answerParams](r.Params)
		w.answer(p)
		_ = r.Reply(struct{}{}, err)
	case methodAck:
		if w.sessionScopedCount.Load() == 0 {
			return
		}
		p, _ := decode[ackParams](r.Params)
		w.mu.Lock()
		if w.sessionScopedCount.Load() > 0 {
			w.deleteLogLocked(func(e entry) bool { return e.sessionScoped() && e.Seq <= p.Seq })
		}
		w.mu.Unlock()
	case methodStop:
		p, err := decode[stopParams](r.Params)
		if err != nil {
			_ = r.Reply(nil, err)
			return
		}
		go func() {
			w.mu.Lock()
			prov := w.prov
			w.mu.Unlock()
			stopper, ok := prov.(providers.BackgroundWorkStopper)
			if !ok {
				_ = r.Reply(nil, errors.New("background work is no longer available"))
				return
			}
			_ = r.Reply(struct{}{}, stopper.StopBackgroundWork(context.Background(), w.opts.SessionID, p.ItemID))
		}()
	case methodClose:
		go func() {
			w.mu.Lock()
			prov := w.prov
			w.mu.Unlock()
			closeSession(prov, w.opts.SessionID)
			_ = r.Reply(struct{}{}, nil)
		}()
	case methodExit:
		_ = r.Reply(struct{}{}, nil)
		w.stop()
	default:
		_ = r.Reply(nil, stdiorpc.MethodNotFound("unknown method "+r.Method))
	}
}

// send delivers the log to conn while it is the worker's connection.
func (w *worker) send(conn *stdiorpc.Conn) {
	var sent uint64
	lastIdx := 0
	var batchBuf [64]entry
	for {
		w.mu.Lock()
		n := 0
		for {
			if w.conn != conn {
				w.mu.Unlock()
				return
			}
			if len(w.log) > 0 && w.log[len(w.log)-1].Seq > sent {
				var i int
				if lastIdx < len(w.log) && w.log[lastIdx].Seq == sent {
					i = lastIdx + 1
				} else if lastIdx > 0 && lastIdx <= len(w.log) && w.log[lastIdx-1].Seq == sent {
					i = lastIdx
				} else {
					i, _ = slices.BinarySearchFunc(w.log, sent+1, func(e entry, seq uint64) int { return cmp.Compare(e.Seq, seq) })
				}
				if i < len(w.log) {
					n = copy(batchBuf[:], w.log[i:min(len(w.log), i+len(batchBuf))])
					lastIdx = i + n - 1
					break
				}
			}
			w.cond.Wait()
		}
		w.mu.Unlock()
		batch := batchBuf[:n]
		lastSeq := batch[n-1].Seq
		err := conn.Notify(methodEvents, entryBatch(batch))
		clear(batch)
		if err != nil {
			return
		}
		sent = lastSeq
	}
}

// compactLocked joins neighbouring text chunks of a turn, so a daemon that connects late replays messages instead of chunks. Only call it while no connection has read part of the log. Caller holds w.mu.
func (w *worker) compactLocked() {
	log := w.log
	n := len(log)
	out := log[:0]
	for i := 0; i < n; {
		e := &log[i]
		if e.Kind == kindAssistant || e.Kind == kindReasoning {
			kind, turnID := e.Kind, e.TurnID
			j := i + 1
			if j < n && log[j].Kind == kind && log[j].TurnID == turnID {
				totalLen := len(e.Text) + len(log[j].Text)
				j++
				for j < n && log[j].Kind == kind && log[j].TurnID == turnID {
					totalLen += len(log[j].Text)
					j++
				}
				var b strings.Builder
				b.Grow(totalLen)
				for k := i; k < j; k++ {
					b.WriteString(log[k].Text)
				}
				merged := *e
				merged.Seq = log[j-1].Seq
				merged.Text = b.String()
				out = append(out, merged)
				i = j
				continue
			}
		}
		out = append(out, *e)
		i++
	}
	clear(log[len(out):])
	w.log = out
}

func (w *worker) start(p startParams) error {
	id := p.Request.TurnID
	if id == "" {
		return errors.New("a turn needs an id")
	}
	next, err := p.Adapter.Provider()
	if err != nil {
		return err
	}
	if _, ok := next.(providers.Compactor); p.Compact && !ok {
		return providers.ErrCompactionUnsupported
	}
	ctx, cancel := context.WithCancel(context.Background())
	turn := &workerTurn{id: id, profileID: p.Request.Launch.ProfileID, cancel: cancel}
	if p.Request.Steer {
		turn.steer = make(chan string, steerBacklog)
	}
	w.mu.Lock()
	if w.closing {
		w.mu.Unlock()
		cancel()
		return errClosing
	}
	if w.turns[id] != nil {
		w.mu.Unlock()
		cancel()
		return errors.New("the turn already runs")
	}
	old := w.prov
	if old == nil || !reflect.DeepEqual(w.adapter, p.Adapter) {
		w.prov, w.adapter = next, p.Adapter
	} else {
		old = nil
	}
	prov := w.prov
	w.running.Add(1)
	w.turns[id] = turn
	w.order = append(w.order, id)
	w.mu.Unlock()

	req := p.Request.request()
	req.Background = (*reporter)(w)
	if turn.steer != nil {
		req.SteerCh = turn.steer
	}
	req.AskPermissionResponse = func(ctx context.Context, r protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
		if r.ID == "" {
			// The request keeps its ID across daemons.
			r.ID = "perm-" + uuid.NewString()[:8]
		}
		a, err := w.ask(ctx, turn, entry{Kind: kindPermission, extra: &entryExtra{Permission: &r}})
		if err != nil || a.Permission == nil {
			return protocol.PermissionResponseRequest{SessionID: r.SessionID, PermissionID: r.ID, Decision: protocol.PermissionDeny}, err
		}
		return *a.Permission, nil
	}
	req.AskPermission = func(ctx context.Context, r protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		resp, err := req.AskPermissionResponse(ctx, r)
		return resp.Decision, err
	}
	if !p.Request.NoQuestions {
		req.AskQuestion = func(ctx context.Context, r protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			if r.ID == "" {
				r.ID = "qst-" + uuid.NewString()[:8]
			}
			a, err := w.ask(ctx, turn, entry{Kind: kindQuestion, extra: &entryExtra{Question: &r}})
			if err != nil || a.Question == nil {
				return protocol.QuestionAnswerRequest{}, err
			}
			return *a.Question, nil
		}
	}
	go func() {
		defer w.running.Done()
		defer cancel()
		if old != nil {
			// The provider settings changed; the session of the previous ones ends before a new one resumes the conversation.
			closeSession(old, w.opts.SessionID)
		}
		sink := &logSink{w: w, turnID: id}
		var res providers.TurnResult
		var err error
		if p.Compact {
			res, err = prov.(providers.Compactor).Compact(ctx, providers.CompactRequest{TurnRequest: req, Instructions: p.Instructions}, sink)
		} else {
			res, err = prov.RunTurn(ctx, req, sink)
		}
		w.finish(turn, res, err)
	}()
	return nil
}

func (w *worker) finish(turn *workerTurn, res providers.TurnResult, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	// A turn the ending worker stopped has no outcome of its own; the daemon sees the worker go.
	if turn.done || w.closing || w.turns[turn.id] != turn {
		return
	}
	turn.done = true
	w.turnEnded = time.Now().UTC()
	// The provider returned, so what is left waits for nobody.
	for range len(turn.steer) {
		res.Undelivered = append(res.Undelivered, <-turn.steer)
	}
	w.appendLocked(entry{Kind: kindDone, TurnID: turn.id, extra: &entryExtra{Result: &res, Err: errorToWire(err)}})
}

// steer hands a message to a running turn.
func (w *worker) steer(p steerParams) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	t := w.turns[p.TurnID]
	if t == nil || t.done || t.steer == nil {
		return errors.New("the turn takes no messages")
	}
	select {
	case t.steer <- p.Text:
		return nil
	default:
		return errors.New("the turn has too many messages waiting")
	}
}

// settle forgets a turn whose outcome the daemon stored.
func (w *worker) settle(id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	t := w.turns[id]
	if t == nil {
		return
	}
	if !t.done && t.cancel != nil {
		t.cancel()
	}
	delete(w.turns, id)
	w.order = slices.DeleteFunc(w.order, func(o string) bool { return o == id })
	if len(w.turns) == 0 && w.sessionScopedCount.Load() == 0 && w.askEntryCount == 0 {
		clear(w.log)
		w.log = w.log[:0]
		return
	}
	w.deleteLogLocked(func(e entry) bool { return e.TurnID == id })
}

// ask logs a prompt and waits for its answer, however many daemons come and go meanwhile.
func (w *worker) ask(ctx context.Context, turn *workerTurn, e entry) (answerParams, error) {
	if e.extra == nil {
		e.extra = &entryExtra{}
	}
	askID := "ask-" + uuid.NewString()
	e.extra.AskID = askID
	ch := make(chan answerParams, 1)
	w.mu.Lock()
	if w.turns[turn.id] == turn && !turn.done {
		e.TurnID = turn.id
	}
	w.asks[askID] = ch
	w.appendLocked(e)
	w.mu.Unlock()
	select {
	case a := <-ch:
		return a, a.Err.error()
	case <-ctx.Done():
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.dropAskLocked(askID)
	// The turn may be settled by now; then nobody shows the prompt any more.
	if e.TurnID == "" || w.turns[e.TurnID] != nil {
		w.appendLocked(entry{Kind: kindAskCancel, TurnID: e.TurnID, extra: &entryExtra{AskID: askID}})
	}
	return answerParams{}, ctx.Err()
}

func (w *worker) dropAskLocked(askID string) {
	delete(w.asks, askID)
	if w.askEntryCount > 0 {
		w.deleteLogLocked(func(e entry) bool {
			return e.askID() == askID && (e.Kind == kindPermission || e.Kind == kindQuestion)
		})
	}
}

func (w *worker) answer(p answerParams) {
	w.mu.Lock()
	ch := w.asks[p.AskID]
	turn := w.turns[p.AskID]
	w.dropAskLocked(p.AskID)
	w.mu.Unlock()
	switch {
	case ch != nil:
		ch <- p
	case turn != nil && turn.autonomous && !p.Accepted:
		// The turn started while no daemon was there to refuse it.
		w.settle(turn.id)
	}
}

// reporter receives the provider's agent-scoped events.
type reporter worker

func (r *reporter) OnBackgroundWork(items []providers.BackgroundWorkInput) {
	w := (*worker)(r)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.background = items
	w.appendLocked(entry{Kind: kindBackground, extra: &entryExtra{Background: items}})
}

func (r *reporter) OnSubagent(ev providers.SubagentEvent) {
	w := (*worker)(r)
	w.mu.Lock()
	defer w.mu.Unlock()
	if ev.Type == providers.SubagentUpsert && ev.Status != "" {
		if ev.Status.Finished() {
			delete(w.subagents, ev.ID)
		} else {
			w.subagents[ev.ID] = true
		}
	}
	w.appendLocked(entry{Kind: kindSubagent, extra: &entryExtra{Subagent: &ev}})
}

// StartAutonomousTurn opens a turn the harness started on its own. The connected daemon decides whether the agent can take it; without one the turn goes ahead and the next daemon receives it.
func (r *reporter) StartAutonomousTurn() (context.Context, providers.EventSink, func(providers.TurnResult, error), bool) {
	w := (*worker)(r)
	ctx, cancel := context.WithCancel(context.Background())
	turn := &workerTurn{id: "turn-" + uuid.NewString()[:8], autonomous: true, cancel: cancel}
	ch := make(chan answerParams, 1)
	w.mu.Lock()
	if w.closing {
		w.mu.Unlock()
		cancel()
		return nil, nil, nil, false
	}
	w.turns[turn.id] = turn
	w.order = append(w.order, turn.id)
	w.appendLocked(entry{Kind: kindBegin, TurnID: turn.id})
	connected, lost := w.conn != nil, w.lost
	if connected {
		w.asks[turn.id] = ch
	}
	w.mu.Unlock()
	if connected {
		select {
		case a := <-ch:
			if !a.Accepted {
				w.settle(turn.id)
				return nil, nil, nil, false
			}
		case <-lost:
			w.mu.Lock()
			delete(w.asks, turn.id)
			w.mu.Unlock()
			select {
			case a := <-ch:
				if !a.Accepted {
					w.settle(turn.id)
					return nil, nil, nil, false
				}
			default:
			}
		}
	}
	return ctx, &logSink{w: w, turnID: turn.id}, func(res providers.TurnResult, err error) {
		cancel()
		w.finish(turn, res, err)
	}, true
}

// logSink records a turn's output.
type logSink struct {
	w      *worker
	turnID string
}

func (s *logSink) add(e entry) {
	e.TurnID = s.turnID
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	// Output after the outcome was recorded, or of a turn the daemon refused, has no turn to belong to.
	if t := s.w.turns[s.turnID]; t != nil && !t.done {
		s.w.appendLocked(e)
	}
}

func (s *logSink) OnReasoningDelta(text string) { s.add(entry{Kind: kindReasoning, Text: text}) }
func (s *logSink) OnAssistantDelta(text string) { s.add(entry{Kind: kindAssistant, Text: text}) }
func (s *logSink) OnToolCallStart(callID, name string, detail *protocol.ToolCallDetail) {
	s.add(entry{Kind: kindToolStart, extra: &entryExtra{CallID: callID, Tool: name, Detail: detail}})
}
func (s *logSink) OnToolCallUpdate(callID string, status protocol.ToolCallStatus, detail *protocol.ToolCallDetail) {
	s.add(entry{Kind: kindToolEnd, extra: &entryExtra{CallID: callID, Status: status, Detail: detail}})
}
func (s *logSink) OnTodos(todos []protocol.TodoItem) {
	s.add(entry{Kind: kindTodos, extra: &entryExtra{Todos: todos}})
}
func (s *logSink) OnNotice(severity, text string) {
	s.add(entry{Kind: kindNotice, Text: text, extra: &entryExtra{Severity: severity}})
}
func (s *logSink) OnUsage(u protocol.SessionUsage) {
	s.add(entry{Kind: kindUsage, extra: &entryExtra{Usage: &u}})
}
func (s *logSink) OnUsageObserved(obs usage.Observation) {
	s.add(entry{Kind: kindObserved, extra: &entryExtra{Observed: &obs}})
}
func (s *logSink) OnCommands(cmds []protocol.SlashCommand) {
	s.add(entry{Kind: kindCommands, extra: &entryExtra{Commands: cmds}})
}
func (s *logSink) OnSessionInfo(info providers.SessionInfo) {
	s.add(entry{Kind: kindInfo, extra: &entryExtra{Info: &info}})
}
