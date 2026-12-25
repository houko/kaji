//go:build !js

package fixture

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	defaultPollInitial = 2 * time.Millisecond
	defaultPollMax     = 25 * time.Millisecond
)

// NextPollDelay advances an adaptive polling interval: 2ms -> 5ms -> 10ms -> 25ms (capped at maxDelay).
func NextPollDelay(cur, maxDelay time.Duration) time.Duration {
	if maxDelay <= 0 {
		maxDelay = defaultPollMax
	}
	var next time.Duration
	switch {
	case cur <= 0:
		next = defaultPollInitial
	case cur < 5*time.Millisecond:
		next = 5 * time.Millisecond
	case cur < 10*time.Millisecond:
		next = 10 * time.Millisecond
	default:
		next = cur * 2
	}
	if next > maxDelay {
		next = maxDelay
	}
	return next
}

// Poll repeatedly evaluates cond until it returns true or timeout elapses, using adaptive backoff (2ms -> 5ms -> 10ms -> 25ms) so fast conditions resolve in milliseconds without busy-spinning.
func Poll(timeout time.Duration, cond func() bool) bool {
	return PollWith(timeout, defaultPollInitial, defaultPollMax, cond)
}

// PollWith repeatedly evaluates cond until it returns true or timeout elapses, starting at initial and backing off up to maxDelay.
func PollWith(timeout, initial, maxDelay time.Duration, cond func() bool) bool {
	if cond() {
		return true
	}
	deadline := time.Now().Add(timeout)
	delay := initial
	if delay <= 0 {
		delay = defaultPollInitial
	}
	if maxDelay <= 0 {
		maxDelay = defaultPollMax
	}
	if delay > maxDelay {
		delay = maxDelay
	}
	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			return false
		}
		if delay > rem {
			delay = rem
		}
		time.Sleep(delay)
		if cond() {
			return true
		}
		delay = NextPollDelay(delay, maxDelay)
	}
}

// PollSettle is like Poll, calling app.Settle() before each check.
func PollSettle(app *nsgotest.App, timeout time.Duration, cond func() bool) bool {
	return Poll(timeout, func() bool {
		app.Settle()
		return cond()
	})
}

// WaitHostOnline waits until cl reports a connected hub host in the online state.
func WaitHostOnline(t testing.TB, ctx context.Context, cl *client.Client) {
	t.Helper()
	var last []protocol.ConnectedHost
	ok := Poll(10*time.Second, func() bool {
		hosts, err := cl.ListHubHosts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		last = hosts
		return len(hosts) == 1 && hosts[0].Status == "online"
	})
	if !ok {
		t.Fatalf("host link never came online: %+v", last)
	}
}

// WaitSessionIdle waits until sessionID reaches protocol.SessionStatusIdle.
func WaitSessionIdle(t testing.TB, ctx context.Context, cl *client.Client, sessionID string) {
	t.Helper()
	var lastStatus protocol.SessionStatus
	ok := Poll(20*time.Second, func() bool {
		a, err := cl.GetSession(ctx, sessionID)
		if err != nil {
			t.Fatal(err)
		}
		lastStatus = a.Status
		return a.Status == protocol.SessionStatusIdle
	})
	if !ok {
		t.Fatalf("session %s stayed %s", sessionID, lastStatus)
	}
}

// WaitSessionStatus waits until sessionID reports want status.
func WaitSessionStatus(t testing.TB, ctx context.Context, cl *client.Client, sessionID string, want protocol.SessionStatus) {
	t.Helper()
	var lastStatus protocol.SessionStatus
	ok := Poll(20*time.Second, func() bool {
		a, err := cl.GetSession(ctx, sessionID)
		if err != nil {
			t.Fatal(err)
		}
		lastStatus = a.Status
		return a.Status == want
	})
	if !ok {
		t.Fatalf("session %s status = %s, want %s", sessionID, lastStatus, want)
	}
}
