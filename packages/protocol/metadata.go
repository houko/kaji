package protocol

// Metadata generation: short one-shot LLM calls that write workspace titles, worktree branch names, commit messages, and pull request text (Paseo public-docs/metadata-generation.md).
const (
	MsgMetadataCommitMessageReq  = "checkout.metadata.commit_message.request"
	MsgMetadataCommitMessageResp = "checkout.metadata.commit_message.response"
	MsgMetadataPullRequestReq    = "checkout.metadata.pull_request.request"
	MsgMetadataPullRequestResp   = "checkout.metadata.pull_request.response"
)

// MetadataGenerationConfig selects the models and host-wide instructions used for metadata generation. An empty Providers list means Automatic: built-in small-model defaults matched against the enabled providers, then the current selection. A non-empty list means Manual: only those entries are tried, in order.
type MetadataGenerationConfig struct {
	Providers    []MetadataGenerationProvider `json:"providers,omitempty" yaml:"providers,omitempty"`
	Instructions string                       `json:"instructions,omitempty" yaml:"instructions,omitempty"`
	// SkipRecaps switches off the recaps of sessions the user comes back to (see SessionRecap).
	SkipRecaps bool `json:"skipRecaps,omitempty" yaml:"skip_recaps,omitempty"`
	// TitlesFollow has the title of a long session looked at again every few turns, and changed when the conversation is about something else by then.
	TitlesFollow bool `json:"titlesFollow,omitempty" yaml:"titles_follow,omitempty"`
	// SuggestReplies has the metadata model write what the user may want to say next after a turn, for the message box of the apps (see MetadataSuggestRepliesRequest).
	SuggestReplies bool `json:"suggestReplies,omitempty" yaml:"suggest_replies,omitempty"`
}

// MetadataGenerationProvider is one candidate in a Manual metadata generation list. Model and ThinkingOptionID are optional; an empty Model uses the provider's default model.
type MetadataGenerationProvider struct {
	Provider         string `json:"provider" yaml:"provider"`
	Model            string `json:"model,omitempty" yaml:"model,omitempty"`
	ThinkingOptionID string `json:"thinkingOptionId,omitempty" yaml:"thinking_option_id,omitempty"`
}

// MetadataCommitMessageRequest asks the daemon to draft a commit message from the checkout's staged changes, or from all uncommitted changes when nothing is staged.
type MetadataCommitMessageRequest struct {
	Cwd string `json:"cwd"`
}

// MetadataCommitMessageResponse carries a generated commit message.
type MetadataCommitMessageResponse struct {
	Message string `json:"message"`
}

// MetadataPullRequestRequest asks the daemon to draft pull request text from the diff between HEAD and BaseRef (the default branch when empty).
type MetadataPullRequestRequest struct {
	Cwd     string `json:"cwd"`
	BaseRef string `json:"baseRef,omitempty"`
}

// MetadataPullRequestResponse carries generated pull request text.
type MetadataPullRequestResponse struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// Improving a prompt: the metadata model writes the draft of a message anew, clearer and in the same language. The client puts the answer into its composer; nothing is sent to a session.
const (
	MsgMetadataImprovePromptReq  = "session.metadata.improve_prompt.request"
	MsgMetadataImprovePromptResp = "session.metadata.improve_prompt.response"
)

// MetadataImprovePromptRequest asks for a better wording of Prompt, a draft for a session in Cwd. ServerFeatures.ImprovePrompts says that a daemon knows it.
type MetadataImprovePromptRequest struct {
	Cwd    string `json:"cwd"`
	Prompt string `json:"prompt"`
}

// MetadataImprovePromptResponse carries the new wording. The draft's code, mentions, addresses, file paths and leading slash command are in it as they were.
type MetadataImprovePromptResponse struct {
	Prompt string `json:"prompt"`
}

// Translating a reply: the metadata model gives one reply of a session in another language, for its reader only. The timeline keeps the original and no agent sees the translation.
const (
	MsgMetadataTranslateReq  = "session.metadata.translate.request"
	MsgMetadataTranslateResp = "session.metadata.translate.response"
)

// MetadataTranslateRequest asks for Text, a reply of SessionID in Markdown, in Language (a BCP 47 tag). ServerFeatures.TranslateReplies says that a daemon knows it.
type MetadataTranslateRequest struct {
	SessionID string `json:"sessionId"`
	Text      string `json:"text"`
	Language  string `json:"language"`
	// Automatic says that nobody pressed for it: a reply that is in Language already comes back as it is, without asking the model.
	Automatic bool `json:"automatic,omitempty"`
}

// MetadataTranslateResponse carries the translation. Its code blocks, inline code, link addresses and file paths are those of the original.
type MetadataTranslateResponse struct {
	Text string `json:"text"`
}

// Suggesting replies: the metadata model writes what the user may want to say to a session whose turn just ended. The client offers them beside its message box, and only the user sends one.
const (
	MsgMetadataSuggestRepliesReq  = "session.metadata.suggest_replies.request"
	MsgMetadataSuggestRepliesResp = "session.metadata.suggest_replies.response"
)

// MaxSuggestedReplies is the most replies a turn gets.
const MaxSuggestedReplies = 3

// MetadataSuggestRepliesRequest asks for replies to the last turn of SessionID. A client asks for the session on its screen, and all clients get the same answer, which the model is asked for once. ServerFeatures.SuggestReplies says that a daemon knows it.
type MetadataSuggestRepliesRequest struct {
	SessionID string `json:"sessionId"`
}

// MetadataSuggestRepliesResponse carries the replies, the likeliest first. There are none while MetadataGenerationConfig.SuggestReplies is off, for a session at work or waiting for an answer, and when nothing follows from what the agent said.
type MetadataSuggestRepliesResponse struct {
	Replies []string `json:"replies,omitempty"`
}
