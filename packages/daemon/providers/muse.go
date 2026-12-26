//go:build !js

package providers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/msp"
	"github.com/yldm-ai/kaji/packages/daemon/usage"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// museModes are Muse's approval modes, which Kaji passes through as agent modes. Ported from Paseo plugins/muse-provider/server/catalog.ts.
var museModes = []protocol.SessionMode{
	{ID: "onRequest", Label: "Default", Description: "Ask when Muse's rules request approval", Icon: "ShieldCheck", ColorTier: "safe"},
	{ID: "promptUnmatched", Label: "Ask", Description: "Ask for every tool no rule allows", Icon: "ShieldAlert", ColorTier: "moderate"},
	{ID: "denyUnmatched", Label: "Strict", Description: "Deny every tool no rule allows", Icon: "ShieldCheck", ColorTier: "safe"},
	{ID: "allowAll", Label: "Full access", Description: "Approve tool requests without asking", Icon: "ShieldOff", ColorTier: "dangerous"},
}

// museApprovalMode maps a Kaji or Muse mode id to a Muse approval mode.
func museApprovalMode(mode string) string {
	switch mode {
	case "onRequest", "promptUnmatched", "denyUnmatched", "allowAll":
		return mode
	case "full-access":
		return "allowAll"
	case "plan":
		return "denyUnmatched"
	}
	return "onRequest"
}

// museServeArgs are the `muse serve` flags Paseo's default provider options produce: the sandbox off with proxy-only networking, and the workspace trusted.
var museServeArgs = []string{"--sandbox-network", "proxy-only", "--disable-sandbox", "--trust-workspace"}

// MuseProvider runs Muse Code over its native Muse Session Protocol (`muse serve`), one host per turn, resuming the Muse session between turns.
type MuseProvider struct {
	conf protocol.ProviderUserConf

	catMu      sync.Mutex
	catModels  []protocol.AgentModelDefinition
	catAt      time.Time
	catLoading bool
}

// NewMuseProvider returns the Muse Code provider.
func NewMuseProvider(conf protocol.ProviderUserConf) *MuseProvider {
	return &MuseProvider{conf: conf}
}

func (p *MuseProvider) ID() string { return "muse" }

func (p *MuseProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{
		SupportsStreaming:          true,
		SupportsSessionPersistence: true,
		SupportsSessionListing:     true,
		SupportsDynamicModes:       true,
		SupportsMcpServers:         true,
		SupportsReasoningStream:    true,
		SupportsToolInvocations:    true,
		SupportsCompaction:         true,
	}
}

// KeepsSessionCost implements SessionCostKeeper: Muse reports the cumulative cost of the session.
func (p *MuseProvider) KeepsSessionCost() bool { return true }

func museEffortOptions(variants []string, def string) []protocol.AgentSelectOption {
	if len(variants) == 0 {
		variants = msp.Efforts
	}
	out := make([]protocol.AgentSelectOption, 0, len(variants))
	for _, v := range variants {
		if v == "none" {
			continue
		}
		out = append(out, protocol.AgentSelectOption{ID: v, Label: v, IsDefault: v == def})
	}
	return out
}

func (p *MuseProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	bin, ok := lookupBinary(p.conf.BinaryPath, "muse")
	status := protocol.ProviderStatusUnavailable
	if ok {
		status = protocol.ProviderStatusReady
		p.warmCatalog(bin)
	}
	models := p.cachedModels()
	if len(models) == 0 {
		models = []protocol.AgentModelDefinition{{Provider: "muse", ID: "default", Label: "Muse Default", IsDefault: true, IsSelectable: true, ThinkingOptions: museEffortOptions(nil, ""), DefaultThinkingOptionID: ""}}
	}
	return protocol.ProviderSnapshotEntry{
		Provider:       "muse",
		Label:          "Muse Code",
		Description:    "Muse Code over the Muse Session Protocol (`muse serve`)",
		DocsURL:        "https://paseo.sh/docs/supported-providers/muse-code",
		InstallCommand: "",
		Source:         "plugin",
		Status:         status,
		Enabled:        true,
		BinaryPath:     bin,
		Version:        probeBinaryVersion(ctx, bin),
		FetchedAt:      nowISO(),
		DefaultModeID:  "onRequest",
		Modes:          museModes,
		Models:         models,
	}
}

func (p *MuseProvider) cachedModels() []protocol.AgentModelDefinition {
	p.catMu.Lock()
	defer p.catMu.Unlock()
	return append([]protocol.AgentModelDefinition(nil), p.catModels...)
}

// warmCatalog refreshes the model catalog in the background at most once a minute, so snapshots never wait on starting a host.
func (p *MuseProvider) warmCatalog(bin string) {
	p.catMu.Lock()
	if p.catLoading || time.Since(p.catAt) < time.Minute {
		p.catMu.Unlock()
		return
	}
	p.catLoading = true
	p.catMu.Unlock()
	go func() {
		models := readMuseCatalog(bin)
		p.catMu.Lock()
		p.catLoading = false
		p.catAt = time.Now()
		if len(models) > 0 {
			p.catModels = models
		}
		p.catMu.Unlock()
	}()
}

func readMuseCatalog(bin string) []protocol.AgentModelDefinition {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conn, err := msp.Start(msp.Options{Binary: bin, Timeout: 5 * time.Second})
	if err != nil {
		return nil
	}
	defer func() { _ = conn.Close() }()
	go drainMSP(conn)
	if _, err := conn.Initialize(ctx, 15*time.Second); err != nil {
		return nil
	}
	var cat msp.Catalog
	if err := conn.Request(ctx, "model/list", map[string]any{}, &cat); err != nil {
		return nil
	}
	return museModelDefinitions(cat)
}

// museModelDefinitions presents Muse's catalog as Kaji models, as presentCatalog does in Paseo.
func museModelDefinitions(cat msp.Catalog) []protocol.AgentModelDefinition {
	out := make([]protocol.AgentModelDefinition, 0, len(cat.Models))
	for _, m := range cat.Models {
		def := ""
		if m.DefaultReasoningEffort != nil {
			def = *m.DefaultReasoningEffort
		}
		md := protocol.AgentModelDefinition{
			Provider:                "muse",
			ID:                      m.ModelID,
			Label:                   m.DisplayLabel,
			IsDefault:               m.IsDefault,
			IsSelectable:            true,
			ThinkingOptions:         museEffortOptions(msp.ModelVariants(m.Variants), def),
			DefaultThinkingOptionID: def,
			Metadata:                map[string]any{"providerId": m.ProviderID},
		}
		if m.ContextLimit != nil {
			md.ContextWindowMaxTokens = int(*m.ContextLimit)
		}
		out = append(out, md)
	}
	return out
}

func drainMSP(conn *msp.Conn) {
	for range conn.Notifications() {
	}
}

// museMCPServers converts Kaji MCP server configs to MSP session MCP configs.
func museMCPServers(servers map[string]protocol.McpServerConfig) map[string]any {
	out := make(map[string]any, len(servers))
	for id, s := range servers {
		if s.Type == "stdio" || (s.Type == "" && s.Command != "") {
			out[id] = map[string]any{"transport": "stdio", "command": s.Command, "args": s.Args, "env": s.Env, "framing": "lineDelimitedJson"}
			continue
		}
		out[id] = map[string]any{"transport": "streamableHttp", "url": s.URL, "headers": s.Headers}
	}
	return out
}

// museActionableError rewrites the Muse failures Paseo knows how to explain into messages that say what to do.
func museActionableError(err error) error {
	var me *msp.Error
	if !errors.As(err, &me) {
		return err
	}
	switch {
	case me.Kind == "internal" && strings.Contains(me.Message, "automated reviewer is unavailable"):
		return errors.New("Change permissions.default_profile in ~/.config/muse/settings.json: the automated reviewer is unavailable on this host.")
	case me.Reason == "compaction_unavailable":
		return errors.New("Muse cannot compact this session with its current model configuration. Ensure Muse has a context limit for the selected model (context_compaction.provider_context_limit_tokens).")
	case me.Kind == "sessionNotFound":
		return &SessionLostError{Message: "This Muse session no longer exists."}
	case me.Kind == "authRequired" || me.Kind == "credentials":
		return errors.New("Run `muse login` or set META_API_KEY.")
	case me.Kind == "internal" && strings.Contains(me.Message, "UnsafePath"):
		return errors.New("The Muse data directory (~/.local/share/muse) requires mode 0700. Set its permissions before retrying.")
	}
	return err
}

type museTurnOutcome struct {
	turnID string
	err    error
}

// museTurn holds the state of one RunTurn: the folded timeline and the usage reported so far.
type museTurn struct {
	p        *MuseProvider
	ctx      context.Context
	conn     *msp.Conn
	req      TurnRequest
	sink     EventSink
	nativeID string
	mode     string

	mu       sync.Mutex
	items    map[string]msp.Item
	emitted  map[string]string
	started  map[string]bool
	asked    map[string]bool
	lastText string
	usage    protocol.SessionUsage
	hasUsage bool
	// base is the session's token count before this turn, unknown (nil) on a session Kaji resumes without having counted it; total is the latest one.
	base, total *protocol.SessionUsage
	outcomes    chan museTurnOutcome
	// compactions hears compaction items that settled, and compaction records the one a requested compaction produced (see muse_compact.go).
	compactions    chan msp.Item
	compaction     *protocol.CompactionDetail
	compactCommand string
}

func (p *MuseProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	return p.run(ctx, req, sink, false)
}

// run opens or resumes the Muse session and runs a turn on it, or with compact the session's compaction (see muse_compact.go).
func (p *MuseProvider) run(ctx context.Context, req TurnRequest, sink EventSink, compact bool) (TurnResult, error) {
	bin, prefix, ok := req.Launch.resolve(p.conf.BinaryPath, "muse")
	if !ok {
		return TurnResult{}, errors.New("Muse Code CLI (muse) not found on PATH")
	}
	conn, err := msp.Start(msp.Options{Binary: bin, Args: prefix, ServeArgs: museServeArgs, Cwd: req.Cwd, Prepare: func(cmd *exec.Cmd) {
		req.Launch.apply(cmd)
		applyTurnEnv(cmd, req.Env)
		applyLaunch(cmd, req)
	}})
	if err != nil {
		return TurnResult{}, err
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.Initialize(ctx, 30*time.Second); err != nil {
		go drainMSP(conn)
		return TurnResult{}, museActionableError(err)
	}

	t := &museTurn{
		p: p, ctx: ctx, conn: conn, req: req, sink: sink,
		mode:        museApprovalMode(req.heldMode()),
		items:       make(map[string]msp.Item),
		emitted:     make(map[string]string),
		started:     make(map[string]bool),
		asked:       make(map[string]bool),
		outcomes:    make(chan museTurnOutcome, 16),
		compactions: make(chan msp.Item, 4),
	}
	sess, resumed, err := t.open()
	if err != nil {
		go drainMSP(conn)
		return TurnResult{}, museActionableError(err)
	}
	t.nativeID = sess.Session.SessionID
	model := req.Model
	if sess.Session.ModelID != nil && (model == "" || model == "default") {
		model = *sess.Session.ModelID
	}
	result := TurnResult{Persistence: &protocol.SessionPersistenceHandle{
		Provider:          "muse",
		ProviderSessionID: t.nativeID,
		Metadata:          map[string]any{"model": model, "thinkingOption": req.ThinkingOption},
	}}

	t.base = &protocol.SessionUsage{}
	if resumed {
		t.base = museTokenBase(req.Resume)
	}
	go t.consume()
	if resumed {
		if err := t.reconfigure(sess); err != nil {
			return result, museActionableError(err)
		}
	}
	t.restorePending(sess)

	if compact {
		err := t.compact()
		t.mu.Lock()
		t.settleUsageLocked(&result)
		result.Compaction = t.compaction
		t.mu.Unlock()
		return result, err
	}

	turnID, err := t.startTurn(ctx, req.Prompt, req.Attachments, !resumed, "queue")
	if err != nil {
		return result, museActionableError(err)
	}
	steerStop, steerDone := make(chan struct{}), make(chan struct{})
	if req.SteerCh == nil {
		close(steerDone)
	} else {
		go func() {
			defer close(steerDone)
			for {
				select {
				case text, ok := <-req.SteerCh:
					if !ok {
						return
					}
					sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
					_, err := t.startTurn(sctx, text, nil, false, "steer")
					cancel()
					if err != nil {
						sink.OnNotice("warning", "Muse could not steer the turn: "+museActionableError(err).Error())
						result.Undelivered = append(result.Undelivered, text)
					}
				case <-steerStop:
					return
				case <-ctx.Done():
					return
				case <-conn.Exited():
					return
				}
			}
		}()
	}

	runErr := t.wait(turnID)
	close(steerStop)
	<-steerDone

	if runErr == nil {
		var u msp.Usage
		rctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if conn.Request(rctx, "usage/read", map[string]any{}, &u) == nil {
			if obs, ok := usage.MuseObservation(u); ok {
				observeUsage(sink, obs)
			}
		}
		cancel()
	}

	t.mu.Lock()
	result.LastText = t.lastText
	t.settleUsageLocked(&result)
	t.mu.Unlock()
	return result, runErr
}

// museTokensKey keeps the session's token count in the persistence handle. Muse reports only counts over the whole session, and nothing it answers on resuming one says where the count stands.
const museTokensKey = "tokens"

// museTokenBase reads the count kept under museTokensKey, nil when there is none.
func museTokenBase(h *protocol.SessionPersistenceHandle) *protocol.SessionUsage {
	kept, ok := h.Metadata[museTokensKey]
	if !ok {
		return nil
	}
	raw, _ := json.Marshal(kept)
	var u protocol.SessionUsage
	if json.Unmarshal(raw, &u) != nil {
		return nil
	}
	return &u
}

// settleUsageLocked puts the turn's usage into result and the session's token count into its handle. Caller holds t.mu.
func (t *museTurn) settleUsageLocked(result *TurnResult) {
	if t.hasUsage {
		u := t.usage
		result.Usage = &u
	}
	if total := cmp.Or(t.total, t.base); total != nil {
		result.Persistence.Metadata[museTokensKey] = *total
	}
}

// open starts or resumes the Muse session.
func (t *museTurn) open() (msp.SessionResult, bool, error) {
	var res msp.SessionResult
	config := map[string]any{"mcpServers": museMCPServers(t.req.McpServers)}
	if t.req.Resume != nil && t.req.Resume.ProviderSessionID != "" {
		err := t.conn.Command(t.ctx, "session/resume", map[string]any{"sessionId": t.req.Resume.ProviderSessionID, "config": config}, &res)
		return res, true, err
	}
	params := map[string]any{"workspaceRoot": t.req.Cwd, "approvalMode": t.mode, "config": config}
	if t.req.Model != "" && t.req.Model != "default" {
		params["modelId"] = t.req.Model
	}
	err := t.conn.Command(t.ctx, "session/start", params, &res)
	if err == nil && res.ViewCursor == "" {
		err = errors.New("Muse returned an empty viewCursor; this session cannot be watched")
	}
	return res, false, err
}

// reconfigure applies the agent's model and mode to a resumed session when they differ from what Muse kept.
func (t *museTurn) reconfigure(sess msp.SessionResult) error {
	if m := t.req.Model; m != "" && m != "default" && (sess.Session.ModelID == nil || *sess.Session.ModelID != m) {
		target := map[string]any{"modelId": m}
		if sess.Session.ProviderID != nil {
			target["providerId"] = *sess.Session.ProviderID
		}
		if err := t.conn.Command(t.ctx, "session/setModel", map[string]any{"sessionId": t.nativeID, "model": target}, nil); err != nil {
			return err
		}
	}
	current := ""
	if sess.Session.ApprovalMode != nil {
		current = sess.Session.ApprovalMode.Mode
	}
	if current != t.mode {
		return t.conn.Command(t.ctx, "session/setApprovalMode", map[string]any{"sessionId": t.nativeID, "mode": t.mode}, nil)
	}
	return nil
}

// restorePending re-raises approvals and questions that were waiting when the session was last closed.
func (t *museTurn) restorePending(sess msp.SessionResult) {
	waiting := false
	for _, pr := range sess.PendingRequests {
		if pr.Kind == "approval" || pr.Kind == "userInput" {
			waiting = true
		}
	}
	if !waiting {
		return
	}
	var pending struct {
		Approvals  []msp.Approval `json:"approvals"`
		UserInputs []msp.Question `json:"userInputs"`
	}
	if err := t.conn.Request(t.ctx, "approval/listPending", map[string]any{"sessionId": t.nativeID}, &pending); err != nil {
		return
	}
	for _, a := range pending.Approvals {
		go t.permission(a)
	}
	for _, q := range pending.UserInputs {
		go t.question(q)
	}
}

// startTurn submits a prompt; a session-initial turn carries the system prompt first. A prompt naming a Muse skill ("/selector args") runs it as a skill part.
func (t *museTurn) startTurn(ctx context.Context, prompt string, attachments []protocol.SessionAttachment, first bool, ifBusy string) (string, error) {
	params := map[string]any{
		"commandId":   msp.CommandID(),
		"sessionId":   t.nativeID,
		"input":       t.turnInput(ctx, prompt, attachments, first),
		"displayText": prompt,
		"ifBusy":      ifBusy,
	}
	if msp.IsEffort(t.req.ThinkingOption) {
		params["reasoningEffort"] = t.req.ThinkingOption
	}
	var res struct {
		TurnID      string `json:"turnId"`
		Disposition string `json:"disposition"`
	}
	if err := t.conn.Command(ctx, "turn/start", params, &res); err != nil {
		return "", err
	}
	return res.TurnID, nil
}

// turnInput is the input of a turn: a skill part, or the prompt's pictures and its text. Pictures sent alone go without a text part, as models refuse an empty one.
func (t *museTurn) turnInput(ctx context.Context, prompt string, attachments []protocol.SessionAttachment, first bool) []map[string]any {
	var input []map[string]any
	if first && t.req.SystemPrompt != "" {
		input = append(input, map[string]any{"type": "text", "text": "<system_instructions>\n" + t.req.SystemPrompt + "\n</system_instructions>"})
	}
	if part, ok := t.skillPart(ctx, prompt); ok {
		input = append(input, part)
	} else {
		var other []protocol.SessionAttachment
		images := false
		for _, a := range attachments {
			if pic, ok := openPicture(t.req.Cwd, a); ok {
				input = append(input, map[string]any{"type": "image", "base64Data": pic.base64(), "mediaType": pic.MimeType})
				images = true
				continue
			}
			other = append(other, a)
		}
		if text := appendAttachmentsToPrompt(prompt, other); text != "" || !images {
			input = append(input, map[string]any{"type": "text", "text": text})
		}
	}
	return input
}

func (t *museTurn) skillPart(ctx context.Context, prompt string) (map[string]any, bool) {
	if !strings.HasPrefix(prompt, "/") {
		return nil, false
	}
	name, args, _ := strings.Cut(strings.TrimPrefix(prompt, "/"), " ")
	var list struct {
		Skills []struct {
			Selector string `json:"selector"`
		} `json:"skills"`
	}
	if err := t.conn.Request(ctx, "skill/list", map[string]any{"sessionId": t.nativeID}, &list); err != nil {
		return nil, false
	}
	for _, s := range list.Skills {
		if s.Selector == name {
			part := map[string]any{"type": "skill", "selector": name}
			if args = strings.TrimSpace(args); args != "" {
				part["arguments"] = args
			}
			return part, true
		}
	}
	return nil, false
}

// wait blocks until the turn ends. Cancelling the context interrupts the turn and waits up to ten seconds for Muse to confirm.
func (t *museTurn) wait(turnID string) error {
	pending := map[string]error{}
	for {
		if err, ok := pending[turnID]; ok {
			return err
		}
		select {
		case o := <-t.outcomes:
			pending[o.turnID] = o.err
		case <-t.conn.Exited():
			if err := t.conn.Err(); err != nil && !msp.IsKind(err, "cleanExit") {
				return museActionableError(err)
			}
			return errors.New("Muse host exited before the turn completed")
		case <-t.ctx.Done():
			ictx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = t.conn.Command(ictx, "turn/interrupt", map[string]any{"sessionId": t.nativeID, "turnId": turnID}, nil)
			for {
				select {
				case o := <-t.outcomes:
					if o.turnID == turnID {
						return t.ctx.Err()
					}
				case <-ictx.Done():
					return errors.New("Muse did not confirm cancellation within 10s")
				case <-t.conn.Exited():
					return t.ctx.Err()
				}
			}
		}
	}
}

// consume folds notifications into sink events until the host exits.
func (t *museTurn) consume() {
	for n := range t.conn.Notifications() {
		var env struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(n.Params, &env)
		// Child sessions (subagents) stream their own views; their parent item carries the summary.
		if env.SessionID != "" && env.SessionID != t.nativeID {
			continue
		}
		t.notify(n)
	}
}

func (t *museTurn) notify(n msp.Notification) {
	switch n.Method {
	case "item/started", "item/updated", "item/completed":
		var p struct {
			Item msp.Item `json:"item"`
		}
		if json.Unmarshal(n.Params, &p) == nil {
			t.fold(p.Item)
		}
	case "item/delta":
		var d msp.Delta
		if json.Unmarshal(n.Params, &d) != nil {
			return
		}
		t.mu.Lock()
		prev, ok := t.items[d.ItemID]
		t.mu.Unlock()
		if !ok || prev.Status != "inProgress" {
			return
		}
		if next, ok := d.Apply(prev); ok {
			t.mu.Lock()
			t.items[next.ItemID] = next
			t.mu.Unlock()
			t.emit(next, "")
		}
	case "session/todoListChanged":
		var todo msp.TodoList
		if json.Unmarshal(n.Params, &todo) == nil {
			t.sink.OnTodos(museTodos(todo))
		}
	case "approval/requested", "approval/updated":
		var a msp.Approval
		if json.Unmarshal(n.Params, &a) == nil {
			go t.permission(a)
		}
	case "userInput/requested":
		var q msp.Question
		if json.Unmarshal(n.Params, &q) == nil {
			go t.question(q)
		}
	case "turn/completed":
		var turn msp.Turn
		if json.Unmarshal(n.Params, &turn) != nil {
			return
		}
		var err error
		switch {
		case turn.Terminal == "cancelled":
			err = context.Canceled
		case turn.Error != nil:
			err = museActionableError(&msp.Error{Kind: turn.Error.Kind, Message: turn.Error.Message})
		case turn.Terminal == "failed":
			err = errors.New("Muse turn failed")
		}
		t.outcomes <- museTurnOutcome{turnID: turn.TurnID, err: err}
	case "session/tokenUsage":
		var u msp.TokenUsage
		if json.Unmarshal(n.Params, &u) != nil {
			return
		}
		t.mu.Lock()
		total := protocol.SessionUsage{InputTokens: int(u.Cumulative.PromptTokens), OutputTokens: int(u.Cumulative.OutputTokens)}
		if u.Cumulative.CacheReadTokens != nil {
			total.CachedInputTokens = int(*u.Cumulative.CacheReadTokens)
		}
		if t.base == nil {
			t.base = &total
		}
		t.total = &total
		used := tokensSince(*t.base, total)
		t.usage.InputTokens, t.usage.CachedInputTokens, t.usage.OutputTokens = used.InputTokens, used.CachedInputTokens, used.OutputTokens
		if u.Cumulative.Cost != nil && !u.Cumulative.Cost.Partial {
			t.usage.TotalCostUSD = u.Cumulative.Cost.USD
		}
		t.hasUsage = true
		snap := t.usage
		t.mu.Unlock()
		t.sink.OnUsage(snap)
	case "session/contextUsage":
		var c msp.ContextUsage
		if json.Unmarshal(n.Params, &c) != nil {
			return
		}
		t.mu.Lock()
		t.usage.ContextWindowUsed = int(c.UsedTokens)
		if c.WindowTokens != nil {
			t.usage.ContextWindowMaxTokens = int(*c.WindowTokens)
		}
		t.hasUsage = true
		snap := t.usage
		t.mu.Unlock()
		t.sink.OnUsage(snap)
	}
}

func museTodos(todo msp.TodoList) []protocol.TodoItem {
	out := make([]protocol.TodoItem, 0, len(todo.Items))
	for i, it := range todo.Items {
		status := "pending"
		switch it.Status {
		case "inProgress":
			status = "in_progress"
		case "completed":
			status = "completed"
		}
		content := it.Text
		if status == "in_progress" && it.ActiveForm != "" {
			content = it.ActiveForm
		}
		out = append(out, protocol.TodoItem{ID: fmt.Sprintf("muse-todo-%d", i), Content: content, Status: status})
	}
	return out
}

// fold applies a newer revision of an item.
func (t *museTurn) fold(it msp.Item) {
	// Reminder children are Muse housekeeping, not agent work.
	if it.Kind == "reminderChild" {
		return
	}
	t.mu.Lock()
	prev, ok := t.items[it.ItemID]
	if ok && prev.Revision >= it.Revision {
		t.mu.Unlock()
		return
	}
	t.items[it.ItemID] = it
	t.mu.Unlock()
	patch := ""
	if it.PatchRef != nil && it.Status == "completed" {
		var out msp.Output
		if err := t.conn.Request(t.ctx, "item/readOutput", map[string]any{"sessionId": t.nativeID, "itemId": it.ItemID, "outputRef": it.PatchRef.ID}, &out); err == nil && out.Encoding == "utf8" && out.EOF {
			var pt msp.Patch
			if json.Unmarshal([]byte(out.Content), &pt) == nil {
				patch = pt.UnifiedDiff()
			}
		}
	}
	t.emit(it, patch)
}

// emit forwards an item to the sink: streamed text as deltas against what was already sent, tool items as start and update events.
func (t *museTurn) emit(it msp.Item, patch string) {
	switch it.Kind {
	case "userMessage":
		return
	case "agentMessage":
		if d := t.textDelta(it.ItemID, it.Text); d != "" {
			t.sink.OnAssistantDelta(d)
		}
		t.mu.Lock()
		t.lastText = it.Text
		t.mu.Unlock()
		return
	case "reasoning":
		if d := t.textDelta(it.ItemID, strings.Join(it.Summary, "\n")); d != "" {
			t.sink.OnReasoningDelta(d)
		}
		return
	case "compaction":
		t.mu.Lock()
		first := !t.started[it.ItemID]
		t.started[it.ItemID] = true
		t.mu.Unlock()
		if first && it.Status == "inProgress" && !t.compactRequested() {
			t.sink.OnNotice("info", "Muse: compacting context…")
		}
		if museCompactionSettled(it) {
			select {
			case t.compactions <- it:
			default:
			}
		}
		return
	}
	name := it.Kind
	if it.Kind == "toolCall" {
		name = it.Tool
	}
	callID := it.CallID
	if callID == "" {
		callID = it.ItemID
	}
	var detail *protocol.ToolCallDetail
	switch it.Kind {
	case "toolCall":
		detail = museToolDetail(it, patch)
	case "subagent", "workflow":
		detail = museSubAgentDetail(it, it.Objective)
	default:
		detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailPlainText, Description: it.Kind, Output: it.FallbackText}
	}
	t.mu.Lock()
	first := !t.started[callID]
	t.started[callID] = true
	t.mu.Unlock()
	if first {
		t.sink.OnToolCallStart(callID, name, detail)
	}
	status := protocol.ToolCallRunning
	switch it.Status {
	case "inProgress":
	case "completed":
		status = protocol.ToolCallCompleted
	case "cancelled":
		status = protocol.ToolCallCanceled
	default:
		status = protocol.ToolCallFailed
		if it.FailureReason != "" && detail.Output == "" {
			detail.Output = it.FailureReason
		}
	}
	if !first || status != protocol.ToolCallRunning {
		t.sink.OnToolCallUpdate(callID, status, detail)
	}
}

// textDelta returns what text adds to what was already emitted for the item; a rewrite that does not extend it sends nothing.
func (t *museTurn) textDelta(itemID, text string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	prev := t.emitted[itemID]
	if !strings.HasPrefix(text, prev) || len(text) == len(prev) {
		return ""
	}
	t.emitted[itemID] = text
	return text[len(prev):]
}

// museToolDetail maps a Muse tool item to a Kaji tool detail. Ported from Paseo plugins/muse-provider/server/timeline.ts.
func museToolDetail(it msp.Item, patch string) *protocol.ToolCallDetail {
	args, raw, ok := it.ParseArgs()
	if !ok {
		return &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, Content: it.Args, Output: it.VisibleOutput}
	}
	switch it.Tool {
	case "workflow", "subagent_spawn", "subagent_wait", "subagent_read_result":
		return museSubAgentDetail(it, args.Objective)
	case "shell", "bash":
		cmd := it.CommandText
		if cmd == "" {
			cmd = args.Command
		}
		return &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: cmd, Output: it.VisibleOutput, ExitCode: it.ExitCode, RawInput: raw}
	case "read_file":
		return &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: args.Path, Content: it.VisibleOutput, RawInput: raw}
	case "edit_file":
		return &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: args.Path, OldString: args.Find, NewString: args.Replace, Output: patch, RawInput: raw}
	case "write_file":
		return &protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: args.Path, Content: args.Content, RawInput: raw}
	case "grep", "glob", "ls", "web_search":
		q := args.Query
		if q == "" {
			q = args.Pattern
		}
		if q == "" {
			q = args.Path
		}
		return &protocol.ToolCallDetail{Type: protocol.ToolDetailSearch, Query: q, Output: it.VisibleOutput, RawInput: raw}
	case "web_fetch":
		return &protocol.ToolCallDetail{Type: protocol.ToolDetailFetch, URL: args.URL, Output: it.VisibleOutput, RawInput: raw}
	}
	return &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown, Output: it.VisibleOutput, RawInput: raw}
}

func museSubAgentDetail(it msp.Item, objective string) *protocol.ToolCallDetail {
	desc := it.Objective
	if desc == "" {
		desc = it.EntryID
	}
	if desc == "" {
		desc = objective
	}
	log := it.Message
	if log == "" {
		log = it.VisibleOutput
	}
	if log == "" {
		log = it.FallbackText
	}
	d := &protocol.ToolCallDetail{Type: protocol.ToolDetailSubAgent, Description: desc, SubAgentID: it.ChildSessionID, Output: log}
	if it.Role != "" {
		d.RawInput = map[string]any{"role": it.Role}
	}
	return d
}

// permission raises an approval once per stage and sends the chosen Muse action. Full access approves once without asking.
func (t *museTurn) permission(a msp.Approval) {
	stage := a.CurrentStage()
	if stage != nil && stage.Resolution.Kind != "unresolved" {
		return
	}
	key := a.ApprovalID
	if a.CurrentRequirementID != nil && a.CurrentRequirementID.SourceIndex != nil {
		key = fmt.Sprintf("%s#%d", a.ApprovalID, *a.CurrentRequirementID.SourceIndex)
	}
	t.mu.Lock()
	if t.asked[key] {
		t.mu.Unlock()
		return
	}
	t.asked[key] = true
	t.mu.Unlock()

	decision := protocol.PermissionAllowOnce
	if t.mode != "allowAll" && t.req.AskPermission != nil {
		pr := protocol.SessionPermissionRequest{
			ID:        "permission-" + key,
			SessionID: t.req.SessionID,
			ToolName:  a.ToolName,
			Title:     a.ToolName,
			CreatedAt: time.Now().UTC(),
		}
		if stage != nil {
			pr.Title = fmt.Sprintf("Stage %d of %d", stage.Position, stage.TotalStages)
		}
		switch a.Subject.Kind {
		case "shell":
			pr.Command = a.Subject.Command
			if stage != nil {
				pr.Command = strings.Join(stage.Argv, " ")
			}
		case "fileAccess":
			pr.FilePath = a.Subject.Path
		default:
			pr.Description = firstNonEmpty(a.Subject.Host, a.Subject.Path, a.Subject.Command)
		}
		d, err := t.req.AskPermission(t.ctx, pr)
		if err != nil {
			d = protocol.PermissionDeny
		}
		decision = d
	}
	choice, ok := museChoice(a.AvailableChoices, decision)
	if !ok {
		t.sink.OnNotice("warning", "Muse offered no approval action matching the decision")
		return
	}
	params := map[string]any{"sessionId": t.nativeID, "approvalId": a.ApprovalID, "choiceId": choice}
	if a.CurrentRequirementID != nil {
		params["requirementId"] = a.CurrentRequirementID
	}
	if err := t.conn.Command(t.ctx, "approval/decide", params, nil); err != nil {
		t.sink.OnNotice("warning", "Muse rejected the approval decision: "+museActionableError(err).Error())
	}
}

// museChoice picks the Muse action for a Kaji decision. Both approvals take the single grant, since Kaji itself remembers "always" for the session, then a grant for the session; a wider one is left to "always" with nothing narrower on offer. A denial falls back to abort.
func museChoice(choices []msp.Choice, d protocol.PermissionDecision) (string, bool) {
	find := func(match func(msp.Choice) bool) (string, bool) {
		for _, c := range choices {
			if match(c) {
				return c.ChoiceID, true
			}
		}
		return "", false
	}
	if d == protocol.PermissionAllowOnce || d == protocol.PermissionAllowAlways {
		if id, ok := find(func(c msp.Choice) bool { return c.Decision == "approved" && c.Scope == "once" }); ok {
			return id, true
		}
		if id, ok := find(func(c msp.Choice) bool { return strings.HasPrefix(c.Decision, "approved") && c.Scope == "session" }); ok {
			return id, true
		}
		if d == protocol.PermissionAllowAlways {
			return find(func(c msp.Choice) bool { return strings.HasPrefix(c.Decision, "approved") })
		}
		return "", false
	}
	if id, ok := find(func(c msp.Choice) bool { return c.Decision == "denied" && c.Scope == "once" }); ok {
		return id, true
	}
	return find(func(c msp.Choice) bool { return c.Decision == "abort" && c.Scope == "once" })
}

// question asks a structured question and sends the answers by question id, as Paseo's Questions does: a known option label is a selection, anything else free text.
func (t *museTurn) question(q msp.Question) {
	t.mu.Lock()
	if t.asked["q:"+q.UserInputID] {
		t.mu.Unlock()
		return
	}
	t.asked["q:"+q.UserInputID] = true
	t.mu.Unlock()
	if t.req.AskQuestion == nil {
		_ = t.conn.Command(t.ctx, "userInput/cancel", map[string]any{"sessionId": t.nativeID, "userInputId": q.UserInputID, "reason": "No one can answer questions for this agent"}, nil)
		return
	}
	qr := protocol.SessionQuestionRequest{ID: "question-" + q.UserInputID, SessionID: t.req.SessionID, Kind: "question", Title: q.ToolName, CreatedAt: time.Now().UTC()}
	for _, item := range q.Questions {
		qi := protocol.SessionQuestionItem{Header: item.Header, Question: item.Question, MultiSelect: item.Selection.Mode == "multiple"}
		for _, o := range item.Options {
			qi.Options = append(qi.Options, protocol.SessionQuestionOption{Label: o.Label, Description: o.Description})
		}
		qr.Questions = append(qr.Questions, qi)
	}
	ans, err := t.req.AskQuestion(t.ctx, qr)
	if err != nil || !ans.Approved {
		reason := ans.Feedback
		if err != nil {
			reason = err.Error()
		}
		_ = t.conn.Command(t.ctx, "userInput/cancel", map[string]any{"sessionId": t.nativeID, "userInputId": q.UserInputID, "reason": reason}, nil)
		return
	}
	answers := make([]map[string]any, 0, len(q.Questions))
	note := questionNote(qr.Questions, ans.Answers)
	noted := note == ""
	for i, item := range q.Questions {
		text, ok := ans.Answers[item.Header]
		if !ok {
			text = ans.Answers[item.Question]
		}
		if strings.TrimSpace(text) == "" {
			text, noted = note, true
		} else if !noted && i == len(q.Questions)-1 {
			answers = append(answers, map[string]any{"questionId": item.ID, "freeText": text + "\n" + note})
			continue
		}
		has := func(label string) bool {
			for _, o := range item.Options {
				if o.Label == label {
					return true
				}
			}
			return false
		}
		if item.Selection.Mode != "multiple" {
			if has(text) {
				answers = append(answers, map[string]any{"questionId": item.ID, "selectedLabel": text})
			} else {
				answers = append(answers, map[string]any{"questionId": item.ID, "freeText": text})
			}
			continue
		}
		var labels []string
		all := true
		for _, l := range strings.Split(text, ",") {
			if l = strings.TrimSpace(l); l != "" {
				labels = append(labels, l)
				all = all && has(l)
			}
		}
		if all && len(labels) > 0 {
			answers = append(answers, map[string]any{"questionId": item.ID, "selectedLabels": labels})
		} else {
			answers = append(answers, map[string]any{"questionId": item.ID, "freeText": text})
		}
	}
	if err := t.conn.Command(t.ctx, "userInput/answer", map[string]any{"sessionId": t.nativeID, "userInputId": q.UserInputID, "answers": answers}, nil); err != nil {
		t.sink.OnNotice("warning", "Muse rejected the answers: "+museActionableError(err).Error())
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// ListSessions pages Muse's sessions for a workspace.
func (p *MuseProvider) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	bin, ok := lookupBinary(p.conf.BinaryPath, "muse")
	if !ok {
		return nil, nil
	}
	conn, err := msp.Start(msp.Options{Binary: bin, Timeout: 5 * time.Second})
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	go drainMSP(conn)
	if _, err := conn.Initialize(ctx, 15*time.Second); err != nil {
		return nil, museActionableError(err)
	}
	var out []protocol.ProviderSessionSummary
	var cursor *string
	for {
		params := map[string]any{"limit": 50, "cursor": cursor}
		if cwd != "" {
			params["workspaceRoot"] = cwd
		}
		var page msp.SessionList
		if err := conn.Request(ctx, "session/list", params, &page); err != nil {
			return out, museActionableError(err)
		}
		for _, s := range page.Sessions {
			if s.WorkspaceRoot == nil {
				continue
			}
			updated, _ := time.Parse(time.RFC3339, s.UpdatedAt)
			out = append(out, protocol.ProviderSessionSummary{Provider: "muse", ProviderSessionID: s.SessionID, Cwd: *s.WorkspaceRoot, Title: s.Title, UpdatedAt: updated})
			if len(out) >= 200 {
				return out, nil
			}
		}
		if page.NextCursor == nil {
			return out, nil
		}
		cursor = page.NextCursor
	}
}
