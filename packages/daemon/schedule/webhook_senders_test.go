//go:build !js

package schedule

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The signatures are the examples that Slack's and Standard Webhooks' documentation publish, so they do not only agree with our own signing.
func TestVerifyWebhookPublishedExamples(t *testing.T) {
	slackBody := "token=xyzz0WbapA4vBCDEFasx0q6G&team_id=T1DC2JH3J&team_domain=testteamnow&channel_id=G8PSS9T3V&channel_name=foobar&user_id=U2CERLKJA&user_name=roadrunner&command=%2Fwebhook-collect&text=&response_url=https%3A%2F%2Fhooks.slack.com%2Fcommands%2FT1DC2JH3J%2F397700885554%2F96rGlfmibIGlgcZRskXaIFfN&trigger_id=398738663015.47445629121.803a0bc887a14d10d2c447fce8b6703c"
	cases := []struct {
		name, preset, secret, body string
		at                         int64
		header                     http.Header
	}{
		{"slack", protocol.WebhookPresetSlack, "8f742231b10e8888abcd99yyyzzz85a5", slackBody, 1531420618, http.Header{
			slackTimestampHeader: {"1531420618"},
			slackSignatureHeader: {"v0=a2114d57b48eac39b9ad189dd8316235a7b4a8d21a10bd27519666489c69b503"},
		}},
		{"standard", protocol.WebhookPresetStandard, "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", `{"test": 2432232314}`, 1614265330, http.Header{
			standardIDHeader:   {"msg_p5jXN8AQM9LWM0D4loKWxJek"},
			standardTimeHeader: {"1614265330"},
			standardSigHeader:  {"v1,Ceo5qEr07ixe2NLpvHk3FH9bwy/WavXrAFQ/9tdO6mc= v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="},
		}},
		{"svix", protocol.WebhookPresetStandard, "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", `{"test": 2432232314}`, 1614265330, http.Header{
			svixIDHeader:   {"msg_p5jXN8AQM9LWM0D4loKWxJek"},
			svixTimeHeader: {"1614265330"},
			svixSigHeader:  {"v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE="},
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			now := time.Unix(c.at, 0)
			if err := VerifyWebhook(c.preset, c.secret, c.header, []byte(c.body), now); err != nil {
				t.Fatal(err)
			}
			if err := VerifyWebhook(c.preset, c.secret, c.header, []byte(c.body+" "), now); WebhookRefusal(err) != protocol.WebhookRefusedSignature {
				t.Fatalf("changed body: %v", err)
			}
			if err := VerifyWebhook(c.preset, c.secret, c.header, []byte(c.body), now.Add(6*time.Minute)); WebhookRefusal(err) != protocol.WebhookRefusedStale {
				t.Fatalf("captured delivery sent again: %v", err)
			}
			if err := VerifyWebhook(c.preset, c.secret, http.Header{}, []byte(c.body), now); WebhookRefusal(err) != protocol.WebhookRefusedUnsigned {
				t.Fatalf("no signature: %v", err)
			}
		})
	}
}

func TestVerifyStripeWithTwoSecrets(t *testing.T) {
	now := time.Now()
	body := []byte(`{"id":"evt_1","type":"invoice.paid"}`)
	old, _ := WebhookTestDelivery(protocol.WebhookPresetStripe, "whsec_old", "invoice.paid", "evt_1", now)
	h := signStripe("whsec_new", "", body, "1700000000")
	// Stripe signs with both secrets while one replaces the other.
	h.Set(stripeSignatureHeader, h.Get(stripeSignatureHeader)+",v1=00ff,v0=abcd")
	if err := VerifyWebhook(protocol.WebhookPresetStripe, "whsec_new", h, body, time.Unix(1700000000, 0)); err != nil {
		t.Fatal(err)
	}
	if err := VerifyWebhook(protocol.WebhookPresetStripe, "whsec_new", old, body, now); !errors.Is(err, errWebhookBadSignature) {
		t.Fatalf("the replaced secret: %v", err)
	}
	h.Set(stripeSignatureHeader, "t=1700000000,v0=abcd")
	if err := VerifyWebhook(protocol.WebhookPresetStripe, "whsec_new", h, body, time.Unix(1700000000, 0)); !errors.Is(err, errWebhookUnsigned) {
		t.Fatalf("only an unknown scheme: %v", err)
	}
}

// Every sender's test delivery passes its own check and names the event the trigger waits for.
func TestWebhookTestDeliveryOfEverySender(t *testing.T) {
	now := time.Now()
	for _, preset := range protocol.WebhookPresets {
		for _, filter := range []string{"", "pull_request.opened"} {
			var filters []string
			if filter != "" {
				filters = []string{filter}
			}
			secret := "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"
			event := WebhookTestEvent(preset, filters)
			h, body := WebhookTestDelivery(preset, secret, event, "test-1", now)
			if err := VerifyWebhook(preset, secret, h, body, now); err != nil {
				t.Fatalf("%s: %v", preset, err)
			}
			ev := ExtractWebhookEvent(preset, h, body, now)
			if ev.DeliveryID != "test-1" || ev.Name() != event || !protocol.WebhookEventMatches(filters, ev.Event, ev.Action) || IsWebhookPing(preset, ev) {
				t.Fatalf("%s %q: %+v", preset, event, ev)
			}
		}
	}
}

func TestSlackAddressCheckIsAnswered(t *testing.T) {
	body := []byte(`{"type":"url_verification","challenge":"3eZbrw1aBm2rZgRNFdxV2595E9CY3gmdALWMmHkvFXO7tYXAYM8P"}`)
	ev := ExtractWebhookEvent(protocol.WebhookPresetSlack, http.Header{}, body, time.Now())
	if !IsWebhookPing(protocol.WebhookPresetSlack, ev) || WebhookChallenge(protocol.WebhookPresetSlack, ev, body) != "3eZbrw1aBm2rZgRNFdxV2595E9CY3gmdALWMmHkvFXO7tYXAYM8P" {
		t.Fatalf("event %+v", ev)
	}
	body = []byte(`{"type":"event_callback","event_id":"Ev1","event":{"type":"app_mention","user":"U1","challenge":"no"},"challenge":"no"}`)
	ev = ExtractWebhookEvent(protocol.WebhookPresetSlack, http.Header{}, body, time.Now())
	if ev.Event != "app_mention" || ev.DeliveryID != "Ev1" || ev.Sender != "U1" || IsWebhookPing(protocol.WebhookPresetSlack, ev) || WebhookChallenge(protocol.WebhookPresetSlack, ev, body) != "" {
		t.Fatalf("event %+v", ev)
	}
}

func TestCheckSenderSecret(t *testing.T) {
	for _, c := range []struct {
		preset, secret string
		ok             bool
	}{
		{protocol.WebhookPresetStripe, "whsec_x", true},
		{protocol.WebhookPresetSlack, "8f742231", true},
		{protocol.WebhookPresetStandard, "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", true},
		{protocol.WebhookPresetStandard, "MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", true},
		{protocol.WebhookPresetStandard, "whsec_", false},
		{protocol.WebhookPresetStandard, "whsec_not-base64!", false},
		{protocol.WebhookPresetStripe, "two words", false},
		{protocol.WebhookPresetGitHub, "mine", false},
	} {
		if err := CheckSenderSecret(c.preset, c.secret); (err == nil) != c.ok {
			t.Errorf("%s %q: %v", c.preset, c.secret, err)
		}
	}
}
