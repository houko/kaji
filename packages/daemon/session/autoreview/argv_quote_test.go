//go:build !js

package autoreview

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/shell"
)

func TestJoinArgvQuotesForBash(t *testing.T) {
	argv := []any{"FOO=bar", "it's", "two words", "$HOME", "if", "plain-arg"}
	got := joinArgv(argv)
	want := []string{"FOO=bar", "it's", "two words", "$HOME", "if", "plain-arg"}
	fields, err := shell.Fields(got, func(string) string { return "expanded" })
	if err != nil {
		t.Fatalf("%s: %v", got, err)
	}
	if len(fields) != len(want) {
		t.Fatalf("%s split into %q", got, fields)
	}
	for i := range want {
		if fields[i] != want[i] {
			t.Fatalf("%s split into %q", got, fields)
		}
	}
	// An argv[0] of FOO=bar is a command name, not an assignment, so it must stay quoted.
	if got[:1] != "'" {
		t.Fatalf("argv[0] not quoted: %s", got)
	}
	if joinArgv([]any{"echo", "nul\x00byte"}) != "" {
		t.Fatal("an argument Bash cannot carry must leave the command unreadable")
	}
	if a := FromRequest(protocol.SessionPermissionRequest{ToolName: "CodexBash", Input: map[string]any{"command": []any{"git", "status"}}}, "/repo"); a.Command != "git status" {
		t.Fatalf("plain argv = %q", a.Command)
	}
}
