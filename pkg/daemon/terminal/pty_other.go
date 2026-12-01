//go:build (!unix || ios || android) && !js

package terminal

import (
	"errors"
	"io"
	"os/exec"
)

func startPTY(shell string, args []string, cwd string, env []string, rows, cols int) (io.ReadWriteCloser, *exec.Cmd, func(rows, cols int) error, error) {
	return nil, nil, nil, errors.New("local PTY is not supported on this platform")
}
