package protocol

// File observation, optimistic-concurrency writes and explorer entry mutations (Paseo fs.file.* / fs.entry.*).
const (
	MsgFileVersionReq         = "file.version.request"
	MsgFileVersionResp        = "file.version.response"
	MsgFileSaveReq            = "file.save.request"
	MsgFileSaveResp           = "file.save.response"
	MsgFileSubscribeReq       = "file.subscribe.request"
	MsgFileSubscribeResp      = "file.subscribe.response"
	MsgFileUnsubscribeReq     = "file.unsubscribe.request"
	MsgFileUnsubscribeResp    = "file.unsubscribe.response"
	MsgFileUpdateEvent        = "file.update"
	MsgFileEntryCreateReq     = "file.entry.create.request"
	MsgFileEntryCreateResp    = "file.entry.create.response"
	MsgFileEntryDuplicateReq  = "file.entry.duplicate.request"
	MsgFileEntryDuplicateResp = "file.entry.duplicate.response"
	MsgFileSearchReq          = "file.search.request"
	MsgFileSearchResp         = "file.search.response"
)

// File version statuses.
const (
	FileVersionReady   = "ready"
	FileVersionMissing = "missing"
	FileVersionError   = "error"
)

// File kinds classified from the extension and the first bytes so a client can pick a viewer before reading.
const (
	FileKindText   = "text"
	FileKindImage  = "image"
	FileKindBinary = "binary"
)

// FileVersion identifies the on-disk state of one workspace file.
type FileVersion struct {
	Status     string `json:"status"` // ready | missing | error
	Cwd        string `json:"cwd"`
	Path       string `json:"path"`
	Size       int64  `json:"size,omitempty"`
	ModifiedAt string `json:"modifiedAt,omitempty"` // RFC 3339 with nanoseconds
	Revision   string `json:"revision,omitempty"`
	Kind       string `json:"kind,omitempty"` // text | image | binary
	MimeType   string `json:"mimeType,omitempty"`
	Error      string `json:"error,omitempty"`
}

// FileVersionRequest asks for the current version of one file.
type FileVersionRequest struct {
	Cwd  string `json:"cwd"`
	Path string `json:"path"`
}

// FileSaveRequest writes text content only when the file still matches ExpectedRevision. An empty ExpectedRevision requires the file not to exist yet.
type FileSaveRequest struct {
	Cwd              string `json:"cwd"`
	Path             string `json:"path"`
	Content          string `json:"content"`
	ExpectedRevision string `json:"expectedRevision,omitempty"`
}

// File save result statuses.
const (
	FileSaveWritten  = "written"
	FileSaveConflict = "conflict"
	FileSaveError    = "error"
)

// FileSaveResult reports a versioned write: written with the new version, or conflict with the version found on disk.
type FileSaveResult struct {
	Status  string      `json:"status"` // written | conflict | error
	Version FileVersion `json:"version"`
	Error   string      `json:"error,omitempty"`
}

// FileSubscribeRequest starts observing one file; the daemon pushes file.update whenever its version changes.
type FileSubscribeRequest struct {
	Cwd            string `json:"cwd"`
	Path           string `json:"path"`
	SubscriptionID string `json:"subscriptionId,omitempty"`
}

type FileSubscribeResponse struct {
	SubscriptionID string      `json:"subscriptionId"`
	Initial        FileVersion `json:"initial"`
}

type FileUnsubscribeRequest struct {
	SubscriptionID string `json:"subscriptionId"`
}

// FileUpdatePayload is the file.update push event.
type FileUpdatePayload struct {
	SubscriptionID string      `json:"subscriptionId"`
	Version        FileVersion `json:"version"`
}

// FileEntryCreateRequest creates an empty file or a directory named Name inside ParentPath.
type FileEntryCreateRequest struct {
	Cwd        string `json:"cwd"`
	ParentPath string `json:"parentPath"`
	Name       string `json:"name"`
	Kind       string `json:"kind"` // file | directory
}

// FileEntryDuplicateRequest copies a file or directory next to itself as "<name> copy[ N]".
type FileEntryDuplicateRequest struct {
	Cwd  string `json:"cwd"`
	Path string `json:"path"`
}

// FileEntryMutationResponse returns the workspace-relative path of the created or duplicated entry.
type FileEntryMutationResponse struct {
	Path string `json:"path"`
}

// FileSearchRequest filters every workspace entry (recursively) by a fuzzy query.
type FileSearchRequest struct {
	Cwd   string `json:"cwd"`
	Query string `json:"query"`
	Limit int    `json:"limit,omitempty"`
}
