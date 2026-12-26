//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

const (
	// daemonReturn is how long a run waits for a daemon that went away, for example because an update replaces it.
	daemonReturn = 2 * time.Minute
	daemonRedial = time.Second
)

// runConn is the connection of a run. Its requests carry the key of the run, so that they can be sent again when the daemon is replaced before it answers.
type runConn struct {
	*client.Client
	key   string
	watch *sessionWatch
	// more adds handlers to those of the watch.
	more func(*client.EventHandlers)
}

// dial connects to the daemon that the global flags name, in place of the current connection. Events of the old connection, and its end, are forgotten.
func (c *runConn) dial(ctx context.Context) error {
	watch := newSessionWatch()
	handlers := watch.handlers()
	c.more(&handlers)
	ctx, cancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, handlers)
	if err != nil {
		return err
	}
	c.close()
	c.Client, c.watch = cl, watch
	return nil
}

func (c *runConn) close() {
	if c.Client != nil {
		_ = c.Client.Close()
	}
}

// resend runs fn, and again over a new connection each time the connection ends before the answer. fn may only send requests that carry the key.
func (c *runConn) resend(ctx context.Context, fn func() error) error {
	for {
		err := fn()
		if !errors.Is(err, client.ErrConnectionLost) || ctx.Err() != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "The daemon went away, perhaps for an update. Waiting for it to come back; the run goes on from there.")
		if err := c.redial(ctx); err != nil {
			return err
		}
	}
}

func (c *runConn) redial(ctx context.Context) error {
	deadline := time.Now().Add(daemonReturn)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(daemonRedial):
		}
		err := c.dial(ctx)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the daemon did not come back within %s: %w\nRun the same command with --idempotency-key %s to continue this run instead of starting another one", daemonReturn, err, c.key)
		}
	}
}
