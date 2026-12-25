//go:build !js

package main

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// The host gives git thirty minutes to check out a worktree and stops it when the command that asked leaves, so the command has to stay that long.
func TestWorktreeCommandsWaitAsLongAsTheHost(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	defer func(changed func(string) bool) { cmdutil.RootFlagChanged = changed }(cmdutil.RootFlagChanged)
	cmdutil.RootFlagChanged = nil
	t.Setenv("KAJI_HOME", "")
	t.Setenv("KAJI_HOST", d.Addr())
	err = cmdutil.WithWorktreeClient(func(ctx context.Context, cl *client.Client) error {
		if until, ok := ctx.Deadline(); !ok || time.Until(until) < 30*time.Minute {
			t.Errorf("the command gives up after %v", time.Until(until))
		}
		_, err := cl.ListWorkspaces(ctx, false)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
