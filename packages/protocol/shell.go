package protocol

// Workspace shell RPCs used by the add-project flow and onboarding: project suggestions mined from provider session history, and creating a new project folder on the host.
const (
	MsgProjectCreateDirReq  = "project.create_directory.request"
	MsgProjectCreateDirResp = "project.create_directory.response"
)

// ProjectSuggestionsRequest asks the host which folders the user already ran sessions in. MsgProjectSuggestReq carries it.
type ProjectSuggestionsRequest struct {
	// Providers limits the scan to these provider IDs; empty scans all of them.
	Providers []string `json:"providers,omitempty"`
	// Since is an RFC 3339 timestamp; sessions older than it are ignored. Empty means 30 days ago.
	Since string `json:"since,omitempty"`
	// Limit caps the number of suggestions (default 20, max 100).
	Limit int `json:"limit,omitempty"`
}

// ProjectSuggestion is one folder the user worked in, keyed by the main repository root for git checkouts and their worktrees.
type ProjectSuggestion struct {
	RootPath       string   `json:"rootPath"`
	DisplayName    string   `json:"displayName"`
	SessionCount   int      `json:"sessionCount"`
	ProviderIDs    []string `json:"providerIds"`
	LastActivityAt string   `json:"lastActivityAt"`
}

// ProviderSuggestionError reports a provider whose history could not be read.
type ProviderSuggestionError struct {
	Provider string `json:"provider"`
	Message  string `json:"message"`
}

// ProjectSuggestionsResponse answers MsgProjectSuggestReq.
type ProjectSuggestionsResponse struct {
	Suggestions    []ProjectSuggestion       `json:"suggestions"`
	ProviderErrors []ProviderSuggestionError `json:"providerErrors"`
}

// ProjectCreateDirectoryRequest creates Name inside ParentPath on the host and registers it as a project.
type ProjectCreateDirectoryRequest struct {
	ParentPath string `json:"parentPath"`
	Name       string `json:"name"`
}

// Error codes of ProjectCreateDirectoryResponse.ErrorCode, as Paseo names them.
const (
	CreateDirInvalidName        = "invalid_name"
	CreateDirParentNotFound     = "parent_directory_not_found"
	CreateDirExists             = "directory_exists"
	CreateDirPermissionDenied   = "permission_denied"
	CreateDirRegistrationFailed = "registration_failed"
	CreateDirFilesystemError    = "filesystem_error"
)

// ProjectCreateDirectoryResponse answers MsgProjectCreateDirReq. A failure keeps Project nil and sets Error and ErrorCode.
type ProjectCreateDirectoryResponse struct {
	DirectoryPath string   `json:"directoryPath,omitempty"`
	Project       *Project `json:"project,omitempty"`
	Error         string   `json:"error,omitempty"`
	ErrorCode     string   `json:"errorCode,omitempty"`
}
