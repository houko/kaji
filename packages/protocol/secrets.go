package protocol

import (
	"regexp"
	"time"
)

// Write-only secrets (Amp's secret redaction, Alma's write-only API keys): values the daemon keeps encrypted, injects into sessions, terminals and scripts as environment variables and masks as [REDACTED:NAME] wherever they would show. No message ever carries a value back to a client: there is no get, and lists and replies carry names only.
const (
	MsgSecretListReq    = "secret.list.request"
	MsgSecretListResp   = "secret.list.response"
	MsgSecretSetReq     = "secret.set.request"
	MsgSecretSetResp    = "secret.set.response"
	MsgSecretDeleteReq  = "secret.delete.request"
	MsgSecretDeleteResp = "secret.delete.response"
)

// SecretScope is where a secret applies: every workspace of the daemon, every workspace of one project, or one workspace. For a workspace a project secret overrides a daemon secret of the same name and a workspace secret overrides both.
type SecretScope string

const (
	SecretScopeDaemon    SecretScope = "daemon"
	SecretScopeProject   SecretScope = "project"
	SecretScopeWorkspace SecretScope = "workspace"
)

// Valid reports whether the scope is one of the three secret scopes.
func (s SecretScope) Valid() bool {
	return s == SecretScopeDaemon || s == SecretScopeProject || s == SecretScopeWorkspace
}

const (
	// MaxSecretValueBytes bounds a secret value.
	MaxSecretValueBytes = 64 << 10
	// MinSecretValueLen is the shortest value accepted; shorter ones would mask ordinary text everywhere.
	MinSecretValueLen = 4
	// ShortSecretValueLen is the length below which a value is accepted with a warning, since it is masked wherever it appears, normal words included.
	ShortSecretValueLen = 8
)

var secretNamePattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// ValidSecretName reports whether name is an environment variable name a secret may take: upper-case letters, digits and underscores, not starting with a digit.
func ValidSecretName(name string) bool { return secretNamePattern.MatchString(name) }

// RedactedMarker is what a secret's value turns into in timelines, notifications and tool results.
func RedactedMarker(name string) string { return "[REDACTED:" + name + "]" }

// RedactedMarkerPattern matches RedactedMarker, the secret's name in group 1.
var RedactedMarkerPattern = regexp.MustCompile(`\[REDACTED:([A-Z_][A-Z0-9_]*)\]`)

// SecretInfo describes a stored secret without its value: never the value, nor a prefix, suffix or length of it.
type SecretInfo struct {
	Name    string      `json:"name"`
	Scope   SecretScope `json:"scope"`
	ScopeID string      `json:"scopeId,omitempty"`
	// Short marks a value shorter than ShortSecretValueLen.
	Short     bool      `json:"short,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitzero"`
}

// SecretListRequest lists the secrets of one scope; ScopeID is the project or workspace ID and empty for the daemon scope.
type SecretListRequest struct {
	Scope   SecretScope `json:"scope"`
	ScopeID string      `json:"scopeId,omitempty"`
}

type SecretListResponse struct {
	Secrets []SecretInfo `json:"secrets"`
}

// SecretSetRequest adds a secret or replaces its value.
type SecretSetRequest struct {
	Scope   SecretScope `json:"scope"`
	ScopeID string      `json:"scopeId,omitempty"`
	Name    string      `json:"name"`
	Value   string      `json:"value"`
}

// SecretSetResponse names the saved secret; Secret.Short tells the client to warn that the value is masked wherever it appears.
type SecretSetResponse struct {
	Secret SecretInfo `json:"secret"`
}

type SecretDeleteRequest struct {
	Scope   SecretScope `json:"scope"`
	ScopeID string      `json:"scopeId,omitempty"`
	Name    string      `json:"name"`
}

type SecretDeleteResponse struct {
	Deleted bool `json:"deleted"`
}
