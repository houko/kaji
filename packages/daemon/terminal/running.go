//go:build !js

package terminal

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/shirou/gopsutil/v4/process"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// shells are the programs that a terminal can be closed on without losing anything while they wait for a command.
var shells = map[string]bool{
	"sh": true, "ash": true, "bash": true, "csh": true, "dash": true, "elvish": true, "fish": true, "ksh": true, "nu": true, "tcsh": true, "xonsh": true, "zsh": true,
	"cmd": true, "powershell": true, "pwsh": true,
}

// isCommandFlag reports whether arg matches ^-[a-z]*c$ (a shell flag running the command after it, alone or combined as in -lc).
func isCommandFlag(arg string) bool {
	if len(arg) < 2 || arg[0] != '-' || arg[len(arg)-1] != 'c' {
		return false
	}
	for i := 1; i < len(arg)-1; i++ {
		if arg[i] < 'a' || arg[i] > 'z' {
			return false
		}
	}
	return true
}

// Running tells which of the terminals run a program that closing them would end, in the order of ids. A shell that waits for a command does not count, nor does what it runs in the background.
func (m *Manager) Running(ctx context.Context, ids []string) []protocol.RunningTerminal {
	out := []protocol.RunningTerminal{}
	if len(ids) == 0 {
		return out
	}
	type target struct {
		id             string
		pid            int32
		commandRunning bool
	}
	var targetsBuf [16]target
	targets := targetsBuf[:0]
	if len(ids) > len(targetsBuf) {
		targets = make([]target, 0, len(ids))
	}
	m.mu.RLock()
	for _, id := range ids {
		s, ok := m.sessions[id]
		if !ok {
			continue
		}
		s.mu.Lock()
		active := !s.closed && s.proc != nil && s.proc.PID > 0
		if active {
			targets = append(targets, target{
				id:             id,
				pid:            int32(s.proc.PID),
				commandRunning: s.info.CommandRunning,
			})
		}
		s.mu.Unlock()
	}
	m.mu.RUnlock()

	for _, t := range targets {
		name, running := runningProgram(ctx, t.pid)
		// The shell integration also knows of commands the shell runs by itself, such as a loop.
		if running || t.commandRunning {
			out = append(out, protocol.RunningTerminal{TerminalID: t.id, Name: name})
		}
	}
	return out
}

// runningProgram is the program in the foreground of the terminal whose first process is pid.
func runningProgram(ctx context.Context, pid int32) (name string, running bool) {
	root, err := process.NewProcessWithContext(ctx, pid)
	if err != nil {
		return "", false
	}
	name = programName(ctx, root)
	if !shells[strings.ToLower(name)] {
		return name, true
	}
	args, _ := root.CmdlineSliceWithContext(ctx)
	if len(args) > 1 && slices.ContainsFunc(args[1:], isCommandFlag) {
		return name, true
	}
	children, _ := root.ChildrenWithContext(ctx)
	if child := findForegroundChild(ctx, root, children); child != nil {
		return programName(ctx, child), true
	}
	return "", false
}

func programName(ctx context.Context, p *process.Process) string {
	name, _ := p.NameWithContext(ctx)
	name = strings.TrimPrefix(filepath.Base(name), "-")
	return strings.TrimSuffix(name, ".exe")
}
