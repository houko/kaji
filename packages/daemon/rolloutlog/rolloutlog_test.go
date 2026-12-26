//go:build !js

package rolloutlog

import (
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestLogKeepsTheOrderOfSeveralWriters(t *testing.T) {
	home := t.TempDir()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 60 {
				if err := Append(home, protocol.HookRolloutBuildStarted, protocol.HookRollout{Commit: "c1"}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	events, err := Read(home)
	if err != nil || len(events) != size {
		t.Fatalf("%d events, %v; want the last %d", len(events), err, size)
	}
	for i, ev := range events {
		if ev.ID == "" || ev.Rollout.Summary == "" || i > 0 && !ev.Time.After(events[i-1].Time) {
			t.Fatalf("event %d is %+v after %+v", i, ev, events[max(0, i-1)])
		}
	}
	// A damaged log is reported to the reader and does not stop the writer.
	if err := os.WriteFile(Path(home), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(home); err == nil {
		t.Error("a damaged log is read as empty")
	}
	if err := Append(home, protocol.HookRolloutDone, protocol.HookRollout{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	if events, err := Read(home); err != nil || len(events) != 1 {
		t.Errorf("after the damage: %+v, %v", events, err)
	}
}

func TestMergedReadsTheSubjectsOfGitHub(t *testing.T) {
	for message, want := range map[string]protocol.RolloutPullRequest{
		"Merge pull request #743 from acme/feat/x\n\nfeat: a welcome\n\nMore.": {Number: 743, Title: "feat: a welcome", URL: "https://github.com/acme/app/pull/743"},
		"fix(chat): keep the buttons (#742)\n\n* one (#7)":                     {Number: 742, Title: "fix(chat): keep the buttons", URL: "https://github.com/acme/app/pull/742"},
		"Merge remote-tracking branch 'origin/main' into HEAD":                 {},
		"fix #12 in the parser":                                                {},
	} {
		got, ok := Merged("acme/app", message)
		if ok != (want.Number != 0) || got.Number != want.Number || ok && got != want {
			t.Errorf("%q: %+v, %v", message, got, ok)
		}
	}
}

// The output of a build can be long, and its end names the cause.
func TestAppendKeepsTheEndOfALongError(t *testing.T) {
	home := t.TempDir()
	long := strings.Repeat("x", 5000) + "the cause"
	hosts := []protocol.RolloutHost{{Name: "a", Reason: long}}
	if err := Append(home, protocol.HookRolloutFailed, protocol.HookRollout{Error: long, Host: &hosts[0], Hosts: hosts, Nodes: []protocol.HookRolloutNode{{Detail: long}}}); err != nil {
		t.Fatal(err)
	}
	events, err := Read(home)
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %v, %v", events, err)
	}
	r := events[0].Rollout
	for _, got := range []string{r.Error, r.Host.Reason, r.Hosts[0].Reason, r.Nodes[0].Detail} {
		if !strings.HasSuffix(got, "the cause") || len(got) > maxError+10 {
			t.Errorf("an error of %d bytes", len(got))
		}
	}
	if hosts[0].Reason != long {
		t.Error("the caller's hosts were changed")
	}
}
