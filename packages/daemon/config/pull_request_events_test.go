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

func TestGitHubHookNeedsASecret(t *testing.T) {
	mgr, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	set := func(name, raw string) error {
		_, err := mgr.SetConfigValue("pull_request_events.webhook."+name, ParseConfigScalar(raw))
		return err
	}
	if set("listen", "0.0.0.0:6769") == nil {
		t.Error("a port that takes unsigned deliveries was accepted")
	}
	if set("secret", "short") == nil {
		t.Error("a short secret was accepted")
	}
	if err := set("secret", "0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	if set("listen", "hooks.example.com:6769") == nil {
		t.Error("a name was accepted as the address")
	}
	if err := set("listen", "0.0.0.0:6769"); err != nil {
		t.Fatal(err)
	}
	if set("secret", "") == nil {
		t.Error("the secret was removed while the port is open")
	}
	if got := mgr.Config().PullRequestEvents.Webhook; !got.On() || got.Secret != "0123456789abcdef" {
		t.Errorf("webhook = %+v", got)
	}
}
