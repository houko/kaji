//go:build !js

package daemoncmd

import (
	"cmp"
	"errors"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

// OfferThroughAnyTLS replaces the addresses of a pairing offer by the way through an AnyTLS server, and returns the link for it. The user asked for this way, so it also takes the place of a Tailscale address.
func OfferThroughAnyTLS(offer protocol.PairingOffer, link string) (protocol.PairingOffer, string, error) {
	t, err := anytls.ParseURI(link)
	if err != nil {
		return offer, "", err
	}
	t.Daemon = cmp.Or(t.Daemon, anytls.DaemonAddress(offer.DirectURL))
	if t.Daemon == "" {
		return offer, "", errors.New("add this computer's address as the AnyTLS server reaches it: ?daemon=192.168.1.10:6767. The daemon has to listen on that address (kaji onboard --listen)")
	}
	if err := t.Check(); err != nil {
		return offer, "", err
	}
	offer.TailnetURL, offer.DirectURL = "", t.URI()
	encoded, err := relay.EncodePairingURL(offer)
	return offer, encoded, err
}
