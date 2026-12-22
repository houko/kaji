//go:build !js

package state

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSavedRelayHostsAreNeverDialed(t *testing.T) {
	hosts := decodeSavedHosts(`[
		{"id":"relay-only","name":"Office","url":"wss://relay.example.test/ws","relayUrl":"wss://relay.example.test/ws","pubKey":"k"},
		{"id":"lan","name":"Desk","url":"ws://192.168.1.20:6767/ws","relayUrl":"wss://relay.example.test/ws","pubKey":"k"},
		{"id":"tail","name":"Phone","url":"ws://100.64.0.2:6767/relay/ws","pubKey":"k","transport":"tailscale"}
	]`)
	if len(hosts) != 3 {
		t.Fatalf("hosts = %+v", hosts)
	}
	s := &AppState{}
	if url, err := s.resolveDialURL(hosts[0]); !errors.Is(err, errHostNeedsPairing) || url != "" {
		t.Fatalf("relay-only host resolved to %q, %v", url, err)
	}
	for i, want := range map[int]string{1: "ws://192.168.1.20:6767/ws", 2: "ws://100.64.0.2:6767/relay/ws"} {
		if url, err := s.resolveDialURL(hosts[i]); err != nil || url != want {
			t.Errorf("%s resolved to %q, %v", hosts[i].ID, url, err)
		}
	}
	// A hub host saved with only a relay address reaches the app without a URL.
	if h := hubHostEntry(protocol.ConnectedHost{ID: "h", Name: "Hub"}); h.URL != "" {
		t.Fatalf("hub host URL = %q", h.URL)
	}
}

// The keychain entry name of a paired host is part of what earlier versions saved.
func TestHostCredentialAccountIsStable(t *testing.T) {
	h := HostEntry{ID: "tail", URL: "ws://100.64.0.2:6767/relay/ws", Token: "secret", PubKey: "k", Transport: "tailscale"}
	want := fmt.Sprintf("host-%x", sha256.Sum256([]byte("tail\x00ws://100.64.0.2:6767/relay/ws|||k|tailscale||0|0")))
	if got := h.credentialAccount(); got != want {
		t.Fatalf("credential account = %s, want %s", got, want)
	}
}
