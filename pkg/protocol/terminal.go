package protocol

// Terminal depth: rename, scripted input, attention clearing, activity reports from agent hooks, and line-ranged capture (Paseo terminal.rename.request, terminal_attention_required, /api/terminal-activity).
const (
	MsgTerminalRenameReq  = "terminal.rename.request"
	MsgTerminalRenameResp = "terminal.rename.response"
	MsgTerminalInputReq   = "terminal.input.request"
	MsgTerminalInputResp  = "terminal.input.response"
	// MsgTerminalFocusReq tells the daemon a client is looking at a terminal, which clears its attention (Paseo's heartbeat focusedTerminalId).
	MsgTerminalFocusReq  = "terminal.focus.request"
	MsgTerminalFocusResp = "terminal.focus.response"
	// MsgTerminalAttentionEvent is broadcast when a terminal's agent finishes a turn or waits for input.
	MsgTerminalAttentionEvent = "terminal_attention_required"
)

// Terminal activity states, as Paseo's TerminalActivityState.
const (
	TerminalActivityWorking = "working"
	TerminalActivityIdle    = "idle"
)

// Terminal attention reasons, as Paseo's TerminalActivityAttentionReason.
const (
	TerminalAttentionFinished   = "finished"
	TerminalAttentionNeedsInput = "needs_input"
)

// Hook activity states posted by `kaji hooks <agent> <event>` to the daemon's terminal activity endpoint.
const (
	HookActivityRunning    = "running"
	HookActivityIdle       = "idle"
	HookActivityNeedsInput = "needs-input"
)

// TerminalActivity is what an agent running in a terminal last reported through its hooks. A nil activity is unknown: a plain shell has no indicator.
type TerminalActivity struct {
	State           string `json:"state"`
	AttentionReason string `json:"attentionReason,omitempty"`
	ChangedAt       int64  `json:"changedAt"` // unix milliseconds
}

// TerminalAttentionEvent is the payload of MsgTerminalAttentionEvent.
type TerminalAttentionEvent struct {
	TerminalID  string `json:"terminalId"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Cwd         string `json:"cwd"`
	Reason      string `json:"reason"`
	Title       string `json:"title"`
	Body        string `json:"body"`
}

// TerminalActivityReport is the JSON body agent hooks POST to the daemon's terminal activity endpoint.
type TerminalActivityReport struct {
	TerminalID string `json:"terminalId"`
	Token      string `json:"token"`
	State      string `json:"state"`
}

// TerminalRenameRequest sets a terminal's title; a renamed terminal no longer follows the titles its shell sets.
type TerminalRenameRequest struct {
	TerminalID string `json:"terminalId"`
	Title      string `json:"title"`
}

// TerminalInputRequest writes data to a terminal as if typed.
type TerminalInputRequest struct {
	TerminalID string `json:"terminalId"`
	Data       string `json:"data"`
}

// TerminalCaptureRequest selects the lines of a terminal's scrollback and screen to capture. Start and End are 0-based line numbers, negative counting from the end, both inclusive; nil means the first and the last line.
type TerminalCaptureRequest struct {
	TerminalID string `json:"terminalId"`
	Start      *int   `json:"start,omitempty"`
	End        *int   `json:"end,omitempty"`
	// Ansi keeps the escape sequences that color and style the lines.
	Ansi bool `json:"ansi,omitempty"`
}

// TerminalCaptureResult is the response of MsgTerminalCaptureReq. Output is the captured lines joined by newlines.
type TerminalCaptureResult struct {
	Output     string   `json:"output"`
	Lines      []string `json:"lines"`
	TotalLines int      `json:"totalLines"`
}
