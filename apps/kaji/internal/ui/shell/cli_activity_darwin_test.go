//go:build darwin && !ios

package shell

import "testing"

func TestCLIActivityOnlyAcceptsKnownSignalsForThisWindow(t *testing.T) {
	for _, raw := range []string{"", "0:click:done", "23:click:done", "42:tree:done", "42:wait:running", "42:click:unknown", "42:set:failed:secret", "42:type password:running", "42:key:done\n"} {
		if _, ok := parseCLINotice(raw, 42); ok {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, phase := range []string{"running", "done", "failed"} {
		if got, ok := parseCLINotice("42:type:"+phase, 42); !ok || got != (cliNotice{"type", phase}) {
			t.Errorf("invalid activity %+v", got)
		}
	}
}
