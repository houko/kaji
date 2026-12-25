package client

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

const (
	// pingInterval is how often the daemon is asked for an answer.
	pingInterval = 10 * time.Second
	// silenceLimit is how long a connection may bring nothing at all while a ping is unanswered.
	silenceLimit = 30 * time.Second
	// slowestUplink is the rate, in bytes per second, that what was written ahead of a ping is given to drain at.
	slowestUplink = 8 * 1024
)

var errSilent = errors.New("the computer stopped answering")

// liveness knows how long a connection has brought nothing while the daemon owes an answer. A write to a computer that went to sleep or off the network still succeeds, and a read only fails minutes later.
type liveness struct {
	mu sync.Mutex
	// sent counts the bytes written, and acked those that an answered ping proves received.
	sent, acked int64
	// ping is the timestamp of the oldest unanswered ping, 0 when there is none, and pingEnd what was sent ahead of it.
	ping, pingEnd int64
	// since is when the wait for something to arrive began, and reading whether the read loop is waiting for it.
	since   time.Time
	reading bool
}

func (l *liveness) wrote(n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sent += int64(n)
}

// pinged records a ping about to be written. A later one does not restart the wait for the first.
func (l *liveness) pinged(timestamp int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ping == 0 {
		l.ping, l.pingEnd, l.since = timestamp, l.sent, time.Now()
	}
}

func (l *liveness) answered(timestamp int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if timestamp == l.ping {
		l.ping, l.acked = 0, l.pingEnd
	}
}

// answeredBy records the answer to a ping when envelope data is one.
func (l *liveness) answeredBy(data []byte) {
	var env struct {
		Type      protocol.EnvelopeType `json:"type"`
		Timestamp int64                 `json:"timestamp"`
	}
	if json.Unmarshal(data, &env) == nil && env.Type == protocol.EnvelopePong {
		l.answered(env.Timestamp)
	}
}

// heard starts the wait over, because something arrived or because the time that passed says nothing about the other side.
func (l *liveness) heard() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.since = time.Now()
}

// setReading says whether the read loop waits for the socket. What arrives while it is busy with a frame stays unread there, so that time does not count.
func (l *liveness) setReading(on bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reading, l.since = on, time.Now()
}

// silent reports whether the daemon had limit to answer, and the time that what was written ahead of the ping needs on a slow link.
func (l *liveness) silent(limit time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ping == 0 || !l.reading {
		return false
	}
	ahead := time.Duration(l.pingEnd-l.acked) * time.Second / slowestUplink
	return time.Since(l.since) > limit+ahead
}

// watchSilence drops a connection whose other side is gone, which ends the read loop as any lost connection does.
func (c *Client) watchSilence(ctx context.Context, transport relay.Transport, live *liveness, drop context.CancelCauseFunc) {
	// A route travels over a connection that is watched itself, and neither a route nor a browser shows a large frame arriving, which would look like silence here.
	if _, routed := transport.(*RouteTransport); routed || runtime.GOOS == "js" {
		return
	}
	live.heard()
	every := c.silenceLimit / 6
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		wait := time.Now()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if h := c.activeTransport.Load(); h == nil || h.live != live || c.lostAtomic.Load() {
			return
		}
		// The process was suspended, and answers may be waiting in the socket.
		if time.Since(wait) > 2*every {
			live.heard()
			continue
		}
		if live.silent(c.silenceLimit) {
			drop(errSilent)
			return
		}
	}
}
