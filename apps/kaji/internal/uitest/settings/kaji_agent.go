//go:build !js

package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const kajiAgentTestKey = "sk-kaji-ui-test"

// kajiAgentService is an OpenAI compatible service whose model runs one command and then answers.
func kajiAgentService(t *testing.T, leaked *atomic.Bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+kajiAgentTestKey {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		if leaked != nil {
			leaked.Store(true)
		}
		if strings.HasSuffix(r.URL.Path, "/models") {
			fmt.Fprint(w, `{"data":[{"id":"studio-large"},{"id":"studio-small"}]}`)
			return
		}
		var req struct {
			Messages []struct {
				Role string `json:"role"`
			} `json:"messages"`
			Tools []json.RawMessage `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "text/event-stream")
		ran := false
		for _, m := range req.Messages {
			ran = ran || m.Role == "tool"
		}
		if ran || len(req.Tools) == 0 {
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"The notes file is in place."}}]}`+"\n\n"+`data: {"choices":[{"finish_reason":"stop"}]}`+"\n\n")
		} else {
			args, _ := json.Marshal(`{"command":"echo done > notes.txt","description":"Write the notes file"}`)
			fmt.Fprintf(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"bash","arguments":%s}}]}}]}`+"\n\n"+`data: {"choices":[{"finish_reason":"tool_calls"}]}`+"\n\n", args)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv
}

// KajiAgentSetup: the built-in agent asks for a model service instead of an installation. Saving one lists its models without the key ever coming back to the app, a command waits for the user, and another service does not get the key of the first.
func KajiAgentSetup(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	t.Setenv("HOME", t.TempDir())
	srv := kajiAgentService(t, nil)
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true, InitialAppearance: "light"})
	fixture.OpenSettingsSection(app, "providers")
	app.WaitFor("id:provider-status-kaji >> text:Not set up", 5*time.Second)

	app.Press("id:provider-detail-kaji")
	app.WaitFor("id:provider-detail-dialog >> id:kaji-agent-url", 3*time.Second)
	if app.Exists("id:provider-check-update-btn") {
		t.Fatal("the built-in agent offers to check its CLI for updates")
	}
	if app.Enabled("id:kaji-agent-save") {
		t.Fatal("an empty model service can be saved")
	}
	app.Settle()
	app.Screenshot("kaji-agent/setup")
	app.Type("id:kaji-agent-url", srv.URL+"/v1")
	app.Type("id:kaji-agent-key", kajiAgentTestKey)
	app.Press("id:kaji-agent-save")
	app.WaitFor("id:provider-model-studio-small", 10*time.Second)
	if got := app.Find("id:kaji-agent-key").Text; got != "" {
		t.Fatal("the key stays in the form after it was saved")
	}
	app.Settle()
	app.Screenshot("kaji-agent/models")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(cfg); strings.Contains(string(raw), kajiAgentTestKey) {
		t.Fatal("the daemon sent the key back to a client")
	}
	// Ask before every command, so the test does not depend on the reviewer of auto mode.
	conf := cfg.Providers[protocol.KajiAgentProviderID]
	conf.DefaultModeID = "default"
	cfg.Providers[protocol.KajiAgentProviderID] = conf
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	workDir := t.TempDir()
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: workDir, Title: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Config: protocol.SessionConfig{Provider: protocol.KajiAgentProviderID, Model: "studio-large", Mode: "default"}, Prompt: "Write the notes file"})
	if err != nil {
		t.Fatal(err)
	}
	app.Press("id:provider-detail-close")
	app.WaitForGone("id:provider-detail-dialog", 3*time.Second)
	app.Press("id:btn-settings-back")
	app.WaitFor("id:ws-row-"+ws.Workspace.ID, 5*time.Second)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:perm-allow-once", 15*time.Second)
	if _, err := os.Stat(filepath.Join(workDir, "notes.txt")); err == nil {
		t.Fatal("the command ran before the user allowed it")
	}
	app.Settle()
	app.Screenshot("kaji-agent/permission")
	app.Press("id:perm-allow-once")
	app.WaitFor("text:The notes file is in place.", 15*time.Second)
	if _, err := os.Stat(filepath.Join(workDir, "notes.txt")); err != nil {
		t.Fatalf("the allowed command did not run: %v (session %s)", err, session.ID)
	}
	app.Settle()
	app.Screenshot("kaji-agent/answer")
}

// KajiAgentKeyStaysWithItsService: pointing the session at another service without a new key drops the saved one.
func KajiAgentKeyStaysWithItsService(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	t.Setenv("HOME", t.TempDir())
	var leaked atomic.Bool
	first, second := kajiAgentService(t, nil), kajiAgentService(t, &leaked)
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true, InitialAppearance: "light"})
	fixture.OpenSettingsSection(app, "providers")
	app.WaitFor("id:provider-detail-kaji", 5*time.Second)
	app.Press("id:provider-detail-kaji")
	app.WaitFor("id:provider-detail-dialog >> id:kaji-agent-url", 3*time.Second)
	app.Type("id:kaji-agent-url", first.URL+"/v1")
	app.Type("id:kaji-agent-key", kajiAgentTestKey)
	app.Press("id:kaji-agent-save")
	app.WaitFor("id:provider-model-studio-small", 10*time.Second)

	app.Clear("id:kaji-agent-url")
	app.Type("id:kaji-agent-url", second.URL+"/v1")
	app.Press("id:kaji-agent-save")
	app.WaitFor("id:provider-detail-dialog >> text:401", 10*time.Second)
	if leaked.Load() {
		t.Fatal("the second service got the key of the first")
	}
}
