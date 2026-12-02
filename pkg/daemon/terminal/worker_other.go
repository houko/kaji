//go:build (!unix || ios || android) && !js

package terminal

import (
	"errors"

	"github.com/yldm/kaji/pkg/protocol"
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

func spawnDetachedWorker(workerBin string, workerBaseArgs []string, stateDir string, info protocol.TerminalInfo, args, env []string) (*ptyProcess, error) {
	return nil, errors.New("detached PTY worker is not supported on this platform")
}

// RestoreDetached is a no-op on non-Unix platforms.
func (m *Manager) RestoreDetached() int {
	return 0
}
