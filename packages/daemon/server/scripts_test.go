//go:build !js && !windows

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

func TestScriptListCarriesKajiYAMLErrorBesideRunningScripts(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	cwd := t.TempDir()
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(cwd, "kaji.yaml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("scripts:\n  - id: web\n    command: sleep 30\n")
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: cwd, Title: "Scripts"})
	if err != nil {
		t.Fatal(err)
	}
	ws := created.Workspace
	if list, configErr, err := cl.ListScripts(ctx, ws.ID, cwd); err != nil || configErr != "" || len(list) != 1 {
		t.Fatalf("list: %+v, %q, %v", list, configErr, err)
	}
	if _, err := cl.StartScript(ctx, ws.ID, cwd, "web"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.scripts.Stop(ws.ID, "", "web") })
	if running, err := cl.RunningScripts(ctx); err != nil || len(running) != 1 || running[0].WorkspaceID != ws.ID || running[0].ScriptID != "web" {
		t.Fatalf("running: %+v, %v", running, err)
	}

	write("scripts:\n  - id: web\n    command: sleep 30\n    servicePort: web\n")
	list, configErr, err := cl.ListScripts(ctx, ws.ID, cwd)
	if err != nil || !strings.Contains(configErr, "line 4") || len(list) != 1 || !list[0].Running {
		t.Fatalf("broken list: %+v, %q, %v", list, configErr, err)
	}
	// A client that knows nothing of the error still decodes the list.
	var old []protocol.ScriptStatus
	if err := cl.Call(ctx, protocol.MsgScriptListReq, map[string]string{"workspaceId": ws.ID, "cwd": cwd}, &old); err != nil || len(old) != 1 {
		t.Fatalf("list alone: %+v, %v", old, err)
	}
	if _, err := cl.StartScript(ctx, ws.ID, cwd, "web"); err == nil || err.Error() != configErr {
		t.Fatalf("start: %v, want %q", err, configErr)
	}
}

func TestScriptOfAnotherDirectoryStaysThere(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	created, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte("scripts:\n  - id: dev\n    command: echo up; sleep 30\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.StartScript(t.Context(), "", dir, "dev"); err != nil {
		t.Fatal(err)
	}
	// The command line up to 0.1.1 sends its working directory along with any workspace.
	if _, _, err := cl.ListScripts(t.Context(), created.Workspace.ID, dir); err != nil {
		t.Fatal(err)
	}
	if list, _, err := cl.ListScripts(t.Context(), "", dir); err != nil || len(list) != 1 || !list[0].Running {
		t.Fatalf("scripts of the directory = %+v, %v", list, err)
	}
	// Once the directory is a workspace, they are that one's.
	owner, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 15*time.Second, "the script's output", func() bool {
		out, err := cl.ScriptOutput(t.Context(), protocol.ScriptOutputRequest{WorkspaceID: owner.Workspace.ID, Cwd: dir, ScriptID: "dev"})
		return err == nil && out.Output == "up\n" && out.Status.WorkspaceID == owner.Workspace.ID
	})
	if err := cl.StopScript(t.Context(), owner.Workspace.ID, dir, "dev"); err != nil {
		t.Fatal(err)
	}
}

func TestWriteTimeoutGrowsWithTheMessage(t *testing.T) {
	if got := writeTimeout(200); got < 15*time.Second || got > 16*time.Second {
		t.Errorf("a small message gets %s", got)
	}
	// The largest message of a pull at 64 KB/s, within the five minutes the pulling side waits.
	if got := writeTimeout(7 << 20); got < 112*time.Second || got > 5*time.Minute {
		t.Errorf("7 MiB get %s", got)
	}
}
