//go:build !js

package terminal

import (
	"context"
	"path/filepath"
	"regexp"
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

// commandFlag is a shell's flag that runs the command after it, alone or with others as in -lc.
var commandFlag = regexp.MustCompile(`^-[a-z]*c$`)

// Running tells which of the terminals run a program that closing them would end, in the order of ids. A shell that waits for a command does not count, nor does what it runs in the background.
func (m *Manager) Running(ctx context.Context, ids []string) []protocol.RunningTerminal {
	live := m.Processes()
	out := []protocol.RunningTerminal{}
	for _, id := range ids {
		i := slices.IndexFunc(live, func(p TerminalProcess) bool { return p.Info.ID == id })
		if i < 0 {
			continue
		}
		name, running := runningProgram(ctx, int32(live[i].PID))
		// The shell integration also knows of commands the shell runs by itself, such as a loop.
		if running || live[i].Info.CommandRunning {
			out = append(out, protocol.RunningTerminal{TerminalID: id, Name: name})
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
	if len(args) > 1 && slices.ContainsFunc(args[1:], commandFlag.MatchString) {
		return name, true
	}
	children, _ := root.ChildrenWithContext(ctx)
	for _, child := range children {
		if inForeground(ctx, root, child) {
			return programName(ctx, child), true
		}
	}
	return "", false
}

func programName(ctx context.Context, p *process.Process) string {
	name, _ := p.NameWithContext(ctx)
	name = strings.TrimPrefix(filepath.Base(name), "-")
	return strings.TrimSuffix(name, ".exe")
}
