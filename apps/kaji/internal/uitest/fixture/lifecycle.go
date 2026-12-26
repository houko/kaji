//go:build !js

package fixture

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// DemoWorkspaceCwd returns the directory of the demo workspace created through the welcome screen.
func DemoWorkspaceCwd(t *testing.T, d *server.Daemon) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(list) == 0 {
		t.Fatalf("list workspaces: %v (%d)", err, len(list))
	}
	return list[0].Cwd
}

// DemoWorkspaceDirs returns demo workspace directories created at or after since (the temp dir keeps earlier runs' demos).
func DemoWorkspaceDirs(t *testing.T, since time.Time) []string {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "kaji-demo-*"))
	var out []string
	for _, m := range matches {
		if fi, err := os.Stat(m); err == nil && fi.IsDir() && !fi.ModTime().Before(since) {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		t.Fatal("demo workspace directory not found")
	}
	return out
}
