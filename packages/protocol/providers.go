package protocol

import (
	"slices"
	"strings"
)

// Provider catalog, profile, diagnostic, update, and ACP preset RPCs.
const (
	MsgProviderVerifyReq       = "provider.verify.request"
	MsgProviderVerifyResp      = "provider.verify.response"
	MsgProviderRefreshReq      = "provider.refresh.request"
	MsgProviderRefreshResp     = "provider.refresh.response"
	MsgProviderDiagnosticReq   = "provider.diagnostic.request"
	MsgProviderDiagnosticResp  = "provider.diagnostic.response"
	MsgProviderUpdateReq       = "provider.update.request"
	MsgProviderUpdateResp      = "provider.update.response"
	MsgProviderUpdateCheckReq  = "provider.update_check.request"
	MsgProviderUpdateCheckResp = "provider.update_check.response"
	MsgProviderCommandsReq     = "provider.commands.list.request"
	MsgProviderCommandsResp    = "provider.commands.list.response"
	MsgSubagentDefinitionsReq  = "provider.subagent_definitions.list.request"
	MsgSubagentDefinitionsResp = "provider.subagent_definitions.list.response"
	MsgACPCatalogListReq       = "provider.acp_catalog.list.request"
	MsgACPCatalogListResp      = "provider.acp_catalog.list.response"
	MsgACPCatalogAddReq        = "provider.acp_catalog.add.request"
	MsgACPCatalogAddResp       = "provider.acp_catalog.add.response"
	MsgProviderAccountAddReq   = "provider.account.add.request"
	MsgProviderAccountAddResp  = "provider.account.add.response"
)

// ProviderProfileModel is a model entry declared in a provider profile (`models` / `additional_models`).
type ProviderProfileModel struct {
	ID              string                          `json:"id" yaml:"id"`
	Label           string                          `json:"label" yaml:"label"`
	Description     string                          `json:"description,omitempty" yaml:"description,omitempty"`
	IsDefault       bool                            `json:"isDefault,omitempty" yaml:"is_default,omitempty"`
	ThinkingOptions []ProviderProfileThinkingOption `json:"thinkingOptions,omitempty" yaml:"thinking_options,omitempty"`
}

// ProviderProfileThinkingOption is a thinking/reasoning level declared on a profile model.
type ProviderProfileThinkingOption struct {
	ID          string `json:"id" yaml:"id"`
	Label       string `json:"label" yaml:"label"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	IsDefault   bool   `json:"isDefault,omitempty" yaml:"is_default,omitempty"`
}

// AgentOptionChoice is one value of a select-type provider option control.
type AgentOptionChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// AgentOptionControl describes a provider-owned toggle or select (Claude Fast, Codex Speed/Plan, ...).
// Its value lives in SessionConfig.ProviderOptions[Key].
type AgentOptionControl struct {
	Type         string              `json:"type"` // "toggle" | "select"
	Key          string              `json:"key"`
	Label        string              `json:"label"`
	Description  string              `json:"description,omitempty"`
	Icon         string              `json:"icon,omitempty"`
	DefaultValue any                 `json:"defaultValue,omitempty"`
	Choices      []AgentOptionChoice `json:"choices,omitempty"`
	// Models and ModelPrefixes limit the control to the models with one of these ids or id prefixes; both empty means every model of the provider.
	Models        []string `json:"models,omitempty"`
	ModelPrefixes []string `json:"modelPrefixes,omitempty"`
}

// AppliesTo reports whether the control is offered for model.
func (c AgentOptionControl) AppliesTo(model string) bool {
	if len(c.Models) == 0 && len(c.ModelPrefixes) == 0 {
		return true
	}
	return slices.Contains(c.Models, model) || slices.ContainsFunc(c.ModelPrefixes, func(prefix string) bool { return strings.HasPrefix(model, prefix) })
}

// ProviderDiagnostic is a label/value report about one provider's installation and catalog.
type ProviderDiagnostic struct {
	Provider string          `json:"provider"`
	Entries  []SessionMetric `json:"entries"`
	Text     string          `json:"text"`
}

// ProviderUpdateCheck reports whether a newer provider CLI release exists.
type ProviderUpdateCheck struct {
	Provider         string `json:"provider"`
	Status           string `json:"status"` // "available" | "current" | "unknown"
	InstalledVersion string `json:"installedVersion,omitempty"`
	LatestVersion    string `json:"latestVersion,omitempty"`
	Message          string `json:"message,omitempty"`
	CanUpdate        bool   `json:"canUpdate,omitempty"`
	CheckedAt        string `json:"checkedAt,omitempty"`
}

// ProviderUpdateResult is the outcome of running a provider CLI's own updater.
type ProviderUpdateResult struct {
	Provider string `json:"provider"`
	Output   string `json:"output"`
	Version  string `json:"version,omitempty"`
	// Busy means nothing was done, as a session is working with the program (ProviderTargetRequest.WhenIdle).
	Busy bool `json:"busy,omitempty"`
}

// OutdatedProviders are the providers in use that have a newer release, one for each program, as several profiles can run the same one.
func OutdatedProviders(list []ProviderSnapshotEntry) []ProviderSnapshotEntry {
	var out []ProviderSnapshotEntry
	for _, p := range list {
		if p.Enabled && p.UpdateAvailable && !slices.ContainsFunc(out, func(o ProviderSnapshotEntry) bool { return o.BinaryPath == p.BinaryPath }) {
			out = append(out, p)
		}
	}
	return out
}

// ProviderCommandsRequest lists slash commands for a provider in a working directory.
type ProviderCommandsRequest struct {
	Provider string `json:"provider"`
	Cwd      string `json:"cwd,omitempty"`
}

// Where a subagent of a provider is defined.
const (
	SubagentSourceProject = "project"
	SubagentSourceUser    = "user"
	SubagentSourcePlugin  = "plugin"
	SubagentSourceBuiltin = "builtin"
)

// SubagentDefinition is a subagent a provider can start for a session, as its CLI finds it in the project, in the user's configuration and in plugins.
type SubagentDefinition struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source"`
	// Mention is what a message says to have the subagent do its task.
	Mention string `json:"mention"`
}

// SubagentDefinitionsRequest lists the subagents of a provider in a working directory.
type SubagentDefinitionsRequest struct {
	Provider string `json:"provider"`
	Cwd      string `json:"cwd,omitempty"`
}

// ProviderVerifyRequest runs one fixed connectivity check on the named session, without a workspace.
type ProviderVerifyRequest struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// ProviderVerification deliberately excludes CLI output, which may contain account details.
type ProviderVerification struct {
	Connected bool   `json:"connected"`
	Reason    string `json:"reason,omitempty"`
}

const (
	VerifyUnavailable = "unavailable"
	VerifyModel       = "model"
	VerifyTimeout     = "timeout"
	VerifyFailed      = "failed"
	VerifyUnexpected  = "unexpected"
)

// ProviderTargetRequest addresses one provider. Force bypasses cached results (update checks). Cwd makes a refresh answer with the models and modes of a session in that directory.
type ProviderTargetRequest struct {
	Provider string `json:"provider"`
	Force    bool   `json:"force,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
	// WhenIdle leaves an agent alone, in an update request, whose program a session is working with.
	WhenIdle bool `json:"whenIdle,omitempty"`
}

// ACPCatalogAddRequest adds an ACP preset as a provider profile (or enables its bundled plugin).
type ACPCatalogAddRequest struct {
	ID string `json:"id"`
}

// ProviderAccountAddRequest adds a further account of an agent, as a provider profile with a folder of its own for the sign-in, the settings and the conversations.
type ProviderAccountAddRequest struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
}

// ProviderAccountAddResult is the provider the account became and the saved configuration.
type ProviderAccountAddResult struct {
	Provider string       `json:"provider"`
	Config   DaemonConfig `json:"config"`
}

// ProviderAccountEnv is the variable that names the folder an agent keeps an account in, "" for an agent that has one account only.
func ProviderAccountEnv(provider string) string {
	switch provider {
	case "claude":
		return "CLAUDE_CONFIG_DIR"
	case "codex":
		return "CODEX_HOME"
	}
	return ""
}

// ACPCatalogEntry is a preset for adding a common ACP agent with one click.
type ACPCatalogEntry struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Version     string            `json:"version"`
	InstallLink string            `json:"installLink"`
	Command     []string          `json:"command"`
	Env         map[string]string `json:"env,omitempty"`
	Options     map[string]any    `json:"options,omitempty"`
	// Plugin names a bundled provider plugin that adding this entry enables instead of creating an ACP profile.
	Plugin string `json:"plugin,omitempty"`
	// Extends is the provider kind the entry adds a profile of, instead of an ACP agent. Such an entry has no command and needs setting up once added.
	Extends string `json:"extends,omitempty"`
	// Installed is true when the launch command is on PATH; Added is true when the preset is already configured.
	Installed bool `json:"installed,omitempty"`
	Added     bool `json:"added,omitempty"`
}

// KajiAgentProviderID is the agent built into Kaji, which talks to a model service itself.
const KajiAgentProviderID = "kaji"

// IsKajiAgent reports whether the provider is the built-in agent or a profile of it, which has a model service to set up instead of a program to install.
func (p ProviderSnapshotEntry) IsKajiAgent() bool {
	return p.Provider == KajiAgentProviderID || p.Extends == KajiAgentProviderID
}

// How providers.kaji names its model service. The key is an environment variable, because the daemon seals those and never sends them back to a client.
const (
	KajiAgentAPIKeyEnv     = "KAJI_AGENT_API_KEY"
	KajiAgentOptionBaseURL = "baseUrl"
	// KajiAgentOptionAPI is the protocol the service speaks: one of the KajiAgentAPI values, KajiAgentAPIChat when unset.
	KajiAgentOptionAPI = "api"
)

const (
	KajiAgentAPIChat      = "openai-chat"
	KajiAgentAPIResponses = "openai-responses"
	KajiAgentAPIAnthropic = "anthropic"
	// KajiAgentAPIGateway picks the protocol by model name, for a service that offers models of several vendors.
	KajiAgentAPIGateway = "gateway"
)

// NSGoBotProviderID is the provider kind that chats with an NSGo Bot, a personal bot running on a computer of its own.
const NSGoBotProviderID = "nsgo-bot"

// IsNSGoBot reports whether the provider is an NSGo Bot.
func (p ProviderSnapshotEntry) IsNSGoBot() bool {
	return p.Provider == NSGoBotProviderID || p.Extends == NSGoBotProviderID
}

// The built-in profiles that run a session through EveryAPI (`everyapi use <tool>`).
const (
	EveryAPIClaudeProviderID      = "everyapi-claude"
	EveryAPICodexProviderID       = "everyapi-codex"
	EveryAPIAntigravityProviderID = "everyapi-antigravity"
)

// NeedsNoProgram reports whether the provider is set up with a service to reach instead of a program to install.
func (p ProviderSnapshotEntry) NeedsNoProgram() bool { return p.IsKajiAgent() || p.IsNSGoBot() }

// How a profile names its bot. The access code is what `nsgo-bot-server connect` prints: JSON with the port, the certificate's fingerprint and the token. It is an environment variable for the same reason as the API key above.
const (
	NSGoBotAccessEnv     = "NSGO_BOT_ACCESS"
	NSGoBotOptionAddress = "address"
)

// ProviderSecretEnvs are the variables a settings form sends alone, because it never sees the others of the profile.
var ProviderSecretEnvs = []string{KajiAgentAPIKeyEnv, NSGoBotAccessEnv}
