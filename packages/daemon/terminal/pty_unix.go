//go:build unix && !ios && !android

package terminal

import (
	"os"
	"os/exec"

	"github.com/creack/pty"
)

// resolveDefaultShell returns the shell a terminal without a profile shell runs: $SHELL, else zsh, else sh.
func resolveDefaultShell() string {
	if shell := os.Getenv("SHELL"); shell != "" {
		return shell
	}
	if _, err := os.Stat("/bin/zsh"); err == nil {
		return "/bin/zsh"
	}
	return "/bin/sh"
}

func startPTY(shell string, args []string, cwd string, env []string, rows, cols int) (*ptyProcess, error) {
	if shell == "" {
		shell = resolveDefaultShell()
	}
	if len(args) == 0 && (shell == "/bin/zsh" || shell == "/bin/bash" || shell == "/usr/bin/zsh" || shell == "/usr/bin/bash") {
		args = []string{"-l"}
	}
	cmd := exec.Command(shell, args...)
	cmd.Dir = cwd
	// TERM and COLORTERM come before the caller's env so a profile can still override them.
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")
	cmd.Env = append(cmd.Env, env...)
	winSize := &pty.Winsize{Rows: uint16(max(rows, 24)), Cols: uint16(max(cols, 80))}
	ptmx, err := pty.StartWithSize(cmd, winSize)
	if err != nil {
		return nil, err
	}
	return &ptyProcess{
		Shell: cmd.Path,
		RW:    queueInput(ptmx),
		PID:   cmd.Process.Pid,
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
