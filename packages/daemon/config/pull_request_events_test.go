//go:build !js

package config

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPullRequestEventsSetByDottedPath(t *testing.T) {
	home := t.TempDir()
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if got := mgr.Config().PullRequestEvents.Events("acme/app"); !slices.Equal(got, protocol.PullRequestEventTypes) {
		t.Errorf("events without a config = %v, want all", got)
	}
	for path, raw := range map[string]string{
		"pull_request_events.interval": "1m",
		"pull_request_events.repos":    "[{repo: acme/app, events: [pr.merged]}, {repo: golang/go, enabled: false}]",
	} {
		if _, err := mgr.SetConfigValue(path, ParseConfigScalar(raw)); err != nil {
			t.Fatalf("set %s: %v", path, err)
		}
	}
	for path, raws := range map[string][]string{
		"pull_request_events.interval": {"5s", "often"},
		"pull_request_events.repos":    {"[{repo: acme}]", "[{repo: ../..}]", "[{repo: 'a/b?c'}]", "[{repo: a/b}, {repo: A/B}]", "[{repo: a/b, events: [session.idle]}]"},
	} {
		for _, raw := range raws {
			if _, err := mgr.SetConfigValue(path, ParseConfigScalar(raw)); err == nil {
				t.Errorf("%s = %s was accepted", path, raw)
			}
		}
	}
	reopened, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.Config().PullRequestEvents
	if d, err := got.Every(); err != nil || d != time.Minute {
		t.Errorf("interval = %s, %v", d, err)
	}
	if ev := got.Events("Acme/App"); !slices.Equal(ev, []string{protocol.HookPRMerged}) {
		t.Errorf("events of acme/app = %v", ev)
	}
	if ev := got.Events("golang/go"); len(ev) != 0 {
		t.Errorf("events of a repository that is switched off = %v", ev)
	}
}
