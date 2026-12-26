package protocol

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestControlCenterConfig(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": time.Hour, "30m": 30 * time.Minute, "1m": time.Minute, "off": 0, "0": 0, " OFF ": 0} {
		c := ControlCenterConfig{DigestInterval: raw}
		if got, err := c.Digest(); err != nil || got != want || c.Validate() != nil {
			t.Errorf("digest interval %q = %s, %v; want %s", raw, got, err, want)
		}
	}
	if err := (ControlCenterConfig{WebhookURL: "https://example.com/x", Events: ControlEventTypes}).Validate(); err != nil {
		t.Error(err)
	}
	for _, c := range []ControlCenterConfig{
		{DigestInterval: "10s"}, {DigestInterval: "-1h"}, {DigestInterval: "hourly"},
		{WebhookURL: "example.com/hunter2"}, {WebhookURL: "http://%zz/hunter2"},
		{Events: []string{"session.done"}},
		// digest_interval switches the digest.
		{Events: []string{HookControlDigest}},
	} {
		if err := c.Validate(); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%+v: error = %v", c, err)
		}
	}

	on := ControlCenterConfig{Enabled: true, WebhookURL: "http://127.0.0.1:9/x", Secret: "s"}
	hook := on.Webhook()
	for _, e := range []string{HookSessionIdle, HookSessionFailed, HookSessionQuestion, HookHostOffline, HookControlDigest} {
		if !hook.Wants(e) {
			t.Errorf("%s is not sent by default", e)
		}
	}
	if hook.Wants(HookSessionStarted) || hook.Secret != "s" {
		t.Errorf("webhook = %+v", hook)
	}
	on.Events = []string{HookHostOffline}
	if hook := on.Webhook(); hook.Wants(HookSessionIdle) || !hook.Wants(HookControlDigest) || !slices.Equal(on.Events, []string{HookHostOffline}) {
		t.Errorf("webhook with one event = %+v", hook)
	}
	on.Enabled = false
	if hook := on.Webhook(); hook.URL != "" || hook.Wants(HookHostOffline) {
		t.Errorf("a daemon without the role sends to %+v", hook)
	}
}

func TestNormalizeControlTaskKey(t *testing.T) {
	if key, err := NormalizeControlTaskKey("  PROJ-42 "); err != nil || key != "PROJ-42" {
		t.Errorf("key = %q, %v", key, err)
	}
	if _, err := NormalizeControlTaskKey(strings.Repeat("ü", 200)); err != nil {
		t.Error(err)
	}
	for _, key := range []string{"", " \t", "a\nb", strings.Repeat("x", 201)} {
		if got, err := NormalizeControlTaskKey(key); err == nil {
			t.Errorf("%q was accepted as %q", key, got)
		}
	}
}
