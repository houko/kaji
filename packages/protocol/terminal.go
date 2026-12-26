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
	// MsgTerminalRunningReq asks which terminals run a program that closing them would end.
	MsgTerminalRunningReq  = "terminal.running.request"
	MsgTerminalRunningResp = "terminal.running.response"
)

// Terminal activity states, as Paseo's TerminalActivityState.
const (
	TerminalActivityWorking = "working"
	TerminalActivityIdle    = "idle"
)

// Hook activity states posted by `kaji hooks <session> <event>` to the daemon's terminal activity endpoint.
const (
	HookActivityRunning    = "running"
	HookActivityIdle       = "idle"
	HookActivityNeedsInput = "needs-input"
)

// TerminalActivity is what a session running in a terminal last reported through its hooks. A nil activity is unknown: a plain shell has no indicator.
type TerminalActivity struct {
	State           string `json:"state"`
	AttentionReason string `json:"attentionReason,omitempty"`
	ChangedAt       int64  `json:"changedAt"` // unix milliseconds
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

// TerminalRunningRequest names the terminals to look at.
type TerminalRunningRequest struct {
	TerminalIDs []string `json:"terminalIds"`
}

// TerminalRunningResult is the response of MsgTerminalRunningReq, without the terminals whose shell waits for a command.
type TerminalRunningResult struct {
	Running []RunningTerminal `json:"running"`
}

// RunningTerminal is a terminal with a program in the foreground. Name is empty when the daemon only knows that there is one.
type RunningTerminal struct {
	TerminalID string `json:"terminalId"`
	Name       string `json:"name,omitempty"`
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
