//go:build !js

package autoreview

import "github.com/yldm-ai/kaji/packages/protocol"

// Reads reports what a permission request made in cwd does, and whether it only looks at something: a tool that reads or asks the web, or a command that is known to change nothing and touches no credentials. Whatever the static policy cannot vouch for counts as changing something.
func Reads(req protocol.SessionPermissionRequest, cwd string) (Kind, bool) {
	a := FromRequest(req, cwd)
	switch a.Kind {
	case KindRead, KindNetwork:
		return a.Kind, true
	case KindShell:
		// Without roots there is nowhere to write to.
		dir := cleanPathFast(a.Cwd)
		c := &shellCheck{cwd: dir, cwdResolved: resolvePath(dir), readsOnly: true, verdict: Verdict{Outcome: Allow, Reason: reasonSafeCommand}}
		c.script(a.Command)
		return a.Kind, c.verdict.Outcome == Allow
	}
	return a.Kind, false
}
