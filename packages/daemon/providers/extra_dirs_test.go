//go:build !js

package providers

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
)

func TestExtraDirsOfAProvider(t *testing.T) {
	base := t.TempDir()
	cwd, lib := filepath.Join(base, "shop"), filepath.Join(base, "money")
	req := TurnRequest{Cwd: cwd, ExtraDirs: []string{lib}, Options: map[string]any{"sandbox_workspace_write": map[string]any{"network_access": true, "writable_roots": []any{"/cache"}}}}

	args := claudeInteractiveArgs(nil, req, false)
	if i := slices.Index(args, "--add-dir"); i < 0 || args[i+1] != lib {
		t.Fatalf("claude: %v", args)
	}
	alone := req
	alone.ExtraDirs = nil
	if claudeSessionKey("claude", nil, req, false) == claudeSessionKey("claude", nil, alone, false) {
		t.Fatal("a session goes on in the folders it started with")
	}

	sandbox, _ := codexThreadConfig(req)["sandbox_workspace_write"].(map[string]any)
	roots, _ := sandbox["writable_roots"].([]any)
	if !slices.Equal(roots, []any{"/cache", lib}) || sandbox["network_access"] != true {
		t.Fatalf("codex: %v", sandbox)
	}
	if given := req.Options["sandbox_workspace_write"].(map[string]any)["writable_roots"].([]any); len(given) != 1 {
		t.Fatalf("the options of the session changed: %v", given)
	}

	for raw, want := range map[string]bool{
		`{"agentCapabilities":{"sessionCapabilities":{"additionalDirectories":{}}}}`:   true,
		`{"agentCapabilities":{"sessionCapabilities":{"additionalDirectories":null}}}`: false,
		`{"agentCapabilities":{}}`: false,
	} {
		if got := acpTakesDirectories(json.RawMessage(raw)); got != want {
			t.Errorf("%s: %v", raw, got)
		}
	}
	file := filepath.Join(lib, "round.go")
	if _, err := resolveACPPath(cwd, file); err == nil {
		t.Fatal("a file outside the workspace was taken")
	}
	if got, err := resolveACPPath(cwd, file, req.ExtraDirs...); err != nil || got != file {
		t.Fatalf("%q %v", got, err)
	}
}
