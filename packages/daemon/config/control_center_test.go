//go:build !js

package config

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// `kaji daemon config set control_center...` is how a daemon becomes the control center.
func TestControlCenterSetByDottedPath(t *testing.T) {
	home := t.TempDir()
	mgr, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	for path, raw := range map[string]string{
		"control_center.enabled":         "true",
		"control_center.webhook_url":     "http://127.0.0.1:9000/muse",
		"control_center.secret":          "s3cret",
		"control_center.events":          "[host.offline, session.question]",
		"control_center.digest_interval": "30m",
		"control_center.listen":          "0.0.0.0:6768",

		"control_center.needs_input_after": "20m",
		"control_center.pressure_after":    "0",
		"control_center.pressure_level":    "warning",
		"control_center.offline_after":     "1m",
		"control_center.digest_unchanged":  "true",
	} {
		if _, err := mgr.SetConfigValue(path, ParseConfigScalar(raw)); err != nil {
			t.Fatalf("set %s: %v", path, err)
		}
	}
	for path, raw := range map[string]string{"control_center.events": "[control.digest]", "control_center.digest_interval": "1s", "control_center.needs_input_after": "1s", "control_center.pressure_level": "high"} {
		if _, err := mgr.SetConfigValue(path, ParseConfigScalar(raw)); err == nil {
			t.Errorf("%s = %s was accepted", path, raw)
		}
	}
	for _, raw := range []string{"6768", "0.0.0.0", "desk.lan:6768", "0.0.0.0:0", "0.0.0.0:http", "http://0.0.0.0:6768", "10.0.0.1:70000"} {
		if _, err := mgr.SetConfigValue("control_center.listen", raw); err == nil {
			t.Errorf("control_center.listen = %s was accepted", raw)
		}
	}
	for _, raw := range []string{"[::]:6768", "localhost:6768", "", "0.0.0.0:6768"} {
		if _, err := mgr.SetConfigValue("control_center.listen", raw); err != nil {
			t.Errorf("control_center.listen = %q: %v", raw, err)
		}
	}
	reopened, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.Config().ControlCenter
	if !got.Enabled || got.Listen != "0.0.0.0:6768" || got.WebhookURL != "http://127.0.0.1:9000/muse" || got.Secret != "s3cret" || !slices.Equal(got.Events, []string{protocol.HookHostOffline, protocol.HookSessionQuestion}) {
		t.Errorf("control center = %+v", got)
	}
	if got.NeedsInputAfter != "20m" || got.PressureAfter != "0" || got.PressureLevel != protocol.PressureWarning || got.OfflineAfter != "1m" || !got.DigestUnchanged {
		t.Errorf("thresholds = %+v", got)
	}
	if d, err := got.Digest(); err != nil || d != 30*time.Minute {
		t.Errorf("digest interval = %s, %v", d, err)
	}
	// "off" is what the docs name, and "0" is read as a number.
	for _, raw := range []string{"off", "0"} {
		if _, err := mgr.SetConfigValue("control_center.digest_interval", ParseConfigScalar(raw)); err != nil {
			t.Errorf("digest interval %s: %v", raw, err)
		} else if d, _ := mgr.Config().ControlCenter.Digest(); d != 0 {
			t.Errorf("digest interval %s = %s", raw, d)
		}
	}
	if !IsSensitiveKey("control_center.secret") {
		t.Error("config get would print the secret")
	}
}
