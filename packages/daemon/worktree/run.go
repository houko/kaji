//go:build !js

package worktree

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// MaxCommandOutputBytes caps each command's retained log; longer output keeps its head and tail (Paseo MAX_WORKTREE_SETUP_COMMAND_OUTPUT_BYTES).
const MaxCommandOutputBytes = 64 * 1024

const truncationMarker = "\n...<output truncated in the middle>...\n"

// EventType distinguishes progress events emitted while lifecycle commands run.
type EventType string

const (
	EventCommandStarted   EventType = "command_started"
	EventOutput           EventType = "output"
	EventCommandCompleted EventType = "command_completed"
)

// Event reports progress of one command (Index is 1-based).
type Event struct {
	Type     EventType
	Index    int
	Total    int
	Command  string
	Cwd      string
	Chunk    string
	ExitCode *int
	Duration time.Duration
}

// CommandResult is the outcome of one lifecycle command. ExitCode is nil when it could not start or was killed.
type CommandResult struct {
	Command  string
	Cwd      string
	Output   string
	ExitCode *int
	Duration time.Duration
}

// RunOptions configures a sequential lifecycle command run.
type RunOptions struct {
	Commands []string
	Cwd      string
	Env      map[string]string
	OnEvent  func(Event)
}

// CommandError reports the first failing command; Results holds every command that ran, including the failed one.
type CommandError struct {
	Command string
	Reason  string
	Results []CommandResult
}

func (e *CommandError) Error() string {
	if e.Reason == "" {
		return "command failed: " + e.Command
	}
	return "command failed: " + e.Command + "\n" + e.Reason
}

// Run executes commands one by one in Cwd through the platform shell and stops at the first failure, like Paseo's runWorktreeSetupCommands. Cancelling ctx kills the running command's process group.
func Run(ctx context.Context, opts RunOptions) ([]CommandResult, error) {
	var results []CommandResult
	env := os.Environ()
	for k, v := range opts.Env {
		if k != "" {
			env = append(env, k+"="+v)
		}
	}
	for i, command := range opts.Commands {
		if err := ctx.Err(); err != nil {
			return results, &CommandError{Command: command, Reason: "canceled before start", Results: results}
		}
		res := runOne(ctx, command, opts.Cwd, env, i+1, len(opts.Commands), opts.OnEvent)
		results = append(results, res)
		if res.ExitCode == nil || *res.ExitCode != 0 {
			reason := strings.TrimSpace(tailBytes(res.Output, 4096))
			if ctx.Err() != nil {
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					reason = "timed out"
				} else {
					reason = "canceled"
				}
			}
			return results, &CommandError{Command: command, Reason: reason, Results: results}
		}
	}
	return results, nil
}

func runOne(ctx context.Context, command, cwd string, env []string, index, total int, onEvent func(Event)) CommandResult {
	emit := func(ev Event) {
		if onEvent != nil {
			ev.Index, ev.Total, ev.Command, ev.Cwd = index, total, command, cwd
			onEvent(ev)
		}
	}
	emit(Event{Type: EventCommandStarted})
	start := time.Now()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}
	cmd.Dir = cwd
	cmd.Env = env
	configureProcessGroup(cmd)
	// Grandchildren that keep the pipes open must not hang Wait after the shell exits or is killed.
	cmd.WaitDelay = 2 * time.Second
	acc := &Accumulator{}
	w := &eventWriter{acc: acc, emit: emit}
	cmd.Stdout = w
	cmd.Stderr = w
	err := cmd.Run()
	res := CommandResult{Command: command, Cwd: cwd, Duration: time.Since(start)}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		code := 0
		res.ExitCode = &code
	case errors.As(err, &exitErr) && exitErr.ExitCode() >= 0 && ctx.Err() == nil:
		code := exitErr.ExitCode()
		res.ExitCode = &code
	default:
		if ctx.Err() == nil {
			w.Write([]byte(err.Error()))
		}
	}
	res.Output = acc.String()
	emit(Event{Type: EventCommandCompleted, ExitCode: res.ExitCode, Duration: res.Duration})
	return res
}

type eventWriter struct {
	mu   sync.Mutex
	acc  *Accumulator
	emit func(Event)
}

func (w *eventWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.acc.Append(string(p))
	w.mu.Unlock()
	w.emit(Event{Type: EventOutput, Chunk: string(p)})
	return len(p), nil
}

// Accumulator keeps the first and last bytes of a stream within MaxCommandOutputBytes, Paseo's middle-truncation accumulator.
type Accumulator struct {
	head      string
	tail      string
	truncated bool
}

func headTailBudgets(max int) (int, int) {
	avail := max - len(truncationMarker)
	if avail < 0 {
		avail = 0
	}
	head := avail / 2
	return head, avail - head
}

// Append adds a chunk of output.
func (a *Accumulator) Append(chunk string) {
	if chunk == "" {
		return
	}
	headBudget, tailBudget := headTailBudgets(MaxCommandOutputBytes)
	if !a.truncated {
		combined := a.head + chunk
		if len(combined) <= MaxCommandOutputBytes {
			a.head = combined
			return
		}
		a.head = headBytes(combined, headBudget)
		a.tail = tailBytes(combined, tailBudget)
		a.truncated = true
		return
	}
	a.tail = tailBytes(a.tail+chunk, tailBudget)
}

// Truncated reports whether output was dropped from the middle.
func (a *Accumulator) Truncated() bool { return a.truncated }

// String renders the retained output with the truncation marker when needed.
func (a *Accumulator) String() string {
	if !a.truncated {
		return a.head
	}
	return a.head + truncationMarker + a.tail
}

// headBytes cuts s to at most n bytes without splitting a UTF-8 sequence.
func headBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// tailBytes keeps at most the last n bytes of s without splitting a UTF-8 sequence.
func tailBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := len(s) - n
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return s[i:]
}

// ProcessCarriageReturns renders progress bars that redraw a line with \r as their final state, like Paseo's processCarriageReturns.
func ProcessCarriageReturns(text string) string {
	if !strings.Contains(text, "\r") {
		return text
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if !strings.Contains(line, "\r") {
			continue
		}
		var buf []rune
		cursor := 0
		for _, r := range line {
			if r == '\r' {
				cursor = 0
				continue
			}
			if cursor < len(buf) {
				buf[cursor] = r
			} else {
				buf = append(buf, r)
			}
			cursor++
		}
		lines[i] = string(buf)
	}
	return strings.Join(lines, "\n")
}

// Progress accumulates setup events into the protocol snapshot detail.
type Progress struct {
	mu           sync.Mutex
	worktreePath string
	branch       string
	commands     map[int]*progressCommand
	order        []int
	shared       []protocol.WorktreeSharedDirectory
}

type progressCommand struct {
	cmd protocol.WorktreeSetupCommand
	acc Accumulator
}

// NewProgress starts an empty progress record for a worktree.
func NewProgress(worktreePath, branch string) *Progress {
	return &Progress{worktreePath: worktreePath, branch: branch, commands: make(map[int]*progressCommand)}
}

// Apply folds one event into the progress record.
func (p *Progress) Apply(ev Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pc, ok := p.commands[ev.Index]
	if !ok {
		pc = &progressCommand{cmd: protocol.WorktreeSetupCommand{Index: ev.Index, Command: ev.Command, Cwd: ev.Cwd, Status: protocol.SetupCommandRunning}}
		p.commands[ev.Index] = pc
		p.order = append(p.order, ev.Index)
	}
	switch ev.Type {
	case EventOutput:
		pc.acc.Append(ev.Chunk)
	case EventCommandCompleted:
		pc.cmd.ExitCode = ev.ExitCode
		pc.cmd.DurationMs = ev.Duration.Milliseconds()
		if ev.ExitCode != nil && *ev.ExitCode == 0 {
			pc.cmd.Status = protocol.SetupCommandCompleted
		} else {
			pc.cmd.Status = protocol.SetupCommandFailed
		}
	}
}

// SetSharedDirectories records how the worktree's shared directories were linked.
func (p *Progress) SetSharedDirectories(dirs []protocol.WorktreeSharedDirectory) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.shared = append([]protocol.WorktreeSharedDirectory(nil), dirs...)
}

// Detail renders the current state as Paseo's worktree_setup detail.
func (p *Progress) Detail() protocol.WorktreeSetupDetail {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := protocol.WorktreeSetupDetail{
		Type:         "worktree_setup",
		WorktreePath: p.worktreePath,
		BranchName:   p.branch,
		Commands:     make([]protocol.WorktreeSetupCommand, 0, len(p.order)),
	}
	if len(p.shared) > 0 {
		d.SharedDirectories = append([]protocol.WorktreeSharedDirectory(nil), p.shared...)
	}
	for _, idx := range p.order {
		pc := p.commands[idx]
		c := pc.cmd
		c.Log = ProcessCarriageReturns(pc.acc.String())
		if pc.acc.Truncated() {
			d.Truncated = true
		}
		d.Commands = append(d.Commands, c)
	}
	return d
}
