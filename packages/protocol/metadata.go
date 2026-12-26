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
