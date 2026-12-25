//go:build !js

package cmdutil

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestProviderChoiceAgainstTheReportedList(t *testing.T) {
	listed := protocol.ProviderSnapshotEntry{
		Provider: "p", Modes: []protocol.SessionMode{{ID: "default"}, {ID: "bypassPermissions"}},
		Models: []protocol.AgentModelDefinition{{ID: "one", IsDefault: true, ThinkingOptions: []protocol.AgentSelectOption{{ID: "low"}}}},
	}
	complete := listed
	complete.ModelsComplete = true
	for _, tt := range []struct {
		name   string
		p      protocol.ProviderSnapshotEntry
		choice ProviderChoice
		want   string
	}{
		{"unlisted model, list not known to be complete", listed, ProviderChoice{Model: "two"}, ""},
		{"unlisted model, complete list", complete, ProviderChoice{Model: "two"}, `has no model "two"`},
		{"unlisted model in use already", complete, ProviderChoice{CurrentModel: "two", Thinking: "high"}, ""},
		{"listed model", complete, ProviderChoice{Model: "one", Thinking: "low"}, ""},
		{"the provider's own model by name", complete, ProviderChoice{Model: "default", Thinking: "low"}, ""},
		{"thinking of the provider's own model", complete, ProviderChoice{Model: "default", Thinking: "high"}, `model one has no thinking option "high"`},
		{"thinking of the default model", listed, ProviderChoice{Thinking: "high"}, `model one has no thinking option "high"`},
		{"generic mode name", listed, ProviderChoice{Mode: "full-access"}, ""},
		{"unknown mode", listed, ProviderChoice{Mode: "plan"}, "available: default, bypassPermissions"},
		{"no list at all", protocol.ProviderSnapshotEntry{Provider: "p", ModelsComplete: true}, ProviderChoice{Model: "two", Mode: "plan", Thinking: "high"}, ""},
	} {
		_, err := tt.choice.check(tt.p)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: %v, want %q", tt.name, err, tt.want)
		}
	}
}

// A path for another computer is not resolved against this one, which would turn C:\work into a folder below the current directory.
func TestWorkingDirForARemoteHost(t *testing.T) {
	t.Setenv("KAJI_HOME", "")
	t.Setenv("KAJI_HOST", "10.0.0.5:6767")
	for _, path := range []string{"/srv/app", `C:\work\app`, "D:/work", `\\server\share`} {
		if got, err := WorkingDir(path); err != nil || got != path {
			t.Errorf("WorkingDir(%q) for a remote host = %q, %v", path, got, err)
		}
	}
	for _, path := range []string{"app", ".", "../app", "~/app"} {
		if got, err := WorkingDir(path); err == nil || !strings.Contains(err.Error(), "absolute path") {
			t.Errorf("WorkingDir(%q) for a remote host = %q, %v", path, got, err)
		}
	}
	local, err := filepath.Abs("nosuch")
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"", "127.0.0.1:6767", "localhost:6767", "[::1]:6767"} {
		t.Setenv("KAJI_HOST", host)
		if got, err := WorkingDir("nosuch"); err != nil || got != local {
			t.Errorf("WorkingDir of a relative path on this computer (%q) = %q, %v", host, got, err)
		}
		if runtime.GOOS == "windows" {
			continue
		}
		if got, err := WorkingDir(`C:\work`); err != nil || !filepath.IsAbs(got) {
			t.Errorf("WorkingDir on this computer (%q) = %q, %v", host, got, err)
		}
	}
}
