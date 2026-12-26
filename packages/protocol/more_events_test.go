package protocol

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDescribePullRequestNews(t *testing.T) {
	pull := func(p HookPullRequest) *HookPullRequest {
		p.ChangeRequestRef, _ = ParseChangeRequestURL("https://github.com/acme/app/pull/7")
		p.BaseBranch = "main"
		return &p
	}
	at := time.Now()
	for _, tc := range []struct {
		typ  string
		p    *HookPullRequest
		want string
	}{
		{HookPRConflictSolved, pull(HookPullRequest{}), " no longer conflicts with main."},
		{HookPRReady, pull(HookPullRequest{}), " is no longer a draft and is ready for review."},
		{HookPRBehind, pull(HookPullRequest{BehindBy: 1}), " is behind main by 1 commit."},
		{HookPRBehind, pull(HookPullRequest{BehindBy: 3}), " is behind main by 3 commits."},
		{HookPRReviewComment, pull(HookPullRequest{Comments: []HookReviewComment{{Author: "lisa", Path: "a.go", Text: "Why?", At: at}}}), " has a comment by lisa on a.go: \"Why?\"."},
		{HookPRReviewComment, pull(HookPullRequest{Comments: []HookReviewComment{{Author: "tom", Path: "a.go", Text: "x", At: at}, {Author: "lisa", Verdict: "changes_requested", Text: "Rename it.", At: at}, {Author: "tom", Verdict: "commented", Text: "y", At: at}}}), " needs changes, says lisa: \"Rename it.\". There are 2 more."},
		{HookPRReviewComment, pull(HookPullRequest{Comments: []HookReviewComment{{Author: "lisa", Verdict: "approved", At: at}, {Author: "tom", Path: "a.go", Text: "x", At: at}}}), " was approved by lisa. There is 1 more."},
	} {
		ev := HookEvent{Type: tc.typ, PullRequest: tc.p}
		if got := ev.Describe(); !strings.HasSuffix(got, tc.want) || !strings.HasPrefix(got, "The pull request ") {
			t.Errorf("%s: %q, want the end %q", tc.typ, got, tc.want)
		}
	}
}

func TestLowDiskNamesTheFreeSpace(t *testing.T) {
	ev := HookEvent{Type: HookHostPressure, HostName: "alpha", Host: &HookHost{Level: PressureWarning, Pressure: &HostPressure{Kind: PressureDisk}, Machine: MachineStatus{Disks: []DiskStatus{{Role: DiskRoleHome, Free: 4.2e9, Total: 500e9}}}}}
	if got, want := ev.Describe(), "alpha is getting short of disk: 4.2 of 500 GB are free."; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// What a manager was promised as an event has a type that both webhooks take and that the center sends without being told to.
func TestNewEventsAreSentByDefault(t *testing.T) {
	for _, typ := range []string{HookPRConflictSolved, HookPRReady, HookPRReviewComment, HookPRBehind, HookSessionPromptCut} {
		if !slices.Contains(EventWebhookTypes, typ) || !slices.Contains(DefaultControlEvents, typ) || !slices.Contains(ControlTestTypes, typ) {
			t.Errorf("%s is missing in a list", typ)
		}
	}
	b, _ := json.Marshal(HookEvent{Type: HookSessionPromptCut, Cut: &HookPromptCut{Queued: 0}})
	if !strings.Contains(string(b), `"cut":{"at":`) || !strings.Contains(string(b), `"queued":0`) {
		t.Errorf("payload = %s", b)
	}
}
