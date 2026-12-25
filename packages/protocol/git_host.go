package protocol

import (
	"bytes"
	"compress/flate"
	"io"
	"sync"
)

// The git host RPCs run git, git-lfs, gh and glab for one workspace's repository and access its files, for a client that shows a full Git view of a checkout on the daemon's machine. They need the same permission as opening a terminal (workspace.write). The daemon runs only the commands such a view uses, and confines paths to the workspace's repository, its worktrees and temporary directories it made for the client. Daemons that answer them advertise ServerFeatures.GitHost.
const (
	// MsgGitHostRunReq starts a program (GitHostRunRequest) and answers with the first part of its output (GitHostRunPart); while a part is not Done, MsgGitHostReadReq answers with the next one. The program waits while parts are not read, so output of any size needs little memory and never fills the socket.
	//
	// A program does not end with the connection that started it, only on MsgGitHostCancelReq or at the daemon's own limit. A client that lost its connection asks the same daemon again for the answer it misses, on the next one: the same run request does not start the program twice.
	MsgGitHostRunReq     = "git_host.run.request"
	MsgGitHostRunResp    = "git_host.run.response"
	MsgGitHostReadReq    = "git_host.read.request"
	MsgGitHostReadResp   = "git_host.read.response"
	MsgGitHostCancelReq  = "git_host.cancel.request"
	MsgGitHostCancelResp = "git_host.cancel.response"
	MsgGitHostFileReq    = "git_host.file.request"
	MsgGitHostFileResp   = "git_host.file.response"
)

const (
	// GitHostPartBytes is the most output or file content one answer carries.
	GitHostPartBytes = 256 << 10
	// MaxGitHostInputBytes bounds a program's standard input and a written file, which travel in one request.
	MaxGitHostInputBytes = 8 << 20
	// MaxGitHostFileBytes bounds a picture read. Text is bounded by MaxGitHostInputBytes, above which a Git view neither shows nor writes it.
	MaxGitHostFileBytes = 32 << 20
	// MaxGitHostBinaryBytes bounds a read of any other file, of which a Git view shows nothing but still reads the untracked ones on every reload.
	MaxGitHostBinaryBytes = 1 << 20
)

// GitHostRunRequest runs Program in Dir, a path on the daemon's machine. The client picks RunID, so it can cancel a run whose first answer has not come.
type GitHostRunRequest struct {
	WorkspaceID string   `json:"workspaceId"`
	RunID       string   `json:"runId"`
	Program     string   `json:"program"`
	Args        []string `json:"args,omitempty"`
	// Dir is the working directory; empty is the workspace's.
	Dir string `json:"dir,omitempty"`
	// Env holds "KEY=value" entries added to the environment.
	Env   []string `json:"env,omitempty"`
	Stdin []byte   `json:"stdin,omitempty"`
}

// GitHostRunID names a run to read from or cancel.
type GitHostRunID struct {
	RunID string `json:"runId"`
	// Part is how many parts of the output the reader has. The daemon keeps the last one it sent until the next is asked for, as its answer may have been lost with the connection.
	Part int `json:"part,omitempty"`
}

// GitHostRunPart is the next part of a run's output, and how the run ended when Done.
type GitHostRunPart struct {
	Stdout []byte `json:"stdout,omitempty"`
	// Packed means Stdout is compressed; UnpackGitHostOutput restores it.
	Packed   bool   `json:"packed,omitempty"`
	Stderr   []byte `json:"stderr,omitempty"`
	Done     bool   `json:"done,omitempty"`
	ExitCode int    `json:"exitCode,omitempty"`
	// Error is why a run ended without an exit code, such as a program that could not start or a limit it hit.
	Error string `json:"error,omitempty"`
}

// GitHostFileOp is what a GitHostFileRequest does.
type GitHostFileOp string

const (
	GitHostLookPath GitHostFileOp = "look_path"
	GitHostRead     GitHostFileOp = "read"
	GitHostWrite    GitHostFileOp = "write"
	GitHostStat     GitHostFileOp = "stat"
	GitHostLstat    GitHostFileOp = "lstat"
	GitHostReadlink GitHostFileOp = "readlink"
	GitHostMkdirAll GitHostFileOp = "mkdir_all"
	// GitHostMkdirTemp makes a temporary directory named by the pattern in Path. GitHostRemoveAll removes only such directories, and the daemon removes what is left when the client disconnects and no command of it runs any more.
	GitHostMkdirTemp GitHostFileOp = "mkdir_temp"
	GitHostRemoveAll GitHostFileOp = "remove_all"
)

// GitHostFileRequest accesses one file of the workspace's repository. Path is the program's name for GitHostLookPath.
type GitHostFileRequest struct {
	WorkspaceID string        `json:"workspaceId"`
	Op          GitHostFileOp `json:"op"`
	Path        string        `json:"path"`
	// Offset is where a GitHostRead starts.
	Offset int64 `json:"offset,omitempty"`
	// Known is the SHA-256 of the content the client read before. A GitHostRead from the start answers Same instead of sending that content again.
	Known []byte `json:"known,omitempty"`
	Data  []byte `json:"data,omitempty"`
	// Mode holds the permission bits of what is created.
	Mode uint32 `json:"mode,omitempty"`
}

// GitHostFileResponse answers a GitHostFileRequest. A missing file is an answer, not an error, since a Git view probes for files such as MERGE_HEAD all the time.
type GitHostFileResponse struct {
	NotExist bool `json:"notExist,omitempty"`
	// Path is what GitHostLookPath, GitHostReadlink and GitHostMkdirTemp return.
	Path string `json:"path,omitempty"`
	Data []byte `json:"data,omitempty"`
	// Packed means Data is compressed; UnpackGitHostOutput restores it.
	Packed bool `json:"packed,omitempty"`
	// Same means the file still has the content the request's Known names.
	Same bool `json:"same,omitempty"`
	// More means a GitHostRead goes on after Data.
	More bool `json:"more,omitempty"`
	// Mode is the file's fs.FileMode, type bits included.
	Mode uint32 `json:"mode,omitempty"`
	Size int64  `json:"size,omitempty"`
}

var (
	gitHostFlateWriters = sync.Pool{
		New: func() any {
			w, _ := flate.NewWriter(io.Discard, flate.BestSpeed)
			return w
		},
	}
	gitHostFlateReaders sync.Pool
)

// PackGitHostOutput compresses output when that makes it smaller: a history or a diff shrinks to a fraction, which decides how fast it opens over a relay.
func PackGitHostOutput(output []byte) (data []byte, packed bool) {
	if len(output) < 1024 {
		return output, false
	}
	var buf bytes.Buffer
	buf.Grow(len(output) / 2)
	w := gitHostFlateWriters.Get().(*flate.Writer)
	w.Reset(&buf)
	_, writeErr := w.Write(output)
	closeErr := w.Close()
	w.Reset(io.Discard)
	gitHostFlateWriters.Put(w)
	if writeErr != nil || closeErr != nil || buf.Len() >= len(output) {
		return output, false
	}
	return buf.Bytes(), true
}

// UnpackGitHostOutput returns the output PackGitHostOutput packed, at most GitHostPartBytes.
func UnpackGitHostOutput(data []byte, packed bool) ([]byte, error) {
	if !packed {
		return data, nil
	}
	br := bytes.NewReader(data)
	var r io.ReadCloser
	if pooled := gitHostFlateReaders.Get(); pooled != nil {
		r = pooled.(io.ReadCloser)
		if err := r.(flate.Resetter).Reset(br, nil); err != nil {
			r = flate.NewReader(br)
		}
	} else {
		r = flate.NewReader(br)
	}
	var buf bytes.Buffer
	buf.Grow(min(len(data)*3, GitHostPartBytes) + 512)
	_, err := buf.ReadFrom(io.LimitReader(r, GitHostPartBytes))
	_ = r.Close()
	gitHostFlateReaders.Put(r)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
