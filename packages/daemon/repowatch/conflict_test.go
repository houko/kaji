//go:build !js

package repowatch

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A conflict is reported when it begins, also when it comes from the merge of another pull request.
func TestConflictsAreReportedOnce(t *testing.T) {
	f := newFixture(t)
	old := pr(1, "open")
	old.Conflict = true
	f.gh.SetPull(old)
	f.want("a conflict from before the watch")
	f.want("nothing new")

	f.gh.SetPull(pr(2, "open"))
	f.want("a new pull request", "opened#2")
	clash := pr(2, "open")
	clash.Unknown = true
	f.gh.SetPull(clash)
	f.want("GitHub is working it out")
	clash.Unknown, clash.Conflict = false, true
	f.gh.SetPull(clash)
	f.want("a conflict", "conflict#2")
	if got := f.events[0].PullRequest; got.URL != "https://github.com/acme/app/pull/2" || got.Branch != "feat/2" {
		t.Errorf("pull request = %+v", got)
	}
	f.want("the same conflict")
	f.restart(protocol.PullRequestEventsConfig{})
	f.want("the same conflict after a restart")

	f.gh.SetPull(pr(2, "open"))
	f.want("solved", "conflict_resolved#2")
	f.gh.SetPull(clash)
	f.want("the next conflict", "conflict#2")

	born := pr(3, "open")
	born.Conflict = true
	f.gh.SetPull(born)
	f.want("in conflict from the start", "opened#3", "conflict#3")
}
