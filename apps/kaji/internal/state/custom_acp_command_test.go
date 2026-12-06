package state

import (
	"slices"
	"testing"
)

func TestParseCustomACPCommandQuotedPaths(t *testing.T) {
	cases := []struct {
		line    string
		command string
		args    []string
	}{
		{`my-agent --acp`, "my-agent", []string{"--acp"}},
		{`"/Applications/My Agent/agent" --acp`, "/Applications/My Agent/agent", []string{"--acp"}},
		{`/opt/agent --prompt 'it is "fine"' --name=it\'s`, "/opt/agent", []string{"--prompt", `it is "fine"`, "--name=it's"}},
		{`/opt/My\ Agent/bin`, "/opt/My Agent/bin", []string{}},
		// The daemon may run on another host, so the home directory and variables are left for it rather than expanded here.
		{`~/bin/agent --root "$HOME/src" --token $AGENT_TOKEN`, "~/bin/agent", []string{"--root", "~/src", "--token", "$AGENT_TOKEN"}},
		{`agent --SIFT ${FIRST}`, "agent", []string{"--SIFT", "$FIRST"}},
	}
	for _, c := range cases {
		command, args, err := ParseCustomACPCommand(c.line)
		if err != nil || command != c.command || !slices.Equal(args, c.args) {
			t.Fatalf("%s: %q %q %v", c.line, command, args, err)
		}
	}
	for _, bad := range []string{`"/opt/unterminated --acp`, ``, `   `} {
		if _, _, err := ParseCustomACPCommand(bad); err == nil {
			t.Fatalf("%q parsed", bad)
		}
	}
}
