//go:build !js

package mcp

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestScriptToolsReportBrokenKajiYAML(t *testing.T) {
	srv, _, ops := newTestServer(t, protocol.DaemonConfig{})
	if _, err := srv.st.SaveWorkspace(protocol.Workspace{ID: "ws-1", Title: "Scripts", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	ops.scripts = []protocol.ScriptStatus{{ScriptID: "web", WorkspaceID: "ws-1", Name: "web", Running: true}}
	ops.scriptErr = errors.New("failed to parse kaji.yaml: yaml: line 3")
	cs := connect(t, srv, "")
	for name, args := range map[string]map[string]any{
		"list_workspace_scripts": {"workspaceId": "ws-1"},
		"start_workspace_script": {"workspaceId": "ws-1", "scriptName": "test"},
	} {
		if res := callTool(t, cs, name, args); !res.IsError || !strings.Contains(resultText(res), "kaji.yaml: yaml: line 3") {
			t.Errorf("%s: %s", name, resultText(res))
		}
	}
	// What still runs can be stopped.
	call(t, cs, "stop_workspace_script", map[string]any{"workspaceId": "ws-1", "scriptName": "web"}, nil)
	if !slices.Equal(ops.stopped, []string{"web"}) {
		t.Fatalf("stopped %v", ops.stopped)
	}
}
