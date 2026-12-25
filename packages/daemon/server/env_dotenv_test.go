//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWorkspaceEnvReportsUnwritableDotEnv(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	dir := t.TempDir()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "env"})
	if err != nil {
		t.Fatal(err)
	}
	// A folder in the file's place cannot be written on any system.
	if err := os.MkdirAll(filepath.Join(dir, ".env", "taken"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err = cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{WorkspaceID: res.Workspace.ID, Env: map[string]string{"A": "1"}, SyncDotEnv: true})
	if err == nil || !strings.Contains(err.Error(), ".env is not") {
		t.Fatalf("SetWorkspaceEnv = %v, want the failed .env write", err)
	}
	if env, err := cl.GetWorkspaceEnv(ctx, res.Workspace.ID); err != nil || env.Env["A"] != "1" {
		t.Fatalf("stored variables = %+v %v", env, err)
	}
}
