//go:build !js

package agentworker

import (
	"context"
	"errors"
	"log"
	"net"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var errWorkerGone = errors.New("the agent's worker process ended unexpectedly")

var entryQueuePool = sync.Pool{
	New: func() any {
		s := make([]entry, 0, 512)
		return &s
	},
}

func getEntryQueue() []entry {
	return (*entryQueuePool.Get().(*[]entry))[:0]
}

func putEntryQueue(s []entry) {
	if cap(s) == 0 || cap(s) > 32768 {
		return
	}
	clear(s[:len(s)])
	s = s[:0]
	entryQueuePool.Put(&s)
}

func isShuttingDown(err error) bool {
	var rpc *stdiorpc.Error
	return errors.As(err, &rpc) && rpc.Code == codeShuttingDown
}

// client is the daemon's connection to one worker. Its run loop applies the worker's events in order.
type client struct {
	host      *Host
	sessionID string
	conn      *stdiorpc.Conn
	state     attachState
	// generation is the Host's when the worker started. A worker taken over from an earlier daemon counts as the first.
	generation int64

	mu   sync.Mutex
	cond *sync.Cond // signals new events, registrations and the end of the connection
	// queue holds the events received and not applied yet; qHead is the index of the next item to dequeue.
	queue     []entry
	qHead     int
	turns     map[string]*clientTurn
	discarded map[string]bool
	asks      map[string]context.CancelFunc
	// session holds the callbacks for what happens outside a turn: those of the latest turn, or of ResumeSession.
	session *providers.TurnRequest
	drained func()
	// commands keeps the slash commands the agent advertises; nil when nobody lists them.
	commands   providers.CommandsKeeper
	background int
	subagents  map[string]bool
	detached   bool
	over       bool
	// unclaimed are the turns of state nobody has taken up or discarded yet.
	unclaimed map[string]bool
	// activity is what the worker does, and idleSince when it became idle, as Status shows them.
	activity  activity
	idleSince time.Time
	startedAt time.Time
	gone      chan struct{}
}

type clientTurn struct {
	id   string
	req  providers.TurnRequest
	sink providers.EventSink
	// held is set once the worker has the turn; guarded by client.mu.
	held bool
	// ctx ends the turn's prompts with the turn.
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	result providers.TurnResult
	err    error
}

func newClient(h *Host, sessionID string, nc net.Conn) *client {
	c := &client{
		host: h, sessionID: sessionID,
		turns: make(map[string]*clientTurn), discarded: make(map[string]bool), asks: make(map[string]context.CancelFunc),
		subagents: make(map[string]bool), unclaimed: make(map[string]bool), gone: make(chan struct{}),
	}
	c.cond = sync.NewCond(&c.mu)
	c.conn = stdiorpc.New(nc, nc, stdiorpc.Options{Name: "agent worker", Handle: c.receive})
	return c
}

// begin starts applying events, once the attach state is known.
func (c *client) begin() {
	c.background = len(c.state.Background)
	for _, id := range c.state.Subagents {
		c.subagents[id] = true
	}
	for _, t := range c.state.Turns {
		c.unclaimed[t.ID] = true
	}
	c.activity, c.idleSince, c.startedAt = c.activityLocked(), c.state.IdleSince, processStart(c.state.PID)
	providers.SetHarnessProcesses(c.sessionID, c.state.Harness)
	go c.run()
	go func() {
		<-c.conn.Drained()
		if !c.isDetached() && c.host.opts.Link.Down() {
			// The worker goes on, and this daemon is about to end.
			c.host.Detach()
			c.detach()
			return
		}
		c.end()
	}()
}

func (c *client) receive(r *stdiorpc.Request) {
	if r.Method != methodEvents {
		_ = r.Reply(nil, stdiorpc.MethodNotFound("unknown method "+r.Method))
		return
	}
	batch, err := decode[entryBatch](r.Params)
	if err != nil {
		return
	}
	c.mu.Lock()
	if c.queue == nil {
		c.queue = getEntryQueue()
	}
	c.queue = append(c.queue, batch...)
	c.cond.Signal()
	c.mu.Unlock()
}

// end settles everything that depended on the connection.
func (c *client) end() {
	c.mu.Lock()
	if c.over {
		c.mu.Unlock()
		return
	}
	c.over = true
	detached := c.detached
	session := c.session
	background := c.background
	subagents := c.subagents
	drained := c.drained
	c.drained = nil
	c.cond.Broadcast()
	c.mu.Unlock()
	close(c.gone)
	c.host.forget(c)
	providers.SetHarnessProcesses(c.sessionID, nil)
	if detached {
		return
	}
	if session != nil && session.Background != nil {
		if background > 0 {
			session.Background.OnBackgroundWork(nil)
		}
		for id := range subagents {
			session.Background.OnSubagent(providers.SubagentEvent{Type: providers.SubagentUpsert, ID: id, Status: protocol.ProviderSubagentFailed})
		}
	}
	if drained != nil {
		drained()
	}
}

func (c *client) isGone() bool {
	select {
	case <-c.gone:
		return true
	default:
		return false
	}
}

func (c *client) isDetached() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.detached
}

// detach closes the connection and leaves the worker to its work.
func (c *client) detach() {
	c.mu.Lock()
	c.detached = true
	c.mu.Unlock()
	_ = c.conn.Close()
	c.end()
}

// busy reports whether the worker still has work that ending it would lose.
func (c *client) busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.turns) > 0 || len(c.queue)-c.qHead > 0 || c.background > 0 || len(c.subagents) > 0 || len(c.asks) > 0
}

// exit ends the worker and its session.
func (c *client) exit() {
	_ = c.call(context.Background(), methodExit, struct{}{})
	select {
	case <-c.gone:
	case <-time.After(exitTimeout):
		_ = c.conn.Close()
		c.end()
	}
}

func (c *client) call(ctx context.Context, method string, params any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	_, err := c.conn.Call(ctx, method, params)
	if err == nil {
		return nil
	}
	var rpc *stdiorpc.Error
	if errors.As(err, &rpc) {
		if rpc.Code == codeShuttingDown {
			return err
		}
		return errors.New(rpc.Message)
	}
	return err
}

// tell sends a request whose outcome only matters to the worker, without waiting for it.
func (c *client) tell(method string, params any) {
	go func() { _ = c.call(context.Background(), method, params) }()
}

func (c *client) keepCommands(k providers.CommandsKeeper) {
	c.mu.Lock()
	c.commands = k
	c.mu.Unlock()
}

// register adds a turn; its request also receives what happens outside a turn from now on.
func (c *client) register(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) *clientTurn {
	t := newClientTurn(ctx, req, sink)
	c.mu.Lock()
	c.turns[t.id] = t
	delete(c.unclaimed, t.id)
	c.session = &t.req
	c.cond.Broadcast()
	c.mu.Unlock()
	c.noteActivity()
	return t
}

// registerResumed registers a turn that went on while no daemon ran. What happened outside the turn, and the end of the replay, wait for resume: applied before it, the end of the replay would pass unheard and the agent would hold its prompts for good.
func (c *client) registerResumed(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) *clientTurn {
	t := newClientTurn(ctx, req, sink)
	c.mu.Lock()
	c.turns[t.id] = t
	delete(c.unclaimed, t.id)
	c.cond.Broadcast()
	c.mu.Unlock()
	c.noteActivity()
	return t
}

func newClientTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) *clientTurn {
	t := &clientTurn{id: req.TurnID, req: req, sink: sink, done: make(chan struct{})}
	t.ctx, t.cancel = context.WithCancel(ctx)
	return t
}

// hold marks a turn the worker has: it goes on when the daemon ends.
func (c *client) hold(t *clientTurn) {
	c.mu.Lock()
	t.held = true
	c.mu.Unlock()
	c.host.mu.Lock()
	fn := c.host.onHeld
	c.host.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (c *client) holds(turnID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.turns[turnID]
	return t != nil && t.held && !c.over
}

func (c *client) unregister(t *clientTurn) {
	t.cancel()
	c.mu.Lock()
	delete(c.turns, t.id)
	c.mu.Unlock()
	c.noteActivity()
}

// wait blocks until the turn's outcome was delivered. Canceling ctx asks the worker to stop the turn, which then reports its cancellation.
func (c *client) wait(ctx context.Context, t *clientTurn) (providers.TurnResult, error) {
	var unsent []string
	steered := make(chan struct{})
	go func() {
		defer close(steered)
		if t.req.SteerCh != nil {
			unsent = c.steer(t)
		}
	}()
	// undelivered are the messages that never got to the worker; the steering ends with the turn or the worker.
	undelivered := func() []string {
		<-steered
		return unsent
	}
	stop := ctx.Done()
	for {
		select {
		case <-t.done:
		case <-stop:
			stop = nil
			c.tell(methodCancel, turnParams{TurnID: t.id})
			continue
		case <-c.gone:
			select {
			case <-t.done:
			default:
				c.unregister(t)
				switch {
				case c.isDetached():
					return providers.TurnResult{Undelivered: undelivered()}, providers.ErrTurnDetached
				case ctx.Err() != nil:
					return providers.TurnResult{Undelivered: undelivered()}, ctx.Err()
				}
				return providers.TurnResult{Undelivered: undelivered()}, errWorkerGone
			}
		}
		c.unregister(t)
		t.result.Undelivered = append(t.result.Undelivered, undelivered()...)
		return t.result, t.err
	}
}

// steer passes the messages the user sends into the running turn to the worker until either ends, and returns those the worker did not take.
func (c *client) steer(t *clientTurn) (unsent []string) {
	for {
		select {
		case text, ok := <-t.req.SteerCh:
			if !ok {
				return unsent
			}
			if err := c.call(context.Background(), methodSteer, steerParams{TurnID: t.id, Text: text}); err != nil {
				log.Printf("session %s: steer turn %s: %v", c.sessionID, t.id, err)
				unsent = append(unsent, text)
			}
		case <-t.done:
			return unsent
		case <-c.gone:
			return unsent
		}
	}
}

func (c *client) discard(turnID string) {
	c.mu.Lock()
	c.discarded[turnID] = true
	delete(c.unclaimed, turnID)
	c.cond.Broadcast()
	c.mu.Unlock()
	c.noteActivity()
	c.tell(methodSettle, turnParams{TurnID: turnID})
}

func (c *client) resume(req providers.TurnRequest, drained func()) {
	c.mu.Lock()
	c.session = &req
	c.drained = drained
	background := c.state.Background
	over := c.over
	if over {
		c.drained = nil
	}
	c.cond.Broadcast()
	c.mu.Unlock()
	if len(background) > 0 && !over {
		req.Background.OnBackgroundWork(background)
	}
	if over {
		drained()
	}
}

// isOutputEntry reports whether e only forwards turn output to turn.sink without changing client state or sending an ack.
func isOutputEntry(e *entry) bool {
	switch e.Kind {
	case kindReasoning, kindAssistant, kindToolStart, kindToolEnd, kindTodos, kindNotice, kindUsage, kindObserved, kindInfo:
		return true
	}
	return false
}

// run applies the worker's events in order.
func (c *client) run() {
	work := getEntryQueue()
	defer func() {
		putEntryQueue(work)
	}()
	var smallBatch [64]entry
	for {
		c.mu.Lock()
		if c.queue == nil && !c.over {
			c.queue = getEntryQueue()
		}
		for {
			if c.over {
				q := c.queue
				c.queue = nil
				c.qHead = 0
				c.mu.Unlock()
				putEntryQueue(q)
				return
			}
			if c.qHead < len(c.queue) && c.readyLocked(&c.queue[c.qHead]) {
				break
			}
			c.cond.Wait()
		}
		first := &c.queue[c.qHead]
		turnID := first.TurnID
		turn := c.turns[turnID]
		skip := turnID != "" && c.discarded[turnID]
		session := c.session
		pureOutput := isOutputEntry(first)
		var batch []entry
		usedWork := false
		if pureOutput {
			// Find the maximal contiguous run of pure-output entries for the same turn.
			end := c.qHead + 1
			for end < len(c.queue) {
				cur := &c.queue[end]
				if cur.TurnID != turnID || !isOutputEntry(cur) {
					break
				}
				end++
			}
			count := end - c.qHead
			if count <= len(smallBatch) {
				// Copy small bursts into stack buffer so c.queue keeps its allocated capacity.
				copy(smallBatch[:count], c.queue[c.qHead:end])
				clear(c.queue[c.qHead:end])
				c.qHead = end
				if c.qHead == len(c.queue) {
					c.queue = c.queue[:0]
					c.qHead = 0
				} else if c.qHead >= 256 && c.qHead*2 >= len(c.queue) {
					kept := copy(c.queue, c.queue[c.qHead:])
					clear(c.queue[kept:])
					c.queue = c.queue[:kept]
					c.qHead = 0
				}
				batch = smallBatch[:count]
			} else if c.qHead == 0 && end == len(c.queue) {
				// Zero-copy swap for large bursts: ping-pong reusable buffers.
				work, c.queue = c.queue, work[:0]
				batch = work
				usedWork = true
			} else {
				work = append(work[:0], c.queue[c.qHead:end]...)
				clear(c.queue[c.qHead:end])
				c.qHead = end
				if c.qHead == len(c.queue) {
					c.queue = c.queue[:0]
					c.qHead = 0
				} else if c.qHead >= 256 && c.qHead*2 >= len(c.queue) {
					kept := copy(c.queue, c.queue[c.qHead:])
					clear(c.queue[kept:])
					c.queue = c.queue[:kept]
					c.qHead = 0
				}
				batch = work
				usedWork = true
			}
		} else {
			smallBatch[0] = *first
			*first = entry{}
			c.qHead++
			if c.qHead == len(c.queue) {
				c.queue = c.queue[:0]
				c.qHead = 0
			} else if c.qHead >= 256 && c.qHead*2 >= len(c.queue) {
				kept := copy(c.queue, c.queue[c.qHead:])
				clear(c.queue[kept:])
				c.queue = c.queue[:kept]
				c.qHead = 0
			}
			batch = smallBatch[:1]
		}
		c.mu.Unlock()

		if skip {
			clear(batch)
			if usedWork {
				if cap(work) > 32768 {
					work = getEntryQueue()
				} else {
					work = work[:0]
				}
			}
			continue
		}
		if !pureOutput {
			c.apply(&batch[0], turn, session)
			batch[0] = entry{}
			continue
		}
		sink := turn.sink
		for i := range batch {
			applyOutput(sink, &batch[i])
			batch[i] = entry{}
		}
		if usedWork {
			if cap(work) > 32768 {
				work = getEntryQueue()
			} else {
				work = work[:0]
			}
		}
	}
}

// readyLocked reports whether the receiver of e is known: after a restart the session manager takes sessions and turns up one by one. Caller holds c.mu.
func (c *client) readyLocked(e *entry) bool {
	if e.TurnID == "" || e.Kind == kindBegin {
		return c.session != nil || c.discarded[e.TurnID]
	}
	return c.turns[e.TurnID] != nil || c.discarded[e.TurnID]
}

func (c *client) apply(e *entry, turn *clientTurn, session *providers.TurnRequest) {
	switch e.Kind {
	case kindBackground:
		bg := e.background()
		c.mu.Lock()
		c.background = len(bg)
		c.mu.Unlock()
		c.noteActivity()
		if session.Background != nil {
			session.Background.OnBackgroundWork(bg)
		}
	case kindSubagent:
		if ev := e.subagent(); ev != nil {
			if ev.Type == providers.SubagentUpsert && ev.Status != "" {
				c.mu.Lock()
				if ev.Status.Finished() {
					delete(c.subagents, ev.ID)
				} else {
					c.subagents[ev.ID] = true
				}
				c.mu.Unlock()
				c.noteActivity()
			}
			if session.Background != nil {
				session.Background.OnSubagent(*ev)
			}
		}
	case kindHarness:
		providers.SetHarnessProcesses(c.sessionID, e.harness())
	case kindReplayed:
		c.mu.Lock()
		drained := c.drained
		c.drained = nil
		c.mu.Unlock()
		if drained != nil {
			drained()
		}
	case kindBegin:
		c.beginAutonomous(e.TurnID, session)
	case kindPermission, kindQuestion:
		req := session
		ctx := context.Background()
		if turn != nil {
			req, ctx = &turn.req, turn.ctx
		}
		c.ask(ctx, req, *e)
	case kindAskCancel:
		c.mu.Lock()
		cancel := c.asks[e.askID()]
		c.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	case kindCommands:
		c.mu.Lock()
		keeper := c.commands
		c.mu.Unlock()
		if keeper != nil {
			keeper.SetCommands(e.commands())
		}
	case kindDone:
		if res := e.result(); res != nil {
			turn.result = *res
		}
		turn.err = e.wireErr().error()
		turnID := e.TurnID
		// Sent in order and not beside other requests: a turn that is tried again starts under the same ID right after, and a late message would stop that one.
		turn.result.Settle = func() { _ = c.conn.Notify(methodSettle, turnParams{TurnID: turnID}) }
		turn.cancel()
		close(turn.done)
	default:
		applyOutput(turn.sink, e)
	}
	if e.sessionScoped() {
		_ = c.conn.Notify(methodAck, ackParams{Seq: e.Seq})
	}
}

func applyOutput(sink providers.EventSink, e *entry) {
	switch e.Kind {
	case kindReasoning:
		sink.OnReasoningDelta(e.Text)
	case kindAssistant:
		sink.OnAssistantDelta(e.Text)
	case kindToolStart:
		sink.OnToolCallStart(e.callID(), e.tool(), e.detail())
	case kindToolEnd:
		sink.OnToolCallUpdate(e.callID(), e.status(), e.detail())
	case kindTodos:
		sink.OnTodos(e.todos())
	case kindNotice:
		sink.OnNotice(e.severity(), e.Text)
	case kindUsage:
		sink.OnUsage(*e.usageVal())
	case kindObserved:
		if s, ok := sink.(providers.UsageObserverSink); ok {
			s.OnUsageObserved(*e.observed())
		}
	case kindInfo:
		if s, ok := sink.(providers.SessionInfoSink); ok {
			s.OnSessionInfo(*e.info())
		}
	}
}

// beginAutonomous hands a turn the harness started on its own to the session manager and tells the worker whether the agent took it.
func (c *client) beginAutonomous(turnID string, session *providers.TurnRequest) {
	starter, ok := session.Background.(providers.AutonomousTurnResumer)
	if ok {
		var ctx context.Context
		var sink providers.EventSink
		var done func(providers.TurnResult, error)
		if ctx, sink, done, ok = starter.ResumeAutonomousTurn(turnID); ok {
			req := *session
			req.TurnID, req.SteerCh = turnID, nil
			turn := c.register(ctx, req, sink)
			c.hold(turn)
			go func() {
				res, err := c.wait(ctx, turn)
				if errors.Is(err, providers.ErrTurnDetached) {
					return
				}
				done(res, err)
				res.Settled()
			}()
		}
	}
	if !ok {
		c.mu.Lock()
		c.discarded[turnID] = true
		delete(c.unclaimed, turnID)
		c.mu.Unlock()
		c.noteActivity()
	}
	c.tell(methodAnswer, answerParams{AskID: turnID, Accepted: ok})
}

// ask shows a prompt to the user and sends the answer to the worker. A prompt nobody answered before the daemon closed stays with the worker, which shows it to the next one.
func (c *client) ask(ctx context.Context, req *providers.TurnRequest, e entry) {
	askID := e.askID()
	ctx, cancel := context.WithCancel(ctx)
	c.mu.Lock()
	c.asks[askID] = cancel
	c.mu.Unlock()
	go func() {
		defer func() {
			cancel()
			c.mu.Lock()
			delete(c.asks, askID)
			c.mu.Unlock()
		}()
		go func() {
			select {
			case <-c.gone:
				cancel()
			case <-ctx.Done():
			}
		}()
		a := answerParams{AskID: askID}
		var err error
		if e.Kind == kindPermission {
			var resp protocol.PermissionResponseRequest
			resp, err = req.AskPermissionDetailed(ctx, *e.permission())
			a.Permission = &resp
		} else if req.AskQuestion == nil {
			err = errors.New("nobody can answer questions of this agent")
		} else {
			var resp protocol.QuestionAnswerRequest
			resp, err = req.AskQuestion(ctx, *e.question())
			a.Question = &resp
		}
		if ctx.Err() != nil {
			// Canceled by the worker, the end of the turn or the daemon closing; the worker does not wait for this answer.
			return
		}
		a.Err = errorToWire(err)
		_ = c.call(context.Background(), methodAnswer, a)
	}()
}
