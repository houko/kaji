//go:build !js

package daemoncmd

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

func TestOfferThroughAnyTLS(t *testing.T) {
	const server = "anytls://secret@home.example.com:8443/"
	for _, c := range []struct{ name, direct, tailnet, link, want string }{
		{"address of the daemon", "ws://192.168.1.10:6767/ws", "", server, server + "?daemon=192.168.1.10%3A6767"},
		{"address in the link", "ws://127.0.0.1:6767/ws", "", server + "?daemon=10.0.0.2", server + "?daemon=10.0.0.2%3A6767"},
		{"instead of Tailscale", "", "ws://100.64.0.2:6767/relay/ws", server + "?daemon=10.0.0.2", server + "?daemon=10.0.0.2%3A6767"},
		{"only on loopback", "ws://127.0.0.1:6767/ws", "", server, ""},
		{"no password", "ws://192.168.1.10:6767/ws", "", "anytls://home.example.com:8443/", ""},
		{"another scheme", "ws://192.168.1.10:6767/ws", "", "wss://home.example.com", ""},
	} {
		_, link, err := OfferThroughAnyTLS(protocol.PairingOffer{ServerID: "srv", DirectURL: c.direct, TailnetURL: c.tailnet, DaemonPublicKey: "k", AuthToken: "invitation"}, c.link)
		if c.want == "" {
			if err == nil {
				t.Errorf("%s: no error", c.name)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		offer, err := relay.DecodePairingURL(link)
		if err != nil || offer.DirectURL != c.want || offer.TailnetURL != "" || offer.AuthToken != "invitation" || offer.ServerID != "srv" {
			t.Errorf("%s: offer %+v, %v", c.name, offer, err)
		}
	}
}
