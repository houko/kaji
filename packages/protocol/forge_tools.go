package protocol

// Session forge tools: the pull request, CI and issue operations Kaji's session MCP tools run through the daemon's forge layer, so sessions act with the forge CLI sign-in of the daemon host instead of their own gh/glab/tea auth.

// CI log tail bounds for CILogsRequest.TailLines.
const (
	DefaultCILogTailLines = 200
	MaxCILogTailLines     = 2000
)

// ChangeRequestDetail is a change request read for a session: state, head commit and checks, plus its review threads.
type ChangeRequestDetail struct {
	PullRequestInfo
	Threads []PRThread `json:"threads"`
	// ThreadsNote says why Threads is empty when the forge cannot list review threads.
	ThreadsNote string `json:"threadsNote,omitempty"`
}

// ChangeRequestUpdateRequest edits change request Number (0 means the current branch's); an empty Title, Base or State and a nil Body stay unchanged.
type ChangeRequestUpdateRequest struct {
	Cwd    string  `json:"cwd"`
	Number int     `json:"number"`
	Title  string  `json:"title,omitempty"`
	Body   *string `json:"body,omitempty"`
	Base   string  `json:"base,omitempty"`
	// State closes ("closed") or reopens ("open") the change request.
	State string `json:"state,omitempty"`
}

// ForgeCommentRequest posts a conversation comment on an issue or change request (Kind is ForgeItemIssue or ForgeItemChangeRequest).
type ForgeCommentRequest struct {
	Cwd    string `json:"cwd"`
	Kind   string `json:"kind"`
	Number int    `json:"number"`
	Body   string `json:"body"`
}

// ForgeIssueStateRequest closes ("closed") or reopens ("open") an issue.
type ForgeIssueStateRequest struct {
	Cwd    string `json:"cwd"`
	Number int    `json:"number"`
	State  string `json:"state"`
}

// CILogsRequest reads the log tails of change request Number's failing checks (0 means the current branch's change request), or of the one check named Check.
type CILogsRequest struct {
	Cwd       string `json:"cwd"`
	Number    int    `json:"number"`
	Check     string `json:"check,omitempty"`
	TailLines int    `json:"tailLines,omitempty"`
}

// CICheckLog is the log tail of one check; Detail explains a missing log.
type CICheckLog struct {
	Name       string `json:"name"`
	Conclusion string `json:"conclusion,omitempty"`
	URL        string `json:"url,omitempty"`
	Log        string `json:"log,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// CILogs is the result of a CILogsRequest.
type CILogs struct {
	Number  int          `json:"number"`
	URL     string       `json:"url,omitempty"`
	HeadSHA string       `json:"headSha,omitempty"`
	Checks  []CICheckLog `json:"checks"`
}
