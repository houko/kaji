//go:build !js

package providers

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The lists are what the agents send, in their order; an empty want is a cancelled request.
func TestChooseACPPermissionOption(t *testing.T) {
	type opts = []acpPermissionOption
	for _, c := range []struct {
		name               string
		options            opts
		once, always, deny string
	}{
		{"gemini command", opts{{"proceed_always", "allow_always"}, {"proceed_always_and_save", "allow_always"}, {"proceed_once", "allow_once"}, {"cancel", "reject_once"}}, "proceed_once", "proceed_once", "cancel"},
		{"qwen command", opts{{"proceed_always_project", "allow_always"}, {"proceed_always_user", "allow_always"}, {"proceed_once", "allow_once"}, {"cancel", "reject_once"}}, "proceed_once", "proceed_once", "cancel"},
		{"claude command", opts{{"allow-once", "allow_once"}, {"allow-with-updates", "allow_always"}, {"reject", "reject_once"}}, "allow-once", "allow-once", "reject"},
		{"claude leaves plan mode", opts{{"exit-plan-bypass", "allow_always"}, {"exit-plan-accept-edits", "allow_always"}, {"exit-plan-default", "allow_once"}, {"reject", "reject_once"}}, "exit-plan-default", "exit-plan-default", "reject"},
		{"goose", opts{{"allow_always", "allow_always"}, {"allow_once", "allow_once"}, {"reject_once", "reject_once"}, {"reject_always", "reject_always"}}, "allow_once", "allow_once", "reject_once"},
		{"codebuddy sandbox", opts{{"allow_once", "allow"}, {"allow_session", "allow"}, {"deny", "reject"}}, "allow_once", "allow_once", "deny"},
		{"session grant without a single one", opts{{"accept_execpolicy_amendment", "allow_always"}, {"allow_for_session", "allow_always"}, {"cancel", "reject_once"}}, "allow_for_session", "allow_for_session", "cancel"},
		{"only saved answers", opts{{"always", "allow_always"}, {"never", "reject_always"}}, "", "always", ""},
		{"rejection listed first", opts{{"never", "reject_always"}, {"no", "reject_once"}}, "", "", "no"},
		{"kinds outside the protocol", opts{{"disallow", "disallow_once"}, {"x", ""}}, "", "", ""},
		{"no options", nil, "", "", ""},
	} {
		for d, want := range map[protocol.PermissionDecision]string{protocol.PermissionAllowOnce: c.once, protocol.PermissionAllowAlways: c.always, protocol.PermissionDeny: c.deny} {
			if got, ok := chooseACPPermissionOption(c.options, d); got != want || ok != (want != "") {
				t.Errorf("%s, %s: got %q %v, want %q", c.name, d, got, ok, want)
			}
		}
	}
}
