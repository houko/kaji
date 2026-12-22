//go:build !js

package cmdutil

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

func TestTargetFromPairingLink(t *testing.T) {
	link, err := relay.EncodePairingURL(protocol.PairingOffer{
		ServerID:        "srv-1",
		DirectURL:       "ws://10.0.0.5:6767/ws",
		RelayURL:        "wss://relay.example.test/relay/ws",
		DaemonPublicKey: "cHVibGljLWtleQ",
		AuthToken:       "offer-token",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !isPairingLink(link) || isPairingLink("127.0.0.1:6767") || isPairingLink("ws://host/ws") {
		t.Fatal("isPairingLink misclassified input")
	}
	tgt, err := targetFromHost(link, "")
	if err != nil {
		t.Fatal(err)
	}
	if tgt.primary.URL != "ws://10.0.0.5:6767/ws" || tgt.primary.RelayPublicKey != "" || tgt.primary.AuthToken != "offer-token" {
		t.Fatalf("primary = %+v", tgt.primary)
	}
	if tgt.fallback == nil || tgt.fallback.RelayServerID != "srv-1" || tgt.fallback.URL != "wss://relay.example.test/relay/ws" || tgt.fallback.RelayPublicKey != "cHVibGljLWtleQ" {
		t.Fatalf("fallback = %+v", tgt.fallback)
	}
	explicit, _ := targetFromHost(link, "cli-token")
	if explicit.primary.AuthToken != "cli-token" {
		t.Fatal("--token must override the offer token")
	}
	plain, _ := targetFromHost("10.0.0.5:7000", "")
	if plain.primary.URL != "ws://10.0.0.5:7000/ws" || plain.fallback != nil {
		t.Fatalf("plain = %+v", plain)
	}
	if _, err := targetFromHost("kaji://pair?offer=!!!", ""); err == nil {
		t.Fatal("expected error for a malformed pairing link")
	}
}

func TestEffectiveHostPrecedence(t *testing.T) {
	t.Setenv("KAJI_HOST", "env-host:1")
	t.Setenv("KAJI_HOME", "")
	FlagHost, FlagHome = "", ""
	defer func() { FlagHost, FlagHome = "", "" }()
	if h, err := effectiveHost(false, false); err != nil || h != "env-host:1" {
		t.Fatalf("env fallback: %q %v", h, err)
	}
	FlagHost = "flag-host:2"
	if h, _ := effectiveHost(false, true); h != "flag-host:2" {
		t.Fatalf("flag should win: %q", h)
	}
	FlagHome = "/tmp/kaji-home"
	if _, err := effectiveHost(true, true); err == nil {
		t.Fatal("expected --home/--host conflict")
	}
	if h, err := effectiveHost(true, false); err != nil || h != "" {
		t.Fatalf("--home alone must ignore KAJI_HOST: %q %v", h, err)
	}
	t.Setenv("KAJI_HOME", "/tmp/kaji-home")
	if _, err := effectiveHost(false, false); err == nil {
		t.Fatal("expected KAJI_HOME/KAJI_HOST conflict")
	}
}

func TestTailnetOfferCannotFallBackToOrdinaryCLITransport(t *testing.T) {
	for _, direct := range []string{"", "ws://10.0.0.5:6767/ws"} {
		link, err := relay.EncodePairingURL(protocol.PairingOffer{
			TailnetURL:      "ws://100.64.0.2:6767/relay/ws",
			DirectURL:       direct,
			DaemonPublicKey: "cHVibGljLWtleQ",
			AuthToken:       "offer-token",
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := targetFromHost(link, ""); err == nil {
			t.Fatal("accepted a tailnet invitation without the native dialer")
		}
	}
}
