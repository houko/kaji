//go:build !js

package worktree

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
	"unsafe"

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
	chunk := string(p)
	w.mu.Lock()
	w.acc.Append(chunk)
	w.mu.Unlock()
	w.emit(Event{Type: EventOutput, Chunk: chunk})
	return len(p), nil
}

// Accumulator keeps the first and last bytes of a stream within MaxCommandOutputBytes, Paseo's middle-truncation accumulator.
type Accumulator struct {
	head      []byte
	tail      []byte // circular buffer of size tailBudget once truncated
	tailHead  int
	tailLen   int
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

// Append adds a chunk of output in O(len(chunk)) time without periodic tail compactions.
func (a *Accumulator) Append(chunk string) {
	if chunk == "" {
		return
	}
	headBudget, tailBudget := headTailBudgets(MaxCommandOutputBytes)
	if !a.truncated {
		need := len(a.head) + len(chunk)
		if need <= MaxCommandOutputBytes {
			if cap(a.head) < need && need > MaxCommandOutputBytes/2 {
				buf := make([]byte, len(a.head), MaxCommandOutputBytes)
				copy(buf, a.head)
				a.head = buf
			}
			a.head = append(a.head, chunk...)
			return
		}
		// Transition once from un-truncated to head + fixed-size circular tail without doubling a.head.
		oldHead := a.head
		var head []byte
		if len(oldHead) >= headBudget {
			headEnd := headBytesLen(oldHead, headBudget)
			if cap(oldHead) <= MaxCommandOutputBytes {
				head = oldHead[:headEnd]
			} else {
				head = make([]byte, headEnd)
				copy(head, oldHead[:headEnd])
			}
		} else {
			head = make([]byte, headBudget)
			n := copy(head, oldHead)
			copy(head[n:], chunk[:headBudget-n])
			head = head[:headBytesLen(head, headBudget)]
		}
		if tailBudget > 0 {
			a.tail = make([]byte, tailBudget)
			if len(chunk) >= tailBudget {
				copy(a.tail, chunk[len(chunk)-tailBudget:])
			} else {
				fromHead := tailBudget - len(chunk)
				copy(a.tail, oldHead[len(oldHead)-fromHead:])
				copy(a.tail[fromHead:], chunk)
			}
			a.tailHead = 0
			a.tailLen = tailBudget
		}
		a.head = head
		a.truncated = true
		return
	}
	if tailBudget == 0 {
		return
	}
	if len(chunk) >= tailBudget {
		copy(a.tail, chunk[len(chunk)-tailBudget:])
		a.tailHead = 0
		a.tailLen = tailBudget
		return
	}
	first := min(len(chunk), tailBudget-a.tailHead)
	copy(a.tail[a.tailHead:], chunk[:first])
	if rem := len(chunk) - first; rem > 0 {
		copy(a.tail, chunk[first:])
	}
	a.tailHead += len(chunk)
	if a.tailHead >= tailBudget {
		a.tailHead -= tailBudget
	}
}

// Truncated reports whether output was dropped from the middle.
func (a *Accumulator) Truncated() bool { return a.truncated }

// String renders the retained output with the truncation marker when needed.
func (a *Accumulator) String() string {
	if !a.truncated {
		return string(a.head)
	}
	p1 := a.tail[a.tailHead:]
	p2 := a.tail[:a.tailHead]
	skip := 0
	for skip < a.tailLen {
		var c byte
		if skip < len(p1) {
			c = p1[skip]
		} else {
			c = p2[skip-len(p1)]
		}
		if utf8.RuneStart(c) {
			break
		}
		skip++
	}
	if skip >= len(p1) {
		p2 = p2[skip-len(p1):]
		p1 = nil
	} else {
		p1 = p1[skip:]
	}
	var b strings.Builder
	b.Grow(len(a.head) + len(truncationMarker) + len(p1) + len(p2))
	b.Write(a.head)
	b.WriteString(truncationMarker)
	b.Write(p1)
	b.Write(p2)
	return b.String()
}

// headBytesLen returns the largest byte length <= n that does not split a UTF-8 sequence.
func headBytesLen(b []byte, n int) int {
	if len(b) <= n {
		return len(b)
	}
	for n > 0 && !utf8.RuneStart(b[n]) {
		n--
	}
	return n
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

const crScratchMaxPoolCap = 256 * 1024

var crScratchPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 8*1024)
		return &b
	},
}

// ProcessCarriageReturns renders progress bars that redraw a line with \r as their final state, like Paseo's processCarriageReturns.
func ProcessCarriageReturns(text string) string {
	if strings.IndexByte(text, '\r') < 0 {
		return text
	}
	bp := crScratchPool.Get().(*[]byte)
	out := (*bp)[:0]
	defer func() {
		if cap(out) <= crScratchMaxPoolCap {
			*bp = out[:0]
			crScratchPool.Put(bp)
		} else if cap(*bp) <= crScratchMaxPoolCap {
			*bp = (*bp)[:0]
			crScratchPool.Put(bp)
		}
	}()

	allASCII := isASCIIString(text)
	var asciiStack [256]byte
	asciiBuf := asciiStack[:0]
	var runeBuf []rune
	for len(text) > 0 {
		var line string
		hasNL := false
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			line = text[:nl]
			text = text[nl+1:]
			hasNL = true
		} else {
			line = text
			text = ""
		}
		if len(line) > 0 && line[len(line)-1] == '\r' && hasNL {
			line = line[:len(line)-1]
		}
		lastCR := strings.LastIndexByte(line, '\r')
		if lastCR < 0 {
			out = append(out, line...)
		} else if allASCII || isASCIIString(line) {
			// Scan \r-delimited segments right-to-left: each output column is written at most once,
			// skipping earlier progress frames completely when covered by a later frame.
			seg := line[lastCR+1:]
			written := len(seg)
			if cap(asciiBuf) < written {
				asciiBuf = make([]byte, written)
			} else {
				asciiBuf = asciiBuf[:written]
			}
			copy(asciiBuf, seg)
			end := lastCR
			for end > 0 {
				prevCR := strings.LastIndexByte(line[:end], '\r')
				segStart := prevCR + 1
				segLen := end - segStart
				if segLen > written {
					if cap(asciiBuf) < segLen {
						nb := make([]byte, segLen)
						copy(nb, asciiBuf[:written])
						asciiBuf = nb
					} else {
						asciiBuf = asciiBuf[:segLen]
					}
					copy(asciiBuf[written:segLen], line[segStart+written:end])
					written = segLen
				}
				if prevCR < 0 {
					break
				}
				end = prevCR
			}
			out = append(out, asciiBuf...)
		} else {
			runeBuf = runeBuf[:0]
			cursor := 0
			for _, r := range line {
				if r == '\r' {
					cursor = 0
					continue
				}
				if cursor < len(runeBuf) {
					runeBuf[cursor] = r
				} else {
					runeBuf = append(runeBuf, r)
				}
				cursor++
			}
			for _, r := range runeBuf {
				out = utf8.AppendRune(out, r)
			}
		}
		if hasNL {
			out = append(out, '\n')
		}
	}
	return string(out)
}

func isASCIIString(s string) bool {
	b := unsafe.Slice(unsafe.StringData(s), len(s))
	i := 0
	for i+8 <= len(b) {
		if binary.LittleEndian.Uint64(b[i:i+8])&0x8080808080808080 != 0 {
			return false
		}
		i += 8
	}
	for ; i < len(b); i++ {
		if b[i] >= 0x80 {
			return false
		}
	}
	return true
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
