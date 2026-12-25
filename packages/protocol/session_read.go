package protocol

import (
	"regexp"
	"strings"
	"time"
)

// Reading another session's conversation as context (Amp read_thread, https://ampcode.com/news/read-threads and https://ampcode.com/news/read-bigger-threads): a sub-run searches the referenced session's timeline for the windows relevant to a question, asks a model to answer from them with cited sequences, and reports which findings a later message revised. The referenced session may be archived or live on a connected host.
const (
	MsgSessionReadReq      = "session.read.request"
	MsgSessionReadResp     = "session.read.response"
	MsgSessionActivityReq  = "session.activity.request"
	MsgSessionActivityResp = "session.activity.response"
	MsgSessionBriefReq     = "session.brief.request"
	MsgSessionBriefResp    = "session.brief.response"
)

// SessionBriefRequest asks what a session was told at its start (ServerFeatures.SessionBrief).
type SessionBriefRequest struct {
	SessionID string `json:"sessionId"`
}

// SessionBrief is what Kaji added to a session's start besides its task rules, which are in its snapshot: the instructions of its creator and its profile, with the workspace's secrets masked, and the names of its MCP servers. What the provider loads itself, such as CLAUDE.md, is not known to the daemon.
type SessionBrief struct {
	Instructions string   `json:"instructions,omitempty"`
	McpServers   []string `json:"mcpServers,omitempty"`
}

// SessionReadDefaultMaxChars is how much timeline text one read_session round shows the model when the caller sets no limit.
const SessionReadDefaultMaxChars = 60000

// SessionReadMaxRounds caps the rounds of one read: the first, plus the ranges the model asks to see.
const SessionReadMaxRounds = 3

// SessionReadTimeout bounds one read as its callers wait for it: up to SessionReadMaxRounds model rounds plus a citation retry, each within the metadata generation timeout.
const SessionReadTimeout = 20 * time.Minute

// sessionRefPattern is a session reference: a session ID of this host, or <serverId>/<sessionId> for a session on a connected host. The local form keeps the charset of the original @session: token, so drafts written before remote references still parse.
var sessionRefPattern = regexp.MustCompile(`^([A-Za-z0-9_.-]+)(?:/([A-Za-z0-9_.-]+))?$`)

// SessionRefTokenPattern matches an @session: mention in a draft; group 1 is the reference.
var SessionRefTokenPattern = regexp.MustCompile(`@session:([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)?)`)

// ParseSessionRef splits a session reference into the host's server ID (empty for this host) and the session ID; ok is false for anything else.
func ParseSessionRef(ref string) (serverID, sessionID string, ok bool) {
	m := sessionRefPattern.FindStringSubmatch(strings.TrimSpace(ref))
	if m == nil {
		return "", "", false
	}
	if m[2] == "" {
		return "", m[1], true
	}
	return m[1], m[2], true
}

// SessionRef formats a session reference: the bare session ID for this host (serverID empty), <serverId>/<sessionId> otherwise.
func SessionRef(serverID, sessionID string) string {
	if serverID == "" {
		return sessionID
	}
	return serverID + "/" + sessionID
}

// ValidSessionRefPart reports whether s can be a server or session ID inside a session reference.
func ValidSessionRefPart(s string) bool {
	m := sessionRefPattern.FindStringSubmatch(s)
	return m != nil && m[2] == ""
}

// SessionReadRequest asks a question about another session's conversation. SessionID is a reference (ParseSessionRef). Provider and Model name the asking session's model, which the read prefers among the metadata generation candidates.
type SessionReadRequest struct {
	SessionID string `json:"sessionId"`
	Question  string `json:"question"`
	MaxChars  int    `json:"maxChars,omitempty"`
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"`
}

// SessionReadCitation is a timeline entry an answer rests on.
type SessionReadCitation struct {
	Seq     int64  `json:"seq"`
	Excerpt string `json:"excerpt"`
}

// SessionReadSuperseded says a later entry (BySeq) revised, reverted or contradicted an earlier finding (Seq).
type SessionReadSuperseded struct {
	Seq   int64  `json:"seq"`
	BySeq int64  `json:"bySeq"`
	Note  string `json:"note,omitempty"`
}

// SessionReadResult is a read_session answer. Every citation names an entry of the session's timeline; Truncated says the timeline windows did not fit MaxChars, so older matches were left out.
type SessionReadResult struct {
	SessionID  string                  `json:"sessionId"`
	Title      string                  `json:"title,omitempty"`
	Answer     string                  `json:"answer"`
	Citations  []SessionReadCitation   `json:"citations"`
	Superseded []SessionReadSuperseded `json:"superseded,omitempty"`
	Rounds     int                     `json:"rounds"`
	Truncated  bool                    `json:"truncated,omitempty"`
	Warnings   []string                `json:"warnings,omitempty"`
}

// SessionActivityRequest reads another session's timeline as get_session_activity does: the newest Limit entries after Offset, the SinceSeq..UntilSeq range, or the entries matching Query with Context entries around each. SessionID is a reference (ParseSessionRef).
type SessionActivityRequest struct {
	SessionID string `json:"sessionId"`
	Limit     int    `json:"limit,omitempty"`
	Offset    int    `json:"offset,omitempty"`
	SinceSeq  int64  `json:"sinceSeq,omitempty"`
	UntilSeq  int64  `json:"untilSeq,omitempty"`
	Query     string `json:"query,omitempty"`
	Context   int    `json:"context,omitempty"`
}
