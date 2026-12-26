//go:build !js

package deploy

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// partBytes is about how much one answer carries. Logs wait while that much is unread.
	partBytes = 256 << 10
	// flushTime gathers what happens for a moment, so that an app that prints a lot does not take a round trip for each line.
	flushTime = 50 * time.Millisecond
	// maxHistory is about how many events of an apply are kept for the clients that follow it later. A rollout can report for hours.
	maxHistory = 1000
	// maxUnread is about how much of an apply waits for a client that is away, as a release command can print without an end.
	maxUnread = 4 << 20
)

// Tests shorten these.
var (
	// pollTime is how long a reader waits for something to happen before its answer is empty, which tells it that the daemon is there.
	pollTime = 25 * time.Second
	// unreadTime is how long logs go on without a reader. It leaves a client time to connect again.
	unreadTime = 2 * time.Minute
)

var (
	errNotRunning = errors.New("the daemon does not know this run any more")
	errUnread     = errors.New("nobody read the logs")
	errStopped    = &protocol.DeployError{Code: protocol.DeployErrCanceled, Message: "stopped; changes already made stay, and the platform may go on with the rollout"}
)

// run is an apply, a client that follows one or logs, read in parts.
type run struct {
	id string
	// request is what started it. The same one again is answered from the run, and another one with its ID is refused.
	request any
	// title names an apply for a person; it is "" for logs, which end without a reader.
	title  string
	ctx    context.Context
	cancel context.CancelCauseFunc

	mu     sync.Mutex
	events []protocol.DeployEvent
	lines  []protocol.DeployLogLine
	size   int
	done   bool
	err    *protocol.DeployError
	// sent counts the parts answered, and last is the newest of them.
	sent int
	last protocol.DeployPart
	// changed is closed and replaced whenever a waiting reader or writer may go on.
	changed   chan struct{}
	hasWaiter bool
	// readers wait for a part. Without one, unread ends logs.
	readers int
	unread  *time.Timer

	// The rest is only for the run that makes an apply. place and apply say what it is.
	place place
	apply protocol.DeployApply
	// history is what happened so far, and followers are the runs that also get what happens next.
	history   []protocol.DeployEvent
	followers []*run
}

func (s *Service) newRun(id, title string, request any) *run {
	r := &run{id: id, title: title, request: request, changed: make(chan struct{})}
	r.ctx, r.cancel = context.WithCancelCause(s.ctx)
	if title == "" {
		r.unread = time.AfterFunc(unreadTime, func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.readers == 0 {
				r.cancel(errUnread)
			}
		})
	}
	return r
}

// signal wakes everyone waiting; the caller holds mu.
func (r *run) signal() {
	if !r.hasWaiter {
		return
	}
	close(r.changed)
	r.changed = make(chan struct{})
	r.hasWaiter = false
}

func (r *run) event(e protocol.DeployEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	r.size += eventSize(e)
	if r.size > maxUnread {
		// The oldest go, and half of it at once, so that this is not done for every line. What was done has to stay.
		r.events = slices.DeleteFunc(r.events, func(e protocol.DeployEvent) bool {
			drop := r.size > maxUnread/2 && !e.Done && !e.Undone
			if drop {
				r.size -= eventSize(e)
			}
			return drop
		})
	}
	r.signal()
	if r.apply.RunID == "" {
		return
	}
	r.history = append(r.history, e)
	if len(r.history) > maxHistory {
		// What was done has to stay, as a client shows the progress by it.
		if i := slices.IndexFunc(r.history, func(e protocol.DeployEvent) bool { return !e.Done && !e.Undone }); i >= 0 {
			r.history = slices.Delete(r.history, i, i+1)
		}
	}
	for _, f := range r.followers {
		f.event(e)
	}
}

// follow gives f everything that happened in this apply and what happens from now on.
func (r *run) follow(f *run) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.history {
		f.event(e)
	}
	if r.done {
		f.end(r.err)
		f.cancel(nil)
		return
	}
	r.followers = append(r.followers, f)
}

func (r *run) unfollow(f *run) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.followers = slices.DeleteFunc(r.followers, func(other *run) bool { return other == f })
}

// line adds a line once there is room for it. It returns false if the run ended first.
func (r *run) line(l protocol.DeployLogLine) bool {
	for {
		r.mu.Lock()
		if r.size < partBytes {
			if r.lines == nil {
				r.lines = make([]protocol.DeployLogLine, 0, 256)
			}
			r.lines = append(r.lines, l)
			r.size += lineSize(l)
			r.signal()
			r.mu.Unlock()
			return true
		}
		r.hasWaiter = true
		changed := r.changed
		r.mu.Unlock()
		select {
		case <-changed:
		case <-r.ctx.Done():
			return false
		}
	}
}

// end lets the readers know how the run ended. Only the first call counts.
func (r *run) end(err *protocol.DeployError) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return
	}
	r.done, r.err = true, err
	for _, f := range r.followers {
		f.end(err)
		f.cancel(nil)
	}
	r.followers = nil
	if r.unread != nil {
		r.unread.Stop()
	}
	r.signal()
}

// The sizes count what JSON puts around an entry, too.
func eventSize(e protocol.DeployEvent) int  { return len(e.Message) + 100 }
func lineSize(l protocol.DeployLogLine) int { return len(l.Text) + len(l.Instance) + 80 }

// take removes the next part from what is waiting; the caller holds mu.
func (r *run) take() protocol.DeployPart {
	var part protocol.DeployPart
	size, events, lines := 0, 0, 0
	for ; events < len(r.events) && size < partBytes; events++ {
		size += eventSize(r.events[events])
	}
	for ; lines < len(r.lines) && size < partBytes; lines++ {
		size += lineSize(r.lines[lines])
	}
	part.Events, r.events = r.events[:events:events], r.events[events:]
	part.Lines, r.lines = r.lines[:lines:lines], r.lines[lines:]
	r.size -= size
	if part.Done = r.done && len(r.events)+len(r.lines) == 0; part.Done {
		part.Error = r.err
	}
	return part
}

// next waits for something to happen or the run's end and returns it as the part of that number. The part answered last is answered again, as the connection may have been lost with it on the way.
func (r *run) next(ctx context.Context, number int) (protocol.DeployPart, error) {
	r.mu.Lock()
	r.readers++
	if r.unread != nil {
		r.unread.Stop()
	}
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.readers--
		if r.unread != nil && r.readers == 0 && !r.done {
			r.unread.Reset(unreadTime)
		}
	}()
	poll := time.NewTimer(pollTime)
	defer poll.Stop()
	var flushTimer *time.Timer
	defer func() {
		if flushTimer != nil {
			flushTimer.Stop()
		}
	}()
	var flush <-chan time.Time
	due := false // to answer with whatever there is
	for {
		r.mu.Lock()
		if number < 0 || number < r.sent-1 || number > r.sent || r.last.Done && number == r.sent {
			r.mu.Unlock()
			return protocol.DeployPart{}, errNotRunning
		}
		if number == r.sent-1 {
			last := r.last
			r.mu.Unlock()
			return last, nil
		}
		if r.done || r.size >= partBytes || due {
			part := r.take()
			r.sent, r.last = r.sent+1, part
			r.signal()
			r.mu.Unlock()
			return part, nil
		}
		pending := r.size > 0
		r.hasWaiter = true
		changed := r.changed
		r.mu.Unlock()
		if pending && flush == nil {
			flushTimer = time.NewTimer(flushTime)
			flush = flushTimer.C
		}
		select {
		case <-changed:
		case <-flush:
			due = true
		case <-poll.C:
			due = true
		case <-ctx.Done():
			return protocol.DeployPart{}, ctx.Err()
		}
	}
}
