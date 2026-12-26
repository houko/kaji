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
		// needs_input_after switches session.stuck.
		{Events: []string{HookSessionStuck}},
		{NeedsInputAfter: "10s"}, {NeedsInputAfter: "soon"}, {PressureAfter: "-1m"}, {PressureAfter: "off"}, {OfflineAfter: "off"}, {PressureLevel: "none"},
	} {
		if err := c.Validate(); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%+v: error = %v", c, err)
		}
	}

	on := ControlCenterConfig{Enabled: true, WebhookURL: "http://127.0.0.1:9/x", Secret: "s"}
	hook := on.Webhook()
	for _, e := range []string{HookSessionIdle, HookSessionFailed, HookSessionQuestion, HookSessionStuck, HookHostOffline, HookHostOnline, HookHostPressure, HookPRMerged, HookControlDigest} {
		if !hook.Wants(e) {
			t.Errorf("%s is not sent by default", e)
		}
	}
	if hook.Wants(HookSessionFinished) || hook.Wants(HookSessionState) || hook.Secret != "s" {
		t.Errorf("webhook = %+v", hook)
	}
	on.Events = []string{HookHostOffline}
	if hook := on.Webhook(); hook.Wants(HookSessionIdle) || !hook.Wants(HookControlDigest) || !hook.Wants(HookSessionStuck) || !slices.Equal(on.Events, []string{HookHostOffline}) {
		t.Errorf("webhook with one event = %+v", hook)
	}
	on.Enabled = false
	if hook := on.Webhook(); hook.URL != "" || hook.Wants(HookHostOffline) {
		t.Errorf("a daemon without the role sends to %+v", hook)
	}
}

func TestControlCenterThresholds(t *testing.T) {
	read := func(c ControlCenterConfig) [3]time.Duration {
		t.Helper()
		stuck, err1 := c.StuckAfter()
		pressure, err2 := c.PressureSustain()
		offline, err3 := c.OfflineGrace()
		if err1 != nil || err2 != nil || err3 != nil || c.Validate() != nil {
			t.Errorf("%+v: %v, %v, %v, %v", c, err1, err2, err3, c.Validate())
		}
		return [3]time.Duration{stuck, pressure, offline}
	}
	if got := read(ControlCenterConfig{}); got != [3]time.Duration{10 * time.Minute, 5 * time.Minute, 15 * time.Second} {
		t.Errorf("defaults = %v", got)
	}
	if got := read(ControlCenterConfig{NeedsInputAfter: "1h", PressureAfter: "30s", OfflineAfter: "2m"}); got != [3]time.Duration{time.Hour, 30 * time.Second, 2 * time.Minute} {
		t.Errorf("configured = %v", got)
	}
	if got := read(ControlCenterConfig{NeedsInputAfter: "off", PressureAfter: "0", OfflineAfter: "0"}); got != [3]time.Duration{} {
		t.Errorf("switched off = %v", got)
	}
	if c := (ControlCenterConfig{}); c.ReportsPressure(PressureWarning) || !c.ReportsPressure(PressureSevere) {
		t.Error("only a severe pressure is reported by default")
	}
	if c := (ControlCenterConfig{PressureLevel: PressureWarning}); !c.ReportsPressure(PressureWarning) || !c.ReportsPressure(PressureSevere) || c.ReportsPressure(PressureNone) {
		t.Error("pressure_level: warning reports both levels")
	}
}

func TestSessionNeedsInputSince(t *testing.T) {
	at := func(minute int) time.Time { return time.Date(2026, 12, 26, 9, minute, 0, 0, time.UTC) }
	look := at(1)
	for name, tc := range map[string]struct {
		snap SessionSnapshot
		want time.Time
	}{
		"nothing open":       {SessionSnapshot{AttentionTimestamp: &look}, time.Time{}},
		"the oldest request": {SessionSnapshot{AttentionTimestamp: &look, PendingPermissions: []SessionPermissionRequest{{CreatedAt: at(9)}, {CreatedAt: at(5)}}, PendingQuestions: []SessionQuestionRequest{{CreatedAt: at(7)}}}, at(5)},
		"only a mark":        {SessionSnapshot{AttentionRequired: true, AttentionReason: AttentionPermission, AttentionTimestamp: &look}, look},
	} {
		got := SessionNeedsInputSince(tc.snap)
		if tc.want.IsZero() != (got == nil) || got != nil && !got.Equal(tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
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
