//go:build !js

package cmdutil

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

// LocalAuthToken returns the explicit --token, or the local credential published by the daemon that owns the target address in the chosen home, or in that of this computer's daemon.
func LocalAuthToken(wsURL string) string {
	if FlagToken != "" {
		return FlagToken
	}
	for _, dir := range []string{FlagHome, daemonHome()} {
		if home, err := config.ResolveHomeDir(dir); err == nil {
			if token := config.ReadLocalCredentialForTarget(home, wsURL); token != "" {
				return token
			}
		}
	}
	return ""
}

// RequestTimeout bounds short request/response commands.
const RequestTimeout = 15 * time.Second

// WorktreeTimeout bounds commands that create a worktree.
const WorktreeTimeout = protocol.WorktreeTimeout

// MergeTimeout bounds commands that merge. The daemon gives git two minutes each to merge, to undo a merge that failed and to return to the branch.
const MergeTimeout = 7 * time.Minute

// SignalContext returns a context canceled on Ctrl+C / SIGTERM.
func SignalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// ResolveWSURL returns the WebSocket URL the CLI dials, for display and the hooks endpoint: without the password of an AnyTLS server.
func ResolveWSURL() (string, error) {
	t, err := resolveDaemonTarget()
	return anytls.Redact(t.URL), err
}

// ShownWSURL is ResolveWSURL for display: when there is no address, it says why.
func ShownWSURL() string {
	url, err := ResolveWSURL()
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	return url
}

// connectTimeout bounds how long any command waits for a connection to its daemon, also one that then follows events for as long as it runs.
var connectTimeout = RequestTimeout

// DialClient connects to the daemon that the flags and the environment choose. ctx bounds only the connecting.
func DialClient(ctx context.Context, handlers client.EventHandlers) (*client.Client, error) {
	t, err := resolveDaemonTarget()
	if err != nil {
		return nil, err
	}
	if t.AuthToken == "" {
		t.AuthToken = LocalAuthToken(t.URL)
	}
	// A command that prints live deltas follows a session it is about to create, before any subscription could name it.
	t.BroadcastDelivery = handlers.OnStreamEvent != nil
	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	start := time.Now()
	if FlagOn != "" {
		cl, err := dialOnHost(ctx, t, handlers)
		return cl, explainDialError(err, t.URL, time.Since(start))
	}
	cl, err := dialTarget(ctx, t, handlers)
	if err != nil {
		err = explainDialError(err, t.URL, time.Since(start))
		if runtime.GOOS == "darwin" && !globalFlagChanged("host") && !globalFlagChanged("home") {
			err = fmt.Errorf("%w\nUse --app to reach the daemon of the running Kaji desktop app, or --home / --host to choose another one", err)
		}
		return nil, err
	}
	return cl, nil
}

// dialError says in plain words why no daemon was reached and keeps the cause for errors.Is.
type dialError struct {
	msg   string
	cause error
}

func (e *dialError) Error() string { return e.msg }
func (e *dialError) Unwrap() error { return e.cause }

func explainDialError(err error, url string, waited time.Duration) error {
	url = anytls.Redact(url)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		where := "the Kaji daemon at " + url
		if FlagOn != "" {
			where = fmt.Sprintf("the connected host %s, reached through %s,", FlagOn, url)
		}
		return &dialError{fmt.Sprintf("%s did not answer within %s; it may be stuck, or the network may block it. Check it with kaji daemon status on its computer", where, max(waited.Round(time.Second), time.Second)), err}
	case errors.Is(err, syscall.ECONNREFUSED):
		return &dialError{fmt.Sprintf("no Kaji daemon is running at %s (connection refused); start one on that computer with kaji daemon start, or choose another with --host", url), err}
	}
	return err
}

// ConnectionLost returns an OnDisconnect handler and the channel it reports to. A command that waits for events must watch the channel: the client does not reconnect, so no event comes after the connection is lost.
func ConnectionLost() (lost <-chan error, onDisconnect func(error)) {
	ch := make(chan error, 1)
	return ch, func(err error) {
		select {
		case ch <- cmp.Or(err, errors.New("connection to daemon closed")):
		default:
		}
	}
}

// WithClient dials the daemon for a short request/response command.
func WithClient(timeout time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cl, err := DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	return fn(ctx, cl)
}
