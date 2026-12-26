//go:build !js

package cmdutil

import (
	"errors"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

func TestTargetFromPairingLink(t *testing.T) {
	link, err := relay.EncodePairingURL(protocol.PairingOffer{
		ServerID:        "srv-1",
		DirectURL:       "ws://10.0.0.5:6767/ws",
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
	if tgt.URL != "ws://10.0.0.5:6767/ws" || tgt.AuthToken != "offer-token" {
		t.Fatalf("primary = %+v", tgt)
	}
	// {"v":1,"serverId":"srv-1","relayUrl":"wss://relay.example.test/ws","publicKey":"cHVibGljLWtleQ"}, as a relay-only host made it.
	if _, err := targetFromHost("kaji://pair?offer=eyJ2IjoxLCJzZXJ2ZXJJZCI6InNydi0xIiwicmVsYXlVcmwiOiJ3c3M6Ly9yZWxheS5leGFtcGxlLnRlc3Qvd3MiLCJwdWJsaWNLZXkiOiJjSFZpYkdsakxXdGxlUSJ9", ""); !errors.Is(err, ErrNoPairingAddress) {
		t.Fatalf("relay-only link: %v", err)
	}
	explicit, _ := targetFromHost(link, "cli-token")
	if explicit.AuthToken != "cli-token" {
		t.Fatal("--token must override the offer token")
	}
	plain, _ := targetFromHost("10.0.0.5:7000", "")
	if plain.URL != "ws://10.0.0.5:7000/ws" {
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

func TestTargetOverSSH(t *testing.T) {
	const host = "ssh://dev@build-box:2222?daemonPort=7000"
	tgt, err := targetFromHost(" "+host+" ", "token")
	if err != nil || tgt.URL != host || tgt.AuthToken != "token" {
		t.Fatalf("target = %+v, %v", tgt, err)
	}
	if _, err := targetFromHost("ssh://dev:secret@build-box", ""); err == nil {
		t.Fatal("accepted an address that ssh cannot use")
	}
	t.Setenv("KAJI_HOME", "")
	for host, remote := range map[string]bool{host: true, "ssh://dev@localhost:2222": true, "127.0.0.1:6767": false} {
		t.Setenv("KAJI_HOST", host)
		if got := targetsRemoteHost(); got != remote {
			t.Errorf("targetsRemoteHost with %s = %v", host, got)
		}
	}
}
