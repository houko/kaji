//go:build (!unix || ios || android) && !js

package terminal

import (
	"errors"

	"github.com/yldm-ai/kaji/packages/daemon/workerlink"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// WorkerOptions configures a detached PTY worker process (Unix only).
type WorkerOptions struct {
	SocketPath string
	MetaPath   string
	Shell      string
	Args       []string
	Cwd        string
	Env        []string
	Rows       int
	Cols       int
}

func RunWorker(opts WorkerOptions) error {
	return errors.New("detached PTY worker is only supported on Unix desktop/server targets")
}

// workerState is what a restarted daemon needs of a detached terminal (Unix only).
type workerState struct {
	Token       string `json:"token,omitempty"`
	ManualTitle bool   `json:"manualTitle,omitempty"`
}

type workerMeta struct {
	Info protocol.TerminalInfo `json:"info"`
	workerState
}

// updateWorkerMeta is a no-op without detached workers.
func updateWorkerMeta(string, func(*workerMeta)) {}

func spawnDetachedWorker(link workerlink.Dialer, workerBin string, workerBaseArgs []string, stateDir string, info protocol.TerminalInfo, args, env []string, state workerState) (*ptyProcess, error) {
	return nil, errors.New("detached PTY worker is not supported on this platform")
}

// RestoreDetached is a no-op on non-Unix platforms.
func (m *Manager) RestoreDetached() int {
	return 0
}
