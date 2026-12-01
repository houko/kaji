//go:build unix && !ios && !android

package terminal

import (
	"io"
	"os"
	"os/exec"

	"github.com/creack/pty"
)

type ptyHandle struct {
	file *os.File
	cmd  *exec.Cmd
}

func startPTY(shell string, args []string, cwd string, env []string, rows, cols int) (io.ReadWriteCloser, *exec.Cmd, func(rows, cols int) error, error) {
	if shell == "" {
		shell = os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/zsh"
			if _, err := os.Stat(shell); err != nil {
				shell = "/bin/sh"
			}
		}
	}
	if len(args) == 0 && (shell == "/bin/zsh" || shell == "/bin/bash" || shell == "/usr/bin/zsh" || shell == "/usr/bin/bash") {
		args = []string{"-l"}
	}
	cmd := exec.Command(shell, args...)
	cmd.Dir = cwd
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	} else {
		cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	}
	winSize := &pty.Winsize{Rows: uint16(max(rows, 24)), Cols: uint16(max(cols, 80))}
	ptmx, err := pty.StartWithSize(cmd, winSize)
	if err != nil {
		return nil, nil, nil, err
	}
	resize := func(r, c int) error {
		if r <= 0 || c <= 0 {
			return nil
		}
		return pty.Setsize(ptmx, &pty.Winsize{Rows: uint16(r), Cols: uint16(c)})
	}
	return ptmx, cmd, resize, nil
}
