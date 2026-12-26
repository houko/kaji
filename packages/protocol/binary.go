package protocol

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"path"
	"strings"
)

// TerminalStreamOpcode matches Paseo's binary terminal stream wire format.
type TerminalStreamOpcode uint8

const (
	TerminalOpOutput      TerminalStreamOpcode = 0x01
	TerminalOpInput       TerminalStreamOpcode = 0x02
	TerminalOpResize      TerminalStreamOpcode = 0x03
	TerminalOpSnapshot    TerminalStreamOpcode = 0x04
	TerminalOpRestore     TerminalStreamOpcode = 0x05
	TerminalOpReplayBegin TerminalStreamOpcode = 0x06
	TerminalOpReplayData  TerminalStreamOpcode = 0x07
	TerminalOpReplayEnd   TerminalStreamOpcode = 0x08
)

// FileTransferOpcode identifies binary file upload/download stream frames.
type FileTransferOpcode uint8

const (
	FileOpBegin FileTransferOpcode = 0x10
	FileOpChunk FileTransferOpcode = 0x11
	FileOpEnd   FileTransferOpcode = 0x12
	FileOpError FileTransferOpcode = 0x13
)

// TerminalStreamFrame is a decoded binary terminal frame: [opcode:1][slot:1][payload...].
type TerminalStreamFrame struct {
	Opcode  TerminalStreamOpcode
	Slot    uint8
	Payload []byte
}

// TerminalResizePayload is JSON-encoded inside TerminalOpResize frames.
type TerminalResizePayload struct {
	Rows   int    `json:"rows"`
	Cols   int    `json:"cols"`
	Intent string `json:"intent,omitempty"` // "claim" | "update"
}

// TerminalReplayMetadata is JSON-encoded inside TerminalOpReplayBegin frames.
type TerminalReplayMetadata struct {
	Rows                 int `json:"rows"`
	Cols                 int `json:"cols"`
	RetainedHistoryLines int `json:"retainedHistoryLines"`
}

// EncodeTerminalFrame encodes a terminal binary frame.
func EncodeTerminalFrame(op TerminalStreamOpcode, slot uint8, payload []byte) []byte {
	out := make([]byte, 2+len(payload))
	out[0] = byte(op)
	out[1] = slot
	copy(out[2:], payload)
	return out
}

// DecodeTerminalFrame decodes a binary terminal frame.
func DecodeTerminalFrame(raw []byte) (TerminalStreamFrame, error) {
	if len(raw) < 2 {
		return TerminalStreamFrame{}, errors.New("terminal frame too short")
	}
	op := TerminalStreamOpcode(raw[0])
	if op < TerminalOpOutput || op > TerminalOpReplayEnd {
		return TerminalStreamFrame{}, errors.New("unknown terminal opcode")
	}
	payload := make([]byte, len(raw)-2)
	copy(payload, raw[2:])
	return TerminalStreamFrame{
		Opcode:  op,
		Slot:    raw[1],
		Payload: payload,
	}, nil
}

// EncodeTerminalResize encodes a resize frame payload.
func EncodeTerminalResize(slot uint8, rows, cols int, intent string) ([]byte, error) {
	b, err := json.Marshal(TerminalResizePayload{Rows: rows, Cols: cols, Intent: intent})
	if err != nil {
		return nil, err
	}
	return EncodeTerminalFrame(TerminalOpResize, slot, b), nil
}

// DecodeTerminalResize decodes a resize frame payload.
func DecodeTerminalResize(payload []byte) (TerminalResizePayload, error) {
	var p TerminalResizePayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return p, err
	}
	if p.Rows <= 0 || p.Cols <= 0 {
		return p, errors.New("invalid terminal dimensions")
	}
	return p, nil
}

// FileTransferFrame is [opcode:1][streamID:4 big-endian][payload...].
type FileTransferFrame struct {
	Opcode   FileTransferOpcode
	StreamID uint32
	Payload  []byte
}

// FileBeginMeta is JSON-encoded in FileOpBegin.
type FileBeginMeta struct {
	Cwd       string `json:"cwd,omitempty"`
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	MimeType  string `json:"mimeType,omitempty"`
	Direction string `json:"direction,omitempty"` // "upload" (default) or "download"
	// MoveID uploads Path as a part of a session move package into the daemon's staging area instead of Cwd; SHA256 is the part's digest, checked when the upload ends.
	MoveID string `json:"moveId,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	// Blob downloads the version of Path with this git blob id (CheckoutDiffFile.OldBlob or NewBlob) instead of the file as it is now.
	Blob string `json:"blob,omitempty"`
	// Length downloads that many bytes of Path from Offset on, at most MaxFileDownloadBytes and fewer at the end of the file. The daemon's begin frame then carries the size of the whole file. Hosts that know it advertise ServerFeatures.FileRanges; others send the whole file.
	Offset int64 `json:"offset,omitempty"`
	Length int64 `json:"length,omitempty"`
	// MirrorPackage downloads Path as a part of the workspace mirror package with this ID (WorkspaceMirrorPackage.PackageID) instead of a file under Cwd.
	MirrorPackage string `json:"mirrorPackage,omitempty"`
	// Picture downloads the picture with this ID that a tool returned in the session SessionID (ToolPicture.ID) instead of a file under Cwd. MaxSide makes one with a longer side smaller, for a thumbnail.
	Picture   string `json:"picture,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	MaxSide   int    `json:"maxSide,omitempty"`
	// Save makes an upload a versioned write, as file.save.request is for text: the file is replaced only while it still matches ExpectedRevision (empty requires it to be absent), and the daemon's end frame carries a FileSaveResult. Hosts that know it advertise ServerFeatures.SaveFileData; others overwrite the file.
	Save             bool   `json:"save,omitempty"`
	ExpectedRevision string `json:"expectedRevision,omitempty"`
	// Add makes an upload a new entry of the workspace that takes nothing away: when Path is taken it gets the next free name, "notes (2).txt", and the daemon's end frame carries a FileAddResult. It may have MaxFileAddBytes. Folder adds an empty folder, and Executable a file that can be run. Hosts that know it advertise ServerFeatures.AddFiles; others overwrite the file.
	Add        bool `json:"add,omitempty"`
	Folder     bool `json:"folder,omitempty"`
	Executable bool `json:"executable,omitempty"`
}

// FileAddResult names what an upload with FileBeginMeta.Add made, relative to the workspace.
type FileAddResult struct {
	Path string `json:"path"`
}

// MaxFileAddBytes caps a single file added to a workspace. The daemon writes it as it arrives, so it is not held in memory.
const MaxFileAddBytes = 512 << 20

// IsImagePath reports whether path names an image whose content is not text. An SVG is text, and its diff shows as such.
func IsImagePath(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico":
		return true
	}
	return false
}

// MaxFileDownloadBytes caps a single workspace file download.
const MaxFileDownloadBytes = 16 << 20

// FileTransferChunkSize is 256 KiB per Paseo's architecture spec.
const FileTransferChunkSize = 256 * 1024

// EncodeFileTransferFrame encodes a binary file transfer frame.
func EncodeFileTransferFrame(op FileTransferOpcode, streamID uint32, payload []byte) []byte {
	out := make([]byte, 5+len(payload))
	out[0] = byte(op)
	binary.BigEndian.PutUint32(out[1:5], streamID)
	copy(out[5:], payload)
	return out
}

// DecodeFileTransferFrame decodes a binary file transfer frame.
func DecodeFileTransferFrame(raw []byte) (FileTransferFrame, error) {
	if len(raw) < 5 {
		return FileTransferFrame{}, errors.New("file transfer frame too short")
	}
	op := FileTransferOpcode(raw[0])
	if op < FileOpBegin || op > FileOpError {
		return FileTransferFrame{}, errors.New("unknown file transfer opcode")
	}
	payload := make([]byte, len(raw)-5)
	copy(payload, raw[5:])
	return FileTransferFrame{
		Opcode:   op,
		StreamID: binary.BigEndian.Uint32(raw[1:5]),
		Payload:  payload,
	}, nil
}
