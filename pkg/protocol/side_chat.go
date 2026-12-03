package protocol

// Side chats: a quick question about an agent's work, asked beside it without interrupting it (T3 Code side chats, /side and /btw).
const (
	MsgAgentSideChatCreateReq  = "agent.side_chat.create.request"
	MsgAgentSideChatCreateResp = "agent.side_chat.create.response"
)

// SideChatContextMaxChars caps the context a side chat is seeded with, as T3 Code's SIDE_CHAT_CONTEXT_MAX_CHARS does: the newest part of the parent's conversation, with a marker where older entries were left out.
const SideChatContextMaxChars = 8000

// SideChatCreateRequest starts a side chat beside ParentAgentID with the parent's directory, provider, model and permission mode. Prompt, when set, is sent as its first message; an empty side chat waits for one.
type SideChatCreateRequest struct {
	ParentAgentID string            `json:"parentAgentId"`
	Prompt        string            `json:"prompt,omitempty"`
	Attachments   []AgentAttachment `json:"attachments,omitempty"`
}

// SideChatCreateResponse returns the new side chat.
type SideChatCreateResponse struct {
	Agent AgentSnapshot `json:"agent"`
}
