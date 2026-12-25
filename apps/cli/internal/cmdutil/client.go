//go:build !js

package cmdutil

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

// LocalAuthToken returns the explicit --token, or the local credential published by the daemon that owns the target address in this KAJI_HOME.
func LocalAuthToken(wsURL string) string {
	if FlagToken != "" {
		return FlagToken
	}
	home, err := config.ResolveHomeDir(FlagHome)
	if err != nil {
		return ""
	}
	return config.ReadLocalCredentialForTarget(home, wsURL)
}

// RequestTimeout bounds short request/response commands.
const RequestTimeout = 15 * time.Second

// WorktreeTimeout bounds commands that create a worktree. The daemon gives git half an hour to check out a large repository.
const WorktreeTimeout = 35 * time.Minute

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
	if FlagOn != "" {
		return dialOnHost(ctx, t, handlers)
	}
	cl, err := dialTarget(ctx, t, handlers)
	if err != nil && runtime.GOOS == "darwin" && !globalFlagChanged("host") && !globalFlagChanged("home") {
		return nil, fmt.Errorf("%w\nUse --app to reach the daemon of the running Kaji desktop app, or --home / --host to choose another one", err)
	}
	return cl, err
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
