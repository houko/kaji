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

func TestWorkspaceEnvKeepsDotEnv(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	dir := t.TempDir()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "env"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Workspace.ID
	set := func(sync bool, env map[string]string) (protocol.WorkspaceEnvResponse, error) {
		return cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{WorkspaceID: id, Env: env, SyncDotEnv: sync})
	}

	const broken = "TOKEN=precious\nthis line is broken\n"
	writeT(t, dir, ".env", broken)
	if _, err := set(true, map[string]string{"X": "1"}); err == nil || !strings.Contains(err.Error(), ".env is not") || strings.Contains(err.Error(), "precious") {
		t.Fatalf("writing over a broken .env: %v", err)
	}
	if got := readT(t, dir, ".env"); got != broken {
		t.Fatalf(".env = %q", got)
	}
	if env, err := cl.GetWorkspaceEnv(ctx, id); err != nil || env.DotEnvError == "" {
		t.Fatalf("a broken .env went unreported: %+v %v", env, err)
	}

	// Variables written to .env live there alone, so an edit of the file wins.
	writeT(t, dir, ".env", "TOKEN=v1\n")
	if _, err := set(true, map[string]string{"TOKEN": "v1", "X": "1"}); err != nil {
		t.Fatal(err)
	}
	writeT(t, dir, ".env", "TOKEN=v2\nX=1\n")
	env, err := cl.GetWorkspaceEnv(ctx, id)
	if err != nil || env.Env["TOKEN"] != "v2" || env.DotEnvError != "" {
		t.Fatalf("env after editing .env = %+v %v", env, err)
	}

	if env, err = set(false, map[string]string{"ONLY_KAJI": "1"}); err != nil || env.Env["TOKEN"] != "v2" || env.Env["ONLY_KAJI"] != "1" {
		t.Fatalf("the answer leaves out .env: %+v %v", env, err)
	}
	for _, name := range []string{"A B", "1X", "A-B"} {
		if _, err := set(false, map[string]string{name: "2"}); err == nil || !strings.Contains(err.Error(), "valid variable name") {
			t.Errorf("name %q: %v", name, err)
		}
	}
}

func TestWorkspaceEnvEditsOnlyTheNamedVariable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d := startTestDaemon(t, t.TempDir())
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	dir := t.TempDir()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "env"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Workspace.ID
	edit := func(name, value string) error {
		t.Helper()
		cur, err := cl.GetWorkspaceEnv(ctx, id)
		if err != nil || cur.DotEnvError != "" {
			t.Fatalf("env = %+v %v", cur, err)
		}
		cur.Env[name] = value
		_, err = cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{WorkspaceID: id, Env: cur.Env, SyncDotEnv: true})
		return err
	}
	const file = "PW='ab\"'\nDIR=C:\\tools\\\nHOMEP=$HOME/bin # mine\n"
	writeT(t, dir, ".env", file)
	if err := edit("X", "1"); err != nil {
		t.Fatal(err)
	}
	if got := readT(t, dir, ".env"); got != file+"X=1\n" {
		t.Fatalf(".env = %q", got)
	}

	// Only what the file lacks is kept in Kaji when it cannot be written, so the file's own variables still follow it.
	if err := edit("BAD", `"it's"`); err == nil || !strings.Contains(err.Error(), "BAD") {
		t.Fatalf("a value .env cannot hold: %v", err)
	}
	if got := readT(t, dir, ".env"); got != file+"X=1\n" {
		t.Fatalf(".env after a refused edit = %q", got)
	}
	writeT(t, dir, ".env", "X=2\n")
	if env, err := cl.GetWorkspaceEnv(ctx, id); err != nil || env.Env["X"] != "2" || env.Env["BAD"] != `"it's"` {
		t.Fatalf("env = %+v %v", env, err)
	}
}
