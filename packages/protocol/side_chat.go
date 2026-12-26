package protocol

// Side chats: a quick question about a session's work, asked beside it without interrupting it (T3 Code side chats, /side and /btw).
const (
	MsgSessionSideChatCreateReq  = "session.side_chat.create.request"
	MsgSessionSideChatCreateResp = "session.side_chat.create.response"
)

// SideChatContextMaxChars caps the context a side chat is seeded with, as T3 Code's SIDE_CHAT_CONTEXT_MAX_CHARS does: the newest part of the parent's conversation, with a marker where older entries were left out.
const SideChatContextMaxChars = 8000

// SideChatCreateRequest starts a side chat beside ParentSessionID with the parent's directory, provider, model and permission mode. It only reads (see SessionSnapshot.ReadOnly) unless AllowChanges is set. Prompt, when set, is sent as its first message; an empty side chat waits for one.
type SideChatCreateRequest struct {
	ParentSessionID string              `json:"parentSessionId"`
	Prompt          string              `json:"prompt,omitempty"`
	Attachments     []SessionAttachment `json:"attachments,omitempty"`
	AllowChanges    bool                `json:"allowChanges,omitempty"`
}

// SideChatCreateResponse returns the new side chat.
type SideChatCreateResponse struct {
	Session SessionSnapshot `json:"session"`
}
