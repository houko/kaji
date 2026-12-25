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
	"github.com/yldm-ai/kaji/packages/protocol"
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

// SignalContext returns a context canceled on Ctrl+C / SIGTERM.
func SignalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// ResolveWSURL returns the WebSocket URL the CLI dials (used for display and the hooks endpoint).
func ResolveWSURL() string {
	t, err := resolveDaemonTarget()
	if err != nil {
		return localWSURL()
	}
	return t.URL
}

func DialClient(ctx context.Context, handlers client.EventHandlers) (*client.Client, error) {
	t, err := resolveDaemonTarget()
	if err != nil {
		return nil, err
	}
	if t.AuthToken == "" {
		t.AuthToken = LocalAuthToken(t.URL)
	}
	// A command that prints live deltas follows an agent it is about to create, before any subscription could name it.
	t.BroadcastDelivery = handlers.OnStreamEvent != nil
	cl, err := dialTarget(ctx, t, handlers)
	if err != nil && runtime.GOOS == "darwin" && !globalFlagChanged("host") && !globalFlagChanged("home") {
		return nil, fmt.Errorf("%w\nUse --app to reach the daemon of the running Kaji desktop app, or --home / --host to choose another one", err)
	}
	return cl, err
}

// WithWorktreeClient is WithClient for a command whose request may check out a worktree. A daemon that cannot be reached is still reported soon.
func WithWorktreeClient(fn func(ctx context.Context, cl *client.Client) error) error {
	dctx, dcancel := context.WithTimeout(context.Background(), RequestTimeout)
	cl, err := DialClient(dctx, client.EventHandlers{})
	dcancel()
	if err != nil {
		return err
	}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), protocol.WorktreeTimeout)
	defer cancel()
	return fn(ctx, cl)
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
