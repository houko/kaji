//go:build !js

package providers

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCustomACPResolvesHomeOnDaemonHost(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	r := NewRegistry(protocol.DaemonConfig{CustomACP: []protocol.CustomACPProviderConfig{{ID: "my-agent", Label: "My agent", Command: "~/bin/agent", Args: []string{"--root", "~/src", "x~", "$AGENT_TOKEN"}}}})
	defer r.Close()
	p, ok := r.Get("my-agent")
	if !ok {
		t.Fatal("custom provider not registered")
	}
	acp := p.(*profileProvider).base.(*ACPProvider)
	if want := filepath.Join(home, "bin", "agent"); acp.spec.Command != want {
		t.Fatalf("command = %q, want %q", acp.spec.Command, want)
	}
	if want := []string{"--root", filepath.Join(home, "src"), "x~", "$AGENT_TOKEN"}; !slices.Equal(acp.spec.Args, want) {
		t.Fatalf("args = %q, want %q", acp.spec.Args, want)
	}
}
