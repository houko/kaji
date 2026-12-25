package protocol

// SessionModeAuto is the cross-provider permission mode between Default and Full access: the daemon approves tool requests with clear safety evidence itself, has a small model review the rest, and only shows a permission card when that review answers ask or cannot run.
const SessionModeAuto = "auto"

// AutoReviewDecision is the outcome of reviewing one tool request in auto mode.
type AutoReviewDecision string

const (
	AutoReviewAllow AutoReviewDecision = "allow"
	// AutoReviewBlock denies the request without asking the user; its reason is returned to the session so it can try a safer approach.
	AutoReviewBlock AutoReviewDecision = "block"
	// AutoReviewAsk turns the request into a normal pending permission.
	AutoReviewAsk AutoReviewDecision = "ask"
)

// AutoReviewSource says which layer of auto mode reached a decision.
type AutoReviewSource string

const (
	// AutoReviewSourcePolicy is the deterministic classifier; its reasons are fixed host text.
	AutoReviewSourcePolicy AutoReviewSource = "policy"
	// AutoReviewSourceModel is the model reviewer; its reasons are model free text.
	AutoReviewSourceModel AutoReviewSource = "model"
	// AutoReviewSourceUnavailable is a reviewer that could not run (no model, quota, timeout, invalid reply), which always resolves to ask.
	AutoReviewSourceUnavailable AutoReviewSource = "unavailable"
	// AutoReviewSourcePlugin is a plugin's tool.permission.before answer; PluginID names the plugin and its reason is the plugin's free text.
	AutoReviewSourcePlugin AutoReviewSource = "plugin"
)

// Reason codes of the consent boundaries the classifier always hands to the user; an AutoReview from AutoReviewSourcePolicy carries one of them as its Reason so clients can localize it.
const (
	AutoReviewCodeCredentialPath = "credential_path"
	AutoReviewCodeSystemPath     = "system_path"
	AutoReviewCodePrivilege      = "privilege_escalation"
)

// AutoReview records one auto mode or plugin decision: on a TimelineAutoReview row, and on the permission request an auto mode ask decision turns into.
type AutoReview struct {
	Decision AutoReviewDecision `json:"decision"`
	Source   AutoReviewSource   `json:"source"`
	ToolName string             `json:"toolName,omitempty"`
	// Target is the reviewed command or file path, shortened for display.
	Target string `json:"target,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Notice marks the once-per-session row that tells the user the reviewer is unavailable and requests need their confirmation.
	Notice bool `json:"notice,omitempty"`
	// PluginID is the plugin that decided a request from AutoReviewSourcePlugin.
	PluginID string `json:"pluginId,omitempty"`
}

// AutoReviewConfig selects the models that review tool requests in auto mode. An empty Providers list uses the metadata generation selection: its Manual list when set, otherwise the built-in small-model defaults followed by the session's own model.
type AutoReviewConfig struct {
	Providers []MetadataGenerationProvider `json:"providers,omitempty" yaml:"providers,omitempty"`
}
