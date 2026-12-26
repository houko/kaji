//go:build !js

package store

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWebhookLogIsBounded(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ep, err := st.EnsureWebhookEndpoint(protocol.WebhookTargetSchedule, "s1", protocol.WebhookPresetGitHub)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	add := func(at time.Time, result, reason, id string) {
		t.Helper()
		if err := st.AddWebhookLog(ep.ID, protocol.WebhookDelivery{ReceivedAt: at, Result: result, Reason: reason, DeliveryID: id}); err != nil {
			t.Fatal(err)
		}
	}
	list := func(at time.Time) []protocol.WebhookDelivery {
		t.Helper()
		out, err := st.WebhookLog(ep.ID, at)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	add(now, protocol.WebhookResultQueued, "", "a")
	for i := range 3 {
		add(now.Add(time.Duration(i)*time.Second), protocol.WebhookResultRefused, protocol.WebhookRefusedSignature, "")
	}
	add(now.Add(4*time.Second), protocol.WebhookResultRefused, protocol.WebhookRefusedStale, "")
	got := list(now)
	if len(got) != 3 || got[0].Reason != protocol.WebhookRefusedStale || got[0].Count > 1 || got[1].Count != 3 || !got[1].ReceivedAt.Equal(now.Add(2*time.Second)) || got[2].DeliveryID != "a" {
		t.Fatalf("log %+v", got)
	}
	for i := range webhookLogKeep + 5 {
		add(now.Add(time.Minute), protocol.WebhookResultDuplicate, "", "d"+strconv.Itoa(i))
	}
	if got = list(now); len(got) != webhookLogKeep || got[0].DeliveryID != "d"+strconv.Itoa(webhookLogKeep+4) {
		t.Fatalf("%d lines, first %+v", len(got), got[0])
	}
	if got = list(now.Add(webhookLogAge + time.Hour)); len(got) != 0 {
		t.Fatalf("a week later: %d lines", len(got))
	}
	add(now.Add(webhookLogAge+time.Hour), protocol.WebhookResultPing, "", "later")
	if got = list(now); len(got) != 1 {
		t.Fatalf("old lines were kept: %d", len(got))
	}
	if err := st.DeleteWebhookEndpoint(protocol.WebhookTargetSchedule, "s1"); err != nil {
		t.Fatal(err)
	}
	if got = list(now); len(got) != 0 {
		t.Fatalf("the log outlived its endpoint: %+v", got)
	}
}

func TestSenderSecretDoesNotMoveToAnotherSender(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ensure := func(preset string) WebhookEndpoint {
		t.Helper()
		ep, err := st.EnsureWebhookEndpoint(protocol.WebhookTargetSchedule, "s1", preset)
		if err != nil {
			t.Fatal(err)
		}
		return ep
	}
	gh := ensure(protocol.WebhookPresetGitHub)
	if gl := ensure(protocol.WebhookPresetGitLabToken); gl.Secret != gh.Secret {
		t.Fatal("the endpoint's own secret changed")
	}
	ensure(protocol.WebhookPresetStripe)
	if _, err := st.RevealWebhookSecret(gh.ID, true); !errors.Is(err, ErrWebhookSenderSecret) {
		t.Fatalf("a secret was made for Stripe: %v", err)
	}
	if err := st.SetWebhookSecret(gh.ID, "whsec_1"); err != nil {
		t.Fatal(err)
	}
	if ep := ensure(protocol.WebhookPresetStripe); ep.Secret != "whsec_1" || !ep.Revealed {
		t.Fatalf("stored secret %+v", ep)
	}
	if ep := ensure(protocol.WebhookPresetSlack); ep.Secret == "whsec_1" || ep.Revealed || ep.ID != gh.ID {
		t.Fatalf("Stripe's secret moved to Slack: %+v", ep)
	}
	if err := st.SetWebhookSecret("wh-none", "x"); err == nil {
		t.Fatal("a secret was stored for no endpoint")
	}
}
