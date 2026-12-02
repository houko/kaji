//go:build unix && !ios && !android

package terminal

import (
	"os"
	"os/exec"

	"github.com/creack/pty"
)

func startPTY(shell string, args []string, cwd string, env []string, rows, cols int) (*ptyProcess, error) {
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
		return nil, err
	}
	return &ptyProcess{
		Shell: cmd.Path,
		RW:    ptmx,
		Resize: func(r, c int) error {
			if r <= 0 || c <= 0 {
				return nil
			}
			return pty.Setsize(ptmx, &pty.Winsize{Rows: uint16(r), Cols: uint16(c)})
		},
		Wait: func() int {
			if err := cmd.Wait(); err != nil {
				if ee, ok := err.(*exec.ExitError); ok {
					return ee.ExitCode()
				}
				return 1
			}
			return 0
		},
		Kill: func() error {
			if cmd.Process != nil {
				return cmd.Process.Kill()
			}
			return nil
		},
	}, nil
}
