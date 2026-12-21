package protocol

import (
	"context"
	"errors"
	"strings"
)

// Kiln RPC and push event message types.
const (
	MsgKilnStatusReq       = "kiln.status.request"
	MsgKilnStatusResp      = "kiln.status.response"
	MsgKilnBuildReq        = "kiln.build.request"
	MsgKilnBuildResp       = "kiln.build.response"
	MsgKilnCancelReq       = "kiln.cancel.request"
	MsgKilnCancelResp      = "kiln.cancel.response"
	MsgKilnExportMovieReq  = "kiln.export_movie.request"
	MsgKilnExportMovieResp = "kiln.export_movie.response"
	MsgKilnReadModelReq    = "kiln.read_model.request"
	MsgKilnReadModelResp   = "kiln.read_model.response"
	MsgKilnProgressEvent   = "kiln.progress"
)

// MaxKilnModelBytes is the maximum GLB size accepted by Kiln and the 3D model viewer (128 MiB).
const MaxKilnModelBytes = 128 << 20

// DefaultKilnModelChunkBytes is the chunk size used when streaming GLB bytes over WebSocket RPC.
const DefaultKilnModelChunkBytes = 2 << 20

// ErrKilnModelTooLarge is returned when a GLB exceeds MaxKilnModelBytes.
var ErrKilnModelTooLarge = errors.New("GLB > 128 MiB")

// Structured Kiln RPC error codes.
const (
	KilnErrMissing       = "kiln_missing"
	KilnErrStageMissing  = "kiln_stage_missing"
	KilnErrInput         = "kiln_invalid_input"
	KilnErrModelTooLarge = "kiln_model_too_large"
	KilnErrCanceled      = "kiln_canceled"
	KilnErrTimeout       = "kiln_timeout"
)

// IsKilnErrorCode reports whether code belongs to a typed KilnError.
func IsKilnErrorCode(code string) bool {
	return strings.HasPrefix(code, "kiln_")
}

// KilnError carries a machine-readable failure code across the RPC boundary so clients can localize errors without parsing strings.
type KilnError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *KilnError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

func (e *KilnError) Is(target error) bool {
	if e == nil {
		return false
	}
	switch target {
	case ErrKilnModelTooLarge:
		return e.Code == KilnErrModelTooLarge
	case context.Canceled:
		return e.Code == KilnErrCanceled
	case context.DeadlineExceeded:
		return e.Code == KilnErrTimeout
	}
	return false
}

// KilnStatusResponse reports whether the kiln and kaji-stage binaries are installed on the daemon host.
type KilnStatusResponse struct {
	KilnAvailable  bool   `json:"kilnAvailable"`
	KilnBinary     string `json:"kilnBinary,omitempty"`
	StageAvailable bool   `json:"stageAvailable"`
	StageBinary    string `json:"stageBinary,omitempty"`
}

// KilnAsset summarizes geometry metrics reported by `kiln inspect`.
type KilnAsset struct {
	Triangles int `json:"triangles"`
	Materials int `json:"materials"`
	DrawCalls int `json:"drawCalls"`
}

// KilnBuildRequest starts a Kiln template or source build on the daemon host.
type KilnBuildRequest struct {
	JobID    string `json:"jobId,omitempty"`
	Template string `json:"template,omitempty"`
	Source   string `json:"source,omitempty"`
}

// KilnBuildResponse returns output paths, metrics, and the rendered PNG contact sheet.
type KilnBuildResponse struct {
	JobID     string    `json:"jobId"`
	Dir       string    `json:"dir"`
	Source    string    `json:"source,omitempty"`
	Model     string    `json:"model,omitempty"`
	Sheet     string    `json:"sheet,omitempty"`
	SheetData []byte    `json:"sheetData,omitempty"`
	Asset     KilnAsset `json:"asset"`
}

// KilnCancelRequest cancels an in-flight Kiln build or movie export job.
type KilnCancelRequest struct {
	JobID string `json:"jobId"`
}

// KilnCancelResponse reports whether an active job was found and canceled.
type KilnCancelResponse struct {
	Canceled bool `json:"canceled"`
}

// KilnExportMovieRequest renders a turntable MP4 + cover PNG for a built GLB via kaji-stage.
type KilnExportMovieRequest struct {
	JobID string `json:"jobId,omitempty"`
	Dir   string `json:"dir"`
	Model string `json:"model"`
}

// KilnExportMovieResponse returns the exported MP4 path and cover PNG bytes.
type KilnExportMovieResponse struct {
	JobID string `json:"jobId"`
	Path  string `json:"path"`
	Cover []byte `json:"cover,omitempty"`
}

// KilnReadModelRequest reads a chunk of a GLB model file on the daemon host.
type KilnReadModelRequest struct {
	Path   string `json:"path"`
	Offset int64  `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// KilnReadModelResponse returns one chunk of a GLB model file.
type KilnReadModelResponse struct {
	Data       []byte `json:"data,omitempty"`
	TotalSize  int64  `json:"totalSize"`
	Offset     int64  `json:"offset"`
	NextOffset int64  `json:"nextOffset"`
	EOF        bool   `json:"eof"`
}

// KilnProgressEvent streams live build step or movie export percentage updates from the daemon.
type KilnProgressEvent struct {
	JobID   string `json:"jobId"`
	Kind    string `json:"kind"` // "build" | "movie"
	Stage   string `json:"stage,omitempty"`
	Percent int    `json:"percent,omitempty"`
}
