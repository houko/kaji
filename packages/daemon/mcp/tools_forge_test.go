//go:build !js

package mcp

import (
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestForgeToolsGuardHeadAndCwd(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	cs := connect(t, srv, "")
	dir := t.TempDir()

	if msg := callErr(t, cs, "pull_request_review", map[string]any{"cwd": dir, "number": 4, "verdict": "approve"}); !strings.Contains(msg, "expectedHeadSha") {
		t.Fatalf("approving without the read head must be refused: %s", msg)
	}
	if msg := callErr(t, cs, "pull_request_merge", map[string]any{"cwd": dir, "number": 4}); !strings.Contains(msg, "expectedHeadSha") {
		t.Fatalf("merging without the read head must be refused: %s", msg)
	}
	if msg := callErr(t, cs, "pull_request_review", map[string]any{"cwd": dir, "number": 4, "verdict": "dismiss"}); !strings.Contains(msg, "verdict") {
		t.Fatalf("unknown verdict: %s", msg)
	}
	if msg := callErr(t, cs, "pull_request_respond", map[string]any{"cwd": dir, "number": 4, "resolved": true}); !strings.Contains(msg, "reviewThreadId") {
		t.Fatalf("resolving needs a thread: %s", msg)
	}
	if msg := callErr(t, cs, "ci_logs", map[string]any{"cwd": dir, "tailLines": 5000}); !strings.Contains(msg, "tailLines") {
		t.Fatalf("tail bound: %s", msg)
	}
	// An outside client has no working directory of its own to default to.
	if msg := callErr(t, cs, "pull_request_read", map[string]any{"number": 4}); !strings.Contains(msg, "cwd is required") {
		t.Fatalf("missing cwd: %s", msg)
	}
}

func TestForgeToolsPerPrincipalPreset(t *testing.T) {
	srv, _, _ := newTestServer(t, protocol.DaemonConfig{})
	read := srv.PrincipalToolNames(presetPrincipal(t, protocol.MCPClientRead))
	supervised := srv.PrincipalToolNames(presetPrincipal(t, protocol.MCPClientSupervised))
	full := srv.PrincipalToolNames(presetPrincipal(t, protocol.MCPClientFull))
	for _, name := range []string{"pull_request_read", "ci_logs"} {
		if !slices.Contains(read, name) {
			t.Fatalf("read preset lacks %s", name)
		}
	}
	for _, name := range []string{"pull_request_create", "pull_request_update", "pull_request_respond", "pull_request_review", "comment_on_issue", "set_issue_state", "pull_request_merge"} {
		if slices.Contains(read, name) {
			t.Fatalf("read preset must not list %s", name)
		}
	}
	for _, name := range []string{"pull_request_create", "pull_request_respond", "pull_request_review", "comment_on_issue", "set_issue_state"} {
		if !slices.Contains(supervised, name) {
			t.Fatalf("supervised preset lacks %s", name)
		}
	}
	if slices.Contains(supervised, "pull_request_merge") || !slices.Contains(full, "pull_request_merge") {
		t.Fatal("merging needs workspace.manage")
	}

	// The forge tools live in the pull_requests group and leave with it.
	srv.deps.Config = func() protocol.DaemonConfig {
		return protocol.DaemonConfig{DisabledKajiToolGroups: []string{protocol.KajiToolGroupPullRequests}}
	}
	if names := srv.ToolNames(""); slices.Contains(names, "pull_request_read") || slices.Contains(names, "comment_on_issue") {
		t.Fatalf("disabled group still lists forge tools: %v", names)
	}
}
