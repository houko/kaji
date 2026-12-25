//go:build !js

package server

import (
	"maps"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The settings form of the built-in agent sends its key alone, because the daemon never tells it the other variables.
func TestKajiAgentKeyKeepsTheOtherVariables(t *testing.T) {
	const key = protocol.KajiAgentAPIKeyEnv
	config := func(env map[string]string) protocol.DaemonConfig {
		return protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{"kaji": {Env: env}}}
	}
	for _, c := range []struct {
		name                 string
		previous, sent, want map[string]string
	}{
		{"nothing sent", map[string]string{key: "old", "A": "1"}, nil, map[string]string{key: "old", "A": "1"}},
		{"a new key", map[string]string{key: "old", "A": "1"}, map[string]string{key: "new"}, map[string]string{key: "new", "A": "1"}},
		{"the first key", nil, map[string]string{key: "new"}, map[string]string{key: "new"}},
		{"the key removed", map[string]string{key: "old", "A": "1"}, map[string]string{key: ""}, map[string]string{"A": "1"}},
		{"another secret alone", map[string]string{protocol.NSGoBotAccessEnv: "old", "A": "1"}, map[string]string{protocol.NSGoBotAccessEnv: "new"}, map[string]string{protocol.NSGoBotAccessEnv: "new", "A": "1"}},
		{"a whole environment", map[string]string{key: "old", "A": "1"}, map[string]string{key: "new", "B": "2"}, map[string]string{key: "new", "B": "2"}},
	} {
		previous := config(maps.Clone(c.previous))
		next := config(c.sent)
		preserveEnvironments(&next, previous)
		if got := next.Providers["kaji"].Env; !maps.Equal(got, c.want) {
			t.Errorf("%s: env = %v, want %v", c.name, got, c.want)
		}
		if !maps.Equal(previous.Providers["kaji"].Env, c.previous) {
			t.Errorf("%s: the previous config changed", c.name)
		}
	}
}

// Clients never get the variables, only whether one of the known secrets is saved.
func TestPublicConfigSaysWhetherASecretIsSaved(t *testing.T) {
	config := func(env map[string]string) protocol.DaemonConfig {
		return protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{"kaji": {Env: env}}}
	}
	for _, c := range []struct {
		env  map[string]string
		want bool
	}{
		{nil, false},
		{map[string]string{"A": "1", protocol.KajiAgentAPIKeyEnv: ""}, false},
		{map[string]string{protocol.KajiAgentAPIKeyEnv: "key"}, true},
	} {
		saved := config(c.env)
		public := publicDaemonConfig(saved)
		if p := public.Providers["kaji"]; p.HasSecret != c.want || p.Env != nil {
			t.Errorf("env %v is shown as %+v", c.env, p)
		}
		// What a client sends back must not end up in the stored config.
		preserveEnvironments(&public, saved)
		if public.Providers["kaji"].HasSecret {
			t.Errorf("env %v: the flag was kept", c.env)
		}
	}
}
