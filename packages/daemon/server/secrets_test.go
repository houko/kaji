//go:build !js

package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	testDaemonSecret    = "kaji-daemon-7f3a9c2e1b"
	testWorkspaceSecret = "ws-secret-4d8e6a0c2f"
)

// assertNoValues fails when any secret value appears in v's JSON.
func assertNoValues(t *testing.T, what string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{testDaemonSecret, testWorkspaceSecret} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("%s carries a secret value: %s", what, b)
		}
	}
}

func TestSecretsInjectedButNeverReturned(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	cwd := t.TempDir()
	// A .env value of the same name is overridden by the secret.
	if err := os.WriteFile(filepath.Join(cwd, ".env"), []byte("DEMO_TOKEN=from-dotenv\nPLAIN=visible\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: cwd, Title: "Secrets"})
	if err != nil {
		t.Fatal(err)
	}
	ws := created.Workspace

	set, err := cl.SetSecret(ctx, protocol.SecretSetRequest{Scope: protocol.SecretScopeDaemon, Name: "DEMO_TOKEN", Value: testDaemonSecret})
	if err != nil {
		t.Fatal(err)
	}
	assertNoValues(t, "set reply", set)
	if _, err := cl.SetSecret(ctx, protocol.SecretSetRequest{Scope: protocol.SecretScopeWorkspace, ScopeID: ws.ID, Name: "WS_KEY", Value: testWorkspaceSecret}); err != nil {
		t.Fatal(err)
	}

	var raw json.RawMessage
	if err := cl.Call(ctx, protocol.MsgSecretListReq, protocol.SecretListRequest{Scope: protocol.SecretScopeDaemon}, &raw); err != nil {
		t.Fatal(err)
	}
	assertNoValues(t, "daemon list", raw)
	if !strings.Contains(string(raw), `"DEMO_TOKEN"`) {
		t.Fatalf("daemon list misses the name: %s", raw)
	}
	if err := cl.Call(ctx, protocol.MsgSecretListReq, protocol.SecretListRequest{Scope: protocol.SecretScopeWorkspace, ScopeID: ws.ID}, &raw); err != nil {
		t.Fatal(err)
	}
	assertNoValues(t, "workspace list", raw)

	env, err := cl.GetWorkspaceEnv(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertNoValues(t, "workspace env", env)
	if env.Env["PLAIN"] != "visible" || env.Env["DEMO_TOKEN"] != "from-dotenv" {
		t.Fatalf("workspace env = %v", env.Env)
	}
	var names []string
	for _, s := range env.Secrets {
		names = append(names, string(s.Scope)+":"+s.Name)
	}
	if strings.Join(names, ",") != "daemon:DEMO_TOKEN,workspace:WS_KEY" {
		t.Fatalf("locked secret names = %v", names)
	}

	procEnv := d.workspaceProcessEnv(ws.ID, ws.Cwd)
	if procEnv["DEMO_TOKEN"] != testDaemonSecret || procEnv["WS_KEY"] != testWorkspaceSecret || procEnv["PLAIN"] != "visible" {
		t.Fatalf("script and terminal env lacks the secrets or lets .env override them: DEMO_TOKEN set %v, WS_KEY set %v", procEnv["DEMO_TOKEN"] == testDaemonSecret, procEnv["WS_KEY"] == testWorkspaceSecret)
	}

	// A script that prints the value shows only the marker in its output tail.
	if err := os.WriteFile(filepath.Join(cwd, "kaji.yaml"), []byte("scripts:\n  - id: show\n    command: 'echo \"key=$WS_KEY\"; sleep 30'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.StartScript(ctx, ws.ID, cwd, "show"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.scripts.Stop(ws.ID, "", "show") })
	var scripts []protocol.ScriptStatus
	waitFor(t, 10*time.Second, "script output", func() bool {
		scripts, _, err = cl.ListScripts(ctx, ws.ID, cwd)
		return err == nil && len(scripts) == 1 && strings.Contains(scripts[0].OutputTail, "key=")
	})
	assertNoValues(t, "script status", scripts)
	if !strings.Contains(scripts[0].OutputTail, "key="+protocol.RedactedMarker("WS_KEY")) {
		t.Fatalf("script output tail = %q, want the marker", scripts[0].OutputTail)
	}

	// The demo agent prints the injected value in a shell call and its streamed reply; the timeline keeps only the marker.
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.ID, Cwd: cwd, Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "echo $WS_KEY"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.WaitForFinish(ctx, ag.ID, 20000); err != nil {
		t.Fatal(err)
	}
	tl, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: ag.ID, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	assertNoValues(t, "timeline", tl)
	b, _ := json.Marshal(tl)
	if strings.Count(string(b), protocol.RedactedMarker("WS_KEY")) < 2 {
		t.Fatalf("timeline lacks the marker in the tool output and the reply: %s", b)
	}
	if last := d.sessions.LastAssistantText(ag.ID); strings.Contains(last, testWorkspaceSecret) {
		t.Fatalf("last reply carries the value: %q", last)
	}
}

func TestSecretPermissionMatrix(t *testing.T) {
	home := t.TempDir()
	setPassword(t, home, "s3cret")
	d := startTestDaemon(t, home)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	owner, err := dialAs(t, d, "s3cret", client.EventHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	created, err := owner.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Matrix"})
	if err != nil {
		t.Fatal(err)
	}
	wsID := created.Workspace.ID

	dial := func(perms ...protocol.DaemonPermission) *client.Client {
		t.Helper()
		inv, err := owner.CreateInvitation(ctx, protocol.CreateInvitationRequest{Permissions: perms})
		if err != nil {
			t.Fatal(err)
		}
		cl, err := dialAs(t, d, inv.Offer.AuthToken, client.EventHandlers{})
		if err != nil {
			t.Fatal(err)
		}
		return cl
	}
	type op struct {
		scope  protocol.SecretScope
		manage bool
	}
	ops := []op{{protocol.SecretScopeDaemon, false}, {protocol.SecretScopeDaemon, true}, {protocol.SecretScopeWorkspace, false}, {protocol.SecretScopeWorkspace, true}}
	cases := []struct {
		name  string
		perms []protocol.DaemonPermission
		allow []bool // per ops
	}{
		{"viewer", []protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermWorkspaceRead}, []bool{true, false, true, false}},
		{"workspace writer", []protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite}, []bool{false, false, true, false}},
		{"workspace manager", []protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceManage}, []bool{false, false, true, true}},
		{"daemon manager", []protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermDaemonManage}, []bool{true, true, false, false}},
	}
	for _, c := range cases {
		cl := dial(c.perms...)
		for i, o := range ops {
			id := ""
			if o.scope == protocol.SecretScopeWorkspace {
				id = wsID
			}
			if o.manage {
				_, err = cl.SetSecret(ctx, protocol.SecretSetRequest{Scope: o.scope, ScopeID: id, Name: "MATRIX_KEY", Value: "matrix-value-123"})
			} else {
				_, err = cl.ListSecrets(ctx, o.scope, id)
			}
			if allowed := err == nil; allowed != c.allow[i] {
				t.Errorf("%s: %s manage=%v allowed=%v (err %v), want %v", c.name, o.scope, o.manage, allowed, err, c.allow[i])
			}
		}
	}
}

func TestSecretValidation(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	short, err := cl.SetSecret(ctx, protocol.SecretSetRequest{Scope: protocol.SecretScopeDaemon, Name: "PIN", Value: "12345"})
	if err != nil || !short.Short {
		t.Fatalf("short value: %+v, %v; want accepted with Short", short, err)
	}
	for _, bad := range []protocol.SecretSetRequest{
		{Scope: protocol.SecretScopeDaemon, Name: "TINY", Value: "abc"},
		{Scope: protocol.SecretScopeDaemon, Name: "lower_case", Value: "long-enough"},
		{Scope: protocol.SecretScopeDaemon, Name: "9LIVES", Value: "long-enough"},
		{Scope: protocol.SecretScopeDaemon, Name: "HUGE", Value: strings.Repeat("x", protocol.MaxSecretValueBytes+1)},
		{Scope: protocol.SecretScopeProject, ScopeID: "missing", Name: "OK_NAME", Value: "long-enough"},
		{Scope: "galaxy", Name: "OK_NAME", Value: "long-enough"},
	} {
		if _, err := cl.SetSecret(ctx, bad); err == nil {
			t.Errorf("accepted %s/%s", bad.Scope, bad.Name)
		}
	}
	ok, err := cl.DeleteSecret(ctx, protocol.SecretScopeDaemon, "", "PIN")
	if err != nil || !ok {
		t.Fatalf("delete = %v, %v", ok, err)
	}
	if list, _ := cl.ListSecrets(ctx, protocol.SecretScopeDaemon, ""); len(list) != 0 {
		t.Fatalf("list after delete = %v", list)
	}
}
