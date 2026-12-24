package protocol

import (
	"regexp"
	"strings"
	"time"
)

// Reading another agent's conversation as context (Amp read_thread, https://ampcode.com/news/read-threads and https://ampcode.com/news/read-bigger-threads): a sub-run searches the referenced agent's timeline for the windows relevant to a question, asks a model to answer from them with cited sequences, and reports which findings a later message revised. The referenced agent may be archived or live on a connected host.
const (
	MsgAgentReadReq      = "agent.read.request"
	MsgAgentReadResp     = "agent.read.response"
	MsgAgentActivityReq  = "agent.activity.request"
	MsgAgentActivityResp = "agent.activity.response"
	MsgAgentBriefReq     = "agent.brief.request"
	MsgAgentBriefResp    = "agent.brief.response"
)

// AgentBriefRequest asks what an agent was told at its start (ServerFeatures.AgentBrief).
type AgentBriefRequest struct {
	AgentID string `json:"agentId"`
}

// AgentBrief is what Kaji added to an agent's start besides its task rules, which are in its snapshot: the instructions of its creator and its profile, with the workspace's secrets masked, and the names of its MCP servers. What the provider loads itself, such as CLAUDE.md, is not known to the daemon.
type AgentBrief struct {
	Instructions string   `json:"instructions,omitempty"`
	McpServers   []string `json:"mcpServers,omitempty"`
}

// AgentReadDefaultMaxChars is how much timeline text one read_agent round shows the model when the caller sets no limit.
const AgentReadDefaultMaxChars = 60000

// AgentReadMaxRounds caps the rounds of one read: the first, plus the ranges the model asks to see.
const AgentReadMaxRounds = 3

// AgentReadTimeout bounds one read as its callers wait for it: up to AgentReadMaxRounds model rounds plus a citation retry, each within the metadata generation timeout.
const AgentReadTimeout = 20 * time.Minute

// agentRefPattern is an agent reference: an agent ID of this host, or <serverId>/<agentId> for an agent on a connected host. The local form keeps the charset of the original @agent: token, so drafts written before remote references still parse.
var agentRefPattern = regexp.MustCompile(`^([A-Za-z0-9_.-]+)(?:/([A-Za-z0-9_.-]+))?$`)

// AgentRefTokenPattern matches an @agent: mention in a draft; group 1 is the reference.
var AgentRefTokenPattern = regexp.MustCompile(`@agent:([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)?)`)

// ParseAgentRef splits an agent reference into the host's server ID (empty for this host) and the agent ID; ok is false for anything else.
func ParseAgentRef(ref string) (serverID, agentID string, ok bool) {
	m := agentRefPattern.FindStringSubmatch(strings.TrimSpace(ref))
	if m == nil {
		return "", "", false
	}
	if m[2] == "" {
		return "", m[1], true
	}
	return m[1], m[2], true
}

// AgentRef formats an agent reference: the bare agent ID for this host (serverID empty), <serverId>/<agentId> otherwise.
func AgentRef(serverID, agentID string) string {
	if serverID == "" {
		return agentID
	}
	return serverID + "/" + agentID
}

// ValidAgentRefPart reports whether s can be a server or agent ID inside an agent reference.
func ValidAgentRefPart(s string) bool {
	m := agentRefPattern.FindStringSubmatch(s)
	return m != nil && m[2] == ""
}

// AgentReadRequest asks a question about another agent's conversation. AgentID is a reference (ParseAgentRef). Provider and Model name the asking agent's model, which the read prefers among the metadata generation candidates.
type AgentReadRequest struct {
	AgentID  string `json:"agentId"`
	Question string `json:"question"`
	MaxChars int    `json:"maxChars,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
}

// AgentReadCitation is a timeline entry an answer rests on.
type AgentReadCitation struct {
	Seq     int64  `json:"seq"`
	Excerpt string `json:"excerpt"`
}

// AgentReadSuperseded says a later entry (BySeq) revised, reverted or contradicted an earlier finding (Seq).
type AgentReadSuperseded struct {
	Seq   int64  `json:"seq"`
	BySeq int64  `json:"bySeq"`
	Note  string `json:"note,omitempty"`
}

// AgentReadResult is a read_agent answer. Every citation names an entry of the agent's timeline; Truncated says the timeline windows did not fit MaxChars, so older matches were left out.
type AgentReadResult struct {
	AgentID    string                `json:"agentId"`
	Title      string                `json:"title,omitempty"`
	Answer     string                `json:"answer"`
	Citations  []AgentReadCitation   `json:"citations"`
	Superseded []AgentReadSuperseded `json:"superseded,omitempty"`
	Rounds     int                   `json:"rounds"`
	Truncated  bool                  `json:"truncated,omitempty"`
	Warnings   []string              `json:"warnings,omitempty"`
}

// AgentActivityRequest reads another agent's timeline as get_agent_activity does: the newest Limit entries after Offset, the SinceSeq..UntilSeq range, or the entries matching Query with Context entries around each. AgentID is a reference (ParseAgentRef).
type AgentActivityRequest struct {
	AgentID  string `json:"agentId"`
	Limit    int    `json:"limit,omitempty"`
	Offset   int    `json:"offset,omitempty"`
	SinceSeq int64  `json:"sinceSeq,omitempty"`
	UntilSeq int64  `json:"untilSeq,omitempty"`
	Query    string `json:"query,omitempty"`
	Context  int    `json:"context,omitempty"`
}
