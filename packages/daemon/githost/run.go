//go:build !js

package githost

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// maxRunTime ends a command that never does, above the few minutes a Git view allows a fetch.
	maxRunTime = 15 * time.Minute
	// unreadTime ends a run whose output nobody asks for any more.
	unreadTime = 2 * time.Minute
	// maxOutputBytes and maxStderrBytes bound what one command may write.
	maxOutputBytes = 256 << 20
	maxStderrBytes = 1 << 20
	// killDelay is how long a cancelled command gets to clean up.
	killDelay = 3 * time.Second
	// flushTime gathers output for a moment, so that a command writing line by line does not take a round trip for each.
	flushTime = 15 * time.Millisecond
)

var errTooMuchOutput = errors.New("the command wrote too much output")

// run is a command whose output is read in parts. The command waits while a full part is unread.
type run struct {
	cancel context.CancelFunc

	mu             sync.Mutex
	stdout, stderr bytes.Buffer
	stdoutWritten  int64
	stderrWritten  int64
	done           bool
	code           int
	err            error
	// changed is closed and replaced whenever a reader or the writer may go on.
	changed chan struct{}
	lastUse time.Time
}

func newRun(cancel context.CancelFunc) *run {
	return &run{cancel: cancel, changed: make(chan struct{}), lastUse: time.Now()}
}

// signal wakes everyone waiting; the caller holds mu.
func (r *run) signal() {
	close(r.changed)
	r.changed = make(chan struct{})
}

type stdoutWriter struct {
	r   *run
	ctx context.Context
}

func (w stdoutWriter) Write(p []byte) (int, error) {
	r, total := w.r, 0
	for len(p) > 0 {
		r.mu.Lock()
		if r.stdoutWritten+int64(len(p)) > maxOutputBytes {
			r.err = errTooMuchOutput
			r.mu.Unlock()
			r.cancel()
			return total, errTooMuchOutput
		}
		if n := min(len(p), protocol.GitHostPartBytes-r.stdout.Len()); n > 0 {
			r.stdout.Write(p[:n])
			r.stdoutWritten += int64(n)
			p, total = p[n:], total+n
			r.signal()
			r.mu.Unlock()
			continue
		}
		changed := r.changed
		r.mu.Unlock()
		select {
		case <-changed:
		case <-w.ctx.Done():
			return total, w.ctx.Err()
		}
	}
	return total, nil
}

type stderrWriter struct{ r *run }

// Write keeps the first maxStderrBytes: progress and warnings beyond them say nothing new, and are no reason to stop the command.
func (w stderrWriter) Write(p []byte) (int, error) {
	w.r.mu.Lock()
	defer w.r.mu.Unlock()
	if keep := min(int64(len(p)), maxStderrBytes-w.r.stderrWritten); keep > 0 {
		w.r.stderr.Write(p[:keep])
		w.r.stderrWritten += keep
		w.r.signal()
	}
	return len(p), nil
}

// start runs cmd, which was made with ctx, until it ends.
func (r *run) start(ctx context.Context, cmd *exec.Cmd) {
	cmd.Stdout, cmd.Stderr = stdoutWriter{r, ctx}, stderrWriter{r}
	ownGroup(cmd)
	cmd.WaitDelay = killDelay
	err := cmd.Run()
	if ctx.Err() != nil {
		killGroup(cmd)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.done = true
	exit, exited := errors.AsType[*exec.ExitError](err)
	switch {
	case r.err != nil:
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		r.err = errors.New("the command took too long")
	case ctx.Err() != nil:
		r.err = errors.New("the command was cancelled")
	case exited && exit.Exited():
		r.code = exit.ExitCode()
	// A background process that a hook left holding the output is not the command's failure.
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		r.err = err
	}
	r.signal()
}

// next waits for more output or the command's end and returns it.
func (r *run) next(ctx context.Context) (protocol.GitHostRunPart, error) {
	var flush <-chan time.Time
	flushed := false
	for {
		r.mu.Lock()
		r.lastUse = time.Now()
		pending := r.stdout.Len() > 0 || r.stderr.Len() > 0
		if r.done || r.stdout.Len() >= protocol.GitHostPartBytes || pending && flushed {
			part := protocol.GitHostRunPart{Done: r.done, ExitCode: r.code, Stderr: bytes.Clone(r.stderr.Bytes())}
			if r.err != nil && r.done {
				part.Error = r.err.Error()
			}
			part.Stdout, part.Packed = protocol.PackGitHostOutput(bytes.Clone(r.stdout.Bytes()))
			r.stdout.Reset()
			r.stderr.Reset()
			r.signal()
			r.mu.Unlock()
			return part, nil
		}
		changed := r.changed
		r.mu.Unlock()
		if pending && flush == nil {
			flush = time.After(flushTime)
		}
		select {
		case <-changed:
		case <-flush:
			flushed = true
		case <-ctx.Done():
			return protocol.GitHostRunPart{}, ctx.Err()
		}
	}
}

// unread reports whether nobody has asked for the run's output for unreadTime although some is waiting or the run has ended.
func (r *run) unread(now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return now.Sub(r.lastUse) > unreadTime && (r.done || r.stdout.Len() > 0 || r.stderr.Len() > 0)
}
