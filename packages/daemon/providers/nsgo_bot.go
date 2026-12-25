//go:build !js

package providers

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	agio "github.com/nsgo-dev/nsgo-agio"
	"github.com/nsgo-dev/nsgo-agio/agent"
	"github.com/nsgo-dev/nsgo-agio/transcript"
	"github.com/nsgo-dev/nsgo-agio/wire"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// nsgoBotListTimeout bounds how long a bot that does not answer holds up the list of sessions.
	nsgoBotListTimeout = 3 * time.Second
	// nsgoBotStopTimeout bounds how long a canceled turn waits for the bot to be told.
	nsgoBotStopTimeout = 5 * time.Second
	// nsgoBotDroppedAfter is how long an idle bot must be without a message before it counts as dropped. It covers the moments in which the bot is about to take the message up.
	nsgoBotDroppedAfter = 500 * time.Millisecond
	// The wait between attempts to reconnect doubles from the first to the second.
	nsgoBotMinRetry = 250 * time.Millisecond
	nsgoBotMaxRetry = 5 * time.Second
	// nsgoBotReconnectFor is how long a turn tries to reach the bot again after the connection was lost.
	nsgoBotReconnectFor = 2 * time.Minute
)

// nsgoBotLostAfter is how long the connection is gone before the user hears of it. Most losses are over sooner and cost nothing.
var nsgoBotLostAfter = 3 * time.Second

var (
	errNSGoBotOwnConversation = errors.New("NSGo Bot has one conversation, which belongs to the user, so Kaji sends it nothing on its own")
	errNSGoBotNoModel         = errors.New("NSGo Bot has no model yet: set one in its own client")
	errNSGoBotFiles           = errors.New("NSGo Bot works on its own computer and takes no files: send the text without them")
	errNSGoBotStopped         = errors.New("NSGo Bot was stopped before it finished")
	errNSGoBotDropped         = errors.New("NSGo Bot was stopped before it took the message up: send it again")
	errNSGoBotRestarted       = errors.New("NSGo Bot was restarted while it worked on this message")
)

// NSGoBotProvider chats with an NSGo Bot: a personal bot with a computer of its own. The bot has one continuous conversation, so every Kaji session of one bot takes part in the same one, and each shows the turns it asked for itself.
type NSGoBotProvider struct {
	conf protocol.ProviderUserConf
}

// NewNSGoBotProvider returns the bot conf describes.
func NewNSGoBotProvider(conf protocol.ProviderUserConf) *NSGoBotProvider {
	return &NSGoBotProvider{conf: conf}
}

func (p *NSGoBotProvider) ID() string { return protocol.NSGoBotProviderID }

func (p *NSGoBotProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsSessionListing:     true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
	}
}

// SupportsSteering reports that a running turn takes further messages.
func (p *NSGoBotProvider) SupportsSteering() bool { return true }

func (p *NSGoBotProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	s := protocol.ProviderSnapshotEntry{
		Provider:      p.ID(),
		Label:         "NSGo Bot",
		Description:   "Your own bot, which works on a computer of its own",
		Source:        "custom",
		Status:        protocol.ProviderStatusReady,
		Enabled:       true,
		FetchedAt:     nowISO(),
		DefaultModeID: "full-access",
		// The bot never asks: it has full use of its own computer and none of this one.
		Modes: []protocol.SessionMode{{ID: "full-access", Label: "Full access", Description: "The bot has full use of its own computer and does not ask"}},
	}
	switch _, err := newNSGoBotEndpoint(p.conf.Env, p.conf.Options); {
	case errors.Is(err, errNSGoBotNotConfigured):
		s.Status = protocol.ProviderStatusUnavailable
	case err != nil:
		s.Status, s.Error = protocol.ProviderStatusError, err.Error()
	}
	return s
}

// FetchCatalog reports the one model the bot is set to, which only its own client changes.
func (p *NSGoBotProvider) FetchCatalog(ctx context.Context, launch LaunchOverride) (ProviderCatalog, error) {
	link, err := p.connect(ctx, launch.Env, p.conf.Options)
	if err != nil {
		return ProviderCatalog{}, err
	}
	defer link.Close()
	m, ok := link.model()
	if !ok {
		return ProviderCatalog{}, errNSGoBotNoModel
	}
	return ProviderCatalog{ModelsComplete: true, Models: []protocol.AgentModelDefinition{{Provider: p.ID(), ID: m.ID, Label: m.Name, IsDefault: true, IsSelectable: true, ContextWindowMaxTokens: int(m.ContextWindow)}}}, nil
}

// CheckConnection reaches the bot without sending it a message, which would stay in the user's conversation.
func (p *NSGoBotProvider) CheckConnection(ctx context.Context) error {
	_, err := p.FetchCatalog(ctx, LaunchOverride{Env: p.conf.Env})
	return err
}

func (p *NSGoBotProvider) connect(ctx context.Context, env map[string]string, options map[string]any) (*nsgoBotLink, error) {
	e, err := newNSGoBotEndpoint(env, options)
	if err != nil {
		return nil, err
	}
	return e.connect(ctx)
}

// ListSessions lists the bot's one conversation, whatever cwd is: the bot does not work in the user's directories.
func (p *NSGoBotProvider) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	ctx, cancel := context.WithTimeout(ctx, nsgoBotListTimeout)
	defer cancel()
	link, err := p.connect(ctx, p.conf.Env, p.conf.Options)
	if errors.Is(err, errNSGoBotNotConfigured) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer link.Close()
	conv := link.conversation()
	if len(conv.Turns) == 0 {
		return nil, nil
	}
	last := conv.Turns[len(conv.Turns)-1]
	updated := conv.Updated
	if updated.IsZero() {
		updated = last.Started
	}
	return []protocol.ProviderSessionSummary{{Provider: p.ID(), ProviderSessionID: nsgoBotConversation, Cwd: cwd, Title: agent.FirstLine(last.Prompt), MessageCount: len(conv.Turns), UpdatedAt: updated}}, nil
}

// ReadSessionHistory returns the settled turns the bot still hands out, which are its latest ones.
func (p *NSGoBotProvider) ReadSessionHistory(ctx context.Context, providerSessionID, _ string) ([]protocol.TimelineItem, error) {
	if providerSessionID != nsgoBotConversation {
		return nil, nil
	}
	link, err := p.connect(ctx, p.conf.Env, p.conf.Options)
	if err != nil {
		return nil, err
	}
	defer link.Close()
	var items []protocol.TimelineItem
	for _, turn := range link.conversation().Turns {
		if turn.Status == transcript.Running {
			continue
		}
		if turn.Prompt != "" {
			items = append(items, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: turn.Prompt})
		}
		for _, s := range turn.Segments {
			switch {
			case s.Kind == transcript.Tool:
				items = append(items, protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: nsgoBotCallID(turn, s), ToolName: kajiToolName(s.Tool), ToolStatus: nsgoBotToolStatus(s.Status), Detail: nsgoBotToolDetail(s)})
			case strings.TrimSpace(s.Text) == "":
			case s.Kind == transcript.Thinking:
				items = append(items, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: s.Text})
			case s.Kind == transcript.Text:
				items = append(items, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: s.Text})
			}
		}
		if turn.Err != "" {
			items = append(items, protocol.TimelineItem{Type: protocol.TimelineError, Text: turn.Err})
		}
	}
	return items, nil
}

func (p *NSGoBotProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	// Only a turn of a session has a reporter; Kaji's own requests, such as for a title, have none.
	if req.Background == nil {
		return TurnResult{}, errNSGoBotOwnConversation
	}
	e, err := newNSGoBotEndpoint(req.Launch.Env, req.Options)
	if err != nil {
		return TurnResult{}, err
	}
	for _, a := range req.Attachments {
		if !protocol.IsForgeAttachment(a) && !protocol.IsContextAttachment(a) && a.Type != protocol.AttachmentPRContext {
			return TurnResult{}, errNSGoBotFiles
		}
	}
	link, err := e.connect(ctx)
	if err != nil {
		return TurnResult{}, err
	}
	t := &nsgoBotTurn{endpoint: e, sink: sink, link: link, others: make(map[string]bool), shown: make(map[string]transcript.Segment)}
	err = t.run(ctx, appendAttachmentsToPrompt(req.Prompt, req.Attachments), req.SteerCh)
	model, _ := t.link.model()
	t.link.Close()
	t.cancelTools()
	return TurnResult{
		Persistence: &protocol.SessionPersistenceHandle{Provider: p.ID(), ProviderSessionID: nsgoBotConversation},
		Usage:       &t.usage,
		LastText:    t.lastText,
		Model:       model.Name,
		Undelivered: t.undelivered,
	}, err
}

// nsgoBotTurn follows the messages of one Kaji turn through the bot's conversation, in which each becomes a turn of its own.
type nsgoBotTurn struct {
	endpoint nsgoBotEndpoint
	sink     EventSink
	link     *nsgoBotLink

	// waiting are the messages sent that no turn shows yet, oldest first.
	waiting []string
	// undelivered are the messages sent during the turn that the bot did not take.
	undelivered []string
	// own are the turns the messages became, oldest first, and others the ones that are not this Kaji turn's.
	own    []string
	others map[string]bool
	// latest is the last turn of the conversation seen.
	latest string
	// shown is what the sink has of each segment.
	shown    map[string]transcript.Segment
	usage    protocol.SessionUsage
	lastText string
}

func (t *nsgoBotTurn) run(ctx context.Context, prompt string, steer <-chan string) error {
	t.observe(t.link.conversation())
	if err := t.send(prompt); err != nil {
		return err
	}
	var dropped <-chan time.Time
	for {
		conv := t.link.conversation()
		if done, err := t.observe(conv); done {
			return err
		}
		if !t.idleWithout(conv) {
			dropped = nil
		} else if dropped == nil {
			dropped = time.After(nsgoBotDroppedAfter)
		}
		select {
		case <-t.link.Done():
			if err := t.reconnect(ctx); err != nil {
				if ctx.Err() != nil {
					t.stop()
				}
				return err
			}
		case <-t.link.changed:
		case <-dropped:
			lost := t.waiting
			t.waiting = nil
			if len(t.own) == 0 {
				return errNSGoBotDropped
			}
			t.undelivered = append(t.undelivered, lost...)
			t.sink.OnNotice("warning", "NSGo Bot finished without taking up this message: "+strings.Join(lost, "\n\n"))
		case text, ok := <-steer:
			if !ok {
				steer = nil
				continue
			}
			if text = strings.TrimSpace(text); text == "" {
				continue
			}
			if err := t.send(text); err != nil {
				t.sink.OnNotice("warning", err.Error())
				t.undelivered = append(t.undelivered, text)
			}
		case <-ctx.Done():
			// The bot drops the messages that wait for a run when it is stopped. The first is the prompt itself until a turn shows it.
			if len(t.own) == 0 {
				t.waiting = t.waiting[1:]
			}
			t.undelivered = append(t.undelivered, t.waiting...)
			t.stop()
			return ctx.Err()
		}
	}
}

// send sends text. When the connection ends before the answer, the next one tells what became of the message.
func (t *nsgoBotTurn) send(text string) error {
	text = strings.TrimSpace(text)
	err := t.link.Send(nsgoBotConversation, agio.Message{Text: text})
	var refused *wire.RemoteError
	if errors.As(err, &refused) {
		return fmt.Errorf("NSGo Bot did not take the message: %w", err)
	}
	t.waiting = append(t.waiting, text)
	return nil
}

// observe reports the news of the messages' turns to the sink. done says that all of them have ended, and err how the last one did.
func (t *nsgoBotTurn) observe(conv *agio.Conversation) (done bool, err error) {
	if conv == nil {
		return false, nil
	}
	var last *transcript.Turn
	usage := protocol.SessionUsage{ContextWindowUsed: int(conv.ContextTokens), ContextWindowMaxTokens: int(conv.ContextWindow)}
	running := false
	for _, turn := range conv.Turns {
		t.latest = turn.ID
		if t.others[turn.ID] {
			continue
		}
		if !slices.Contains(t.own, turn.ID) {
			i := slices.Index(t.waiting, strings.TrimSpace(turn.Prompt))
			if i < 0 {
				t.others[turn.ID] = true
				continue
			}
			t.waiting = slices.Delete(t.waiting, i, i+1)
			t.own = append(t.own, turn.ID)
		}
		for _, s := range turn.Segments {
			t.show(turn, s)
		}
		usage.InputTokens += int(turn.Input)
		usage.OutputTokens += int(turn.Output)
		running = running || turn.Status == transcript.Running
		last = turn
	}
	if last == nil {
		return false, nil
	}
	if usage != t.usage {
		t.usage = usage
		t.sink.OnUsage(usage)
	}
	if running || len(t.waiting) > 0 {
		return false, nil
	}
	switch last.Status {
	case transcript.Failed:
		if last.Err == "" {
			return true, errors.New("NSGo Bot failed without saying why")
		}
		return true, errors.New(last.Err)
	case transcript.Cancelled:
		return true, errNSGoBotStopped
	}
	return true, nil
}

// show gives the sink what is new in a segment.
func (t *nsgoBotTurn) show(turn *transcript.Turn, s *transcript.Segment) {
	id := nsgoBotCallID(turn, s)
	old, known := t.shown[id]
	if known && old == *s {
		return
	}
	t.shown[id] = *s
	if s.Kind == transcript.Tool {
		if !known {
			t.sink.OnToolCallStart(id, kajiToolName(s.Tool), nsgoBotToolDetail(s))
		}
		if s.Status != transcript.Running || s.Text != old.Text {
			t.sink.OnToolCallUpdate(id, nsgoBotToolStatus(s.Status), nsgoBotToolDetail(s))
		}
		return
	}
	// The complete text at the end can differ from what was streamed; what the sink has cannot be taken back then.
	more, grown := strings.CutPrefix(s.Text, old.Text)
	switch {
	case s.Kind == transcript.Thinking && grown && more != "":
		t.sink.OnReasoningDelta(more)
	case s.Kind == transcript.Text:
		if strings.TrimSpace(s.Text) != "" {
			t.lastText = s.Text
		}
		if grown && more != "" {
			t.sink.OnAssistantDelta(more)
		}
	}
}

// cancelTools marks the commands this Kaji turn will hear no more of, as when it was stopped or lost the bot.
func (t *nsgoBotTurn) cancelTools() {
	for _, id := range slices.Sorted(maps.Keys(t.shown)) {
		if s := t.shown[id]; s.Kind == transcript.Tool && s.Status == transcript.Running {
			t.sink.OnToolCallUpdate(id, protocol.ToolCallCanceled, nsgoBotToolDetail(&s))
		}
	}
}

// idleWithout reports whether a message waits although nothing at the bot is about to take it up. The bot drops the messages waiting for a run when somebody stops it, and tells nobody.
func (t *nsgoBotTurn) idleWithout(conv *agio.Conversation) bool {
	return len(t.waiting) > 0 && conv != nil && !conv.Running && !conv.Starting && !conv.Loading &&
		!slices.ContainsFunc(conv.Queued, func(q agio.QueuedMessage) bool { return slices.Contains(t.waiting, strings.TrimSpace(q.Text)) })
}

// reconnect opens the stream again. The bot works on without it.
func (t *nsgoBotTurn) reconnect(ctx context.Context) error {
	type result struct {
		link *nsgoBotLink
		err  error
	}
	reached := make(chan result, 1)
	go func() {
		link, err := t.endpoint.connectAgain(ctx)
		reached <- result{link, err}
	}()
	lost, told := time.After(nsgoBotLostAfter), false
	for {
		select {
		case <-lost:
			t.sink.OnNotice("warning", "The connection to NSGo Bot was lost. The bot goes on working while Kaji reconnects.")
			told = true
		case r := <-reached:
			if r.err != nil {
				return r.err
			}
			t.link.Close()
			t.link = r.link
			if t.restarted(r.link.conversation()) {
				return errNSGoBotRestarted
			}
			if told {
				t.sink.OnNotice("info", "NSGo Bot is connected again.")
			}
			return nil
		}
	}
}

// restarted reports whether the bot forgot the latest turn seen before. A restart reads the conversation anew, which gives the turns since the last one new IDs and leaves the older ones theirs.
func (t *nsgoBotTurn) restarted(conv *agio.Conversation) bool {
	return t.latest != "" && !slices.ContainsFunc(conv.Turns, func(turn *transcript.Turn) bool { return turn.ID == t.latest })
}

// stop ends what the bot does for this turn, also when the connection is lost at the moment.
func (t *nsgoBotTurn) stop() {
	ctx, cancel := context.WithTimeout(context.Background(), nsgoBotStopTimeout)
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- t.tellToStop(ctx) }()
	var err error
	select {
	case err = <-stopped:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		t.sink.OnNotice("warning", "NSGo Bot could not be told to stop, so it may go on working.")
	}
}

func (t *nsgoBotTurn) tellToStop(ctx context.Context) error {
	link := t.link
	select {
	case <-link.Done():
		again, err := t.endpoint.connect(ctx)
		if err != nil {
			return err
		}
		defer again.Close()
		link = again
	default:
	}
	conv := link.conversation()
	waiting := slices.Clone(t.waiting)
	for _, q := range conv.Queued {
		if i := slices.Index(waiting, strings.TrimSpace(q.Text)); i >= 0 {
			if err := link.CancelQueued(nsgoBotConversation, q.ID); err != nil {
				return err
			}
			waiting = slices.Delete(waiting, i, i+1)
		}
	}
	working := slices.ContainsFunc(conv.Turns, func(turn *transcript.Turn) bool {
		return turn.Status == transcript.Running && !t.others[turn.ID]
	})
	if !working && len(waiting) == 0 {
		return nil
	}
	return link.Stop(nsgoBotConversation)
}

// nsgoBotCallID identifies a segment across the turns of a Kaji turn.
func nsgoBotCallID(turn *transcript.Turn, s *transcript.Segment) string { return turn.ID + "/" + s.ID }

func nsgoBotToolDetail(s *transcript.Segment) *protocol.ToolCallDetail {
	detail := normalizeToolDetail(s.Tool, nil)
	detail.Description, detail.Output = s.Preview, s.Text
	return detail
}

func nsgoBotToolStatus(s transcript.Status) protocol.ToolCallStatus {
	switch s {
	case transcript.Running:
		return protocol.ToolCallRunning
	case transcript.Failed:
		return protocol.ToolCallFailed
	case transcript.Cancelled:
		return protocol.ToolCallCanceled
	}
	return protocol.ToolCallCompleted
}
