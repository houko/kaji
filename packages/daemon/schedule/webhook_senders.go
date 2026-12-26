//go:build !js

package schedule

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Senders that make the signing secret themselves and sign the time with the body, each in its own way.

// senderSignature is a sender's own way to sign: verify checks a delivery, and sign returns the headers of one with the given id.
type senderSignature struct {
	verify func(secret string, h http.Header, payload []byte, now time.Time) error
	sign   func(secret, id string, payload []byte, ts string) http.Header
}

const (
	stripeSignatureHeader  = "Stripe-Signature"
	slackSignatureHeader   = "X-Slack-Signature"
	slackTimestampHeader   = "X-Slack-Request-Timestamp"
	standardIDHeader       = "Webhook-Id"
	standardTimeHeader     = "Webhook-Timestamp"
	standardSigHeader      = "Webhook-Signature"
	svixIDHeader           = "Svix-Id"
	svixTimeHeader         = "Svix-Timestamp"
	svixSigHeader          = "Svix-Signature"
	standardSecretPrefix   = "whsec_"
	slackVerificationEvent = "url_verification"
	senderTolerance        = 5 * time.Minute
	// maxSenderSignatures bounds the signatures one delivery may carry; a sender that is changing its secret sends two.
	maxSenderSignatures = 8
)

var senderSignatures = map[string]senderSignature{
	protocol.WebhookPresetStripe:   {verify: verifyStripe, sign: signStripe},
	protocol.WebhookPresetSlack:    {verify: verifySlack, sign: signSlack},
	protocol.WebhookPresetStandard: {verify: verifyStandard, sign: signStandard},
}

func init() {
	webhookPresets[protocol.WebhookPresetStripe] = webhookPreset{
		id: protocol.WebhookPresetStripe,
		fields: map[string][]webhookSource{
			fieldEvent:      {fromBody("type")},
			fieldDeliveryID: {fromBody("id")},
			fieldSender:     {fromBody("account")},
		},
	}
	webhookPresets[protocol.WebhookPresetSlack] = webhookPreset{
		id: protocol.WebhookPresetSlack,
		fields: map[string][]webhookSource{
			fieldEvent:      {fromBody("event.type"), fromBody("type")},
			fieldDeliveryID: {fromBody("event_id")},
			fieldSender:     {fromBody("event.user")},
		},
		ping: []string{slackVerificationEvent},
	}
	webhookPresets[protocol.WebhookPresetStandard] = webhookPreset{
		id: protocol.WebhookPresetStandard,
		fields: map[string][]webhookSource{
			fieldEvent:      {fromBody("type"), fromBody("eventType"), fromBody("event")},
			fieldDeliveryID: {fromHeader(standardIDHeader), fromHeader(svixIDHeader)},
		},
	}
}

func signedSum(key []byte, parts ...string) []byte {
	mac := hmac.New(sha256.New, key)
	for _, p := range parts {
		mac.Write([]byte(p))
	}
	return mac.Sum(nil)
}

// freshTimestamp checks the signed Unix seconds of a delivery, so a captured one cannot be sent again later.
func freshTimestamp(ts string, now time.Time) error {
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return errWebhookUnsigned
	}
	if math.Abs(now.Sub(time.Unix(sec, 0)).Seconds()) > senderTolerance.Seconds() {
		return errWebhookStale
	}
	return nil
}

// verifyStripe checks "Stripe-Signature: t=<ts>,v1=<hex>[,v1=<hex>]" over "<ts>.<body>".
func verifyStripe(secret string, h http.Header, payload []byte, now time.Time) error {
	var ts string
	var sigs []string
	for _, part := range strings.Split(h.Get(stripeSignatureHeader), ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch {
		case k == "t":
			ts = v
		case k == "v1" && len(sigs) < maxSenderSignatures:
			sigs = append(sigs, v)
		}
	}
	if ts == "" || len(sigs) == 0 {
		return errWebhookUnsigned
	}
	want := signedSum([]byte(secret), ts, ".", string(payload))
	for _, s := range sigs {
		if got, err := hex.DecodeString(s); err == nil && hmac.Equal(got, want) {
			return freshTimestamp(ts, now)
		}
	}
	return errWebhookBadSignature
}

func signStripe(secret, _ string, payload []byte, ts string) http.Header {
	h := http.Header{}
	h.Set(stripeSignatureHeader, "t="+ts+",v1="+hex.EncodeToString(signedSum([]byte(secret), ts, ".", string(payload))))
	return h
}

// verifySlack checks "X-Slack-Signature: v0=<hex>" over "v0:<ts>:<body>".
func verifySlack(secret string, h http.Header, payload []byte, now time.Time) error {
	ts := h.Get(slackTimestampHeader)
	sig, ok := strings.CutPrefix(h.Get(slackSignatureHeader), "v0=")
	if ts == "" || !ok {
		return errWebhookUnsigned
	}
	got, err := hex.DecodeString(sig)
	if err != nil || !hmac.Equal(got, signedSum([]byte(secret), "v0:", ts, ":", string(payload))) {
		return errWebhookBadSignature
	}
	return freshTimestamp(ts, now)
}

func signSlack(secret, _ string, payload []byte, ts string) http.Header {
	h := http.Header{}
	h.Set(slackTimestampHeader, ts)
	h.Set(slackSignatureHeader, "v0="+hex.EncodeToString(signedSum([]byte(secret), "v0:", ts, ":", string(payload))))
	return h
}

// standardKey is the key inside a "whsec_<base64>" secret.
func standardKey(secret string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, standardSecretPrefix))
}

// verifyStandard checks "Webhook-Signature: v1,<base64>[ v1,<base64>]" over "<id>.<ts>.<body>"; Svix sends the same under its own header names.
func verifyStandard(secret string, h http.Header, payload []byte, now time.Time) error {
	id, ts, sigs := h.Get(standardIDHeader), h.Get(standardTimeHeader), h.Get(standardSigHeader)
	if sigs == "" {
		id, ts, sigs = h.Get(svixIDHeader), h.Get(svixTimeHeader), h.Get(svixSigHeader)
	}
	if id == "" || ts == "" || sigs == "" {
		return errWebhookUnsigned
	}
	key, err := standardKey(secret)
	if err != nil {
		return errWebhookBadSignature
	}
	want := signedSum(key, id, ".", ts, ".", string(payload))
	list := strings.Fields(sigs)
	for _, s := range list[:min(len(list), maxSenderSignatures)] {
		v, ok := strings.CutPrefix(s, "v1,")
		if !ok {
			continue
		}
		if got, err := base64.StdEncoding.DecodeString(v); err == nil && hmac.Equal(got, want) {
			return freshTimestamp(ts, now)
		}
	}
	return errWebhookBadSignature
}

func signStandard(secret, id string, payload []byte, ts string) http.Header {
	key, _ := standardKey(secret)
	h := http.Header{}
	h.Set(standardIDHeader, id)
	h.Set(standardTimeHeader, ts)
	h.Set(standardSigHeader, "v1,"+base64.StdEncoding.EncodeToString(signedSum(key, id, ".", ts, ".", string(payload))))
	return h
}

// CheckSenderSecret validates the secret a user copied from a sender's settings.
func CheckSenderSecret(preset, secret string) error {
	switch {
	case !protocol.WebhookSenderSecret(preset):
		return errors.New("this endpoint makes its own secret; rotate it to get a new one")
	case secret == "" || len(secret) > 512 || strings.ContainsAny(secret, " \t\r\n"):
		return errors.New("that is not a signing secret")
	}
	if preset == protocol.WebhookPresetStandard {
		if key, err := standardKey(secret); err != nil || len(key) == 0 {
			return errors.New("a Standard Webhooks secret is whsec_ and base64")
		}
	}
	return nil
}

// WebhookRefusal names why VerifyWebhook refused a delivery (protocol.WebhookRefused*).
func WebhookRefusal(err error) string {
	switch {
	case errors.Is(err, errWebhookStale):
		return protocol.WebhookRefusedStale
	case errors.Is(err, errWebhookBadSignature):
		return protocol.WebhookRefusedSignature
	}
	return protocol.WebhookRefusedUnsigned
}

// WebhookChallenge returns the value Slack wants back when it checks a new request URL, and "" for every other delivery.
func WebhookChallenge(preset string, ev protocol.ScheduleRunTrigger, payload []byte) string {
	if preset != protocol.WebhookPresetSlack || ev.Event != slackVerificationEvent {
		return ""
	}
	var body struct {
		Challenge string `json:"challenge"`
	}
	_ = json.Unmarshal(payload, &body)
	return body.Challenge
}

// defaultTestEvents are the events a test delivery names when the trigger accepts every event.
var defaultTestEvents = map[string]string{
	protocol.WebhookPresetGitHub:      "push",
	protocol.WebhookPresetGitLabToken: "push",
	protocol.WebhookPresetStripe:      "payment_intent.succeeded",
	protocol.WebhookPresetSlack:       "app_mention",
}

// WebhookTestEvent is the event of a test delivery: the first one the trigger accepts, else a usual one of the sender.
func WebhookTestEvent(preset string, filters []string) string {
	if len(filters) > 0 {
		return filters[0]
	}
	if e := defaultTestEvents[preset]; e != "" {
		return e
	}
	return "test"
}

// NewTestDeliveryID returns a random id for one test delivery.
func NewTestDeliveryID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return "test-" + hex.EncodeToString(b[:])
}

// WebhookTestDelivery builds the headers and body of a delivery of event with the given id, signed as preset's sender signs.
func WebhookTestDelivery(preset, secret, event, id string, now time.Time) (http.Header, []byte) {
	name, action := event, ""
	if preset == protocol.WebhookPresetGitHub || preset == protocol.WebhookPresetGitLabToken {
		name, action, _ = strings.Cut(event, ".")
	}
	var doc map[string]any
	extra := http.Header{}
	switch preset {
	case protocol.WebhookPresetGitHub:
		doc = map[string]any{"action": action}
		extra.Set("X-GitHub-Event", name)
		extra.Set("X-GitHub-Delivery", id)
	case protocol.WebhookPresetGitLabToken:
		doc = map[string]any{"object_kind": name, "object_attributes": map[string]any{"action": action}}
		extra.Set("X-Gitlab-Event-UUID", id)
	case protocol.WebhookPresetSlack:
		doc = map[string]any{"type": "event_callback", "event_id": id, "event": map[string]any{"type": name}}
	case protocol.WebhookPresetGenericHMAC:
		doc = map[string]any{"event": name}
		extra.Set("X-Webhook-Event", name)
		extra.Set("X-Webhook-Id", id)
	default:
		doc = map[string]any{"id": id, "type": name}
	}
	payload, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	ts := strconv.FormatInt(now.Unix(), 10)
	h := http.Header{}
	if s, ok := senderSignatures[preset]; ok {
		h = s.sign(secret, id, payload, ts)
	} else {
		header, value := SignWebhook(preset, secret, payload, now.Unix())
		h.Set(header, value)
		if t := WebhookTimestampHeader(preset); t != "" {
			h.Set(t, ts)
		}
	}
	for k, v := range extra {
		h[k] = v
	}
	h.Set("Content-Type", "application/json")
	return h, payload
}
