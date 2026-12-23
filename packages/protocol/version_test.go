package protocol

import (
	"errors"
	"strings"
	"testing"
)

func TestNegotiateProtocol(t *testing.T) {
	for _, tc := range []struct {
		name           string
		client, daemon ProtocolRange
		want           int
		upgrade        string
	}{
		{name: "same", client: ProtocolRange{2, 3}, daemon: ProtocolRange{2, 3}, want: 3},
		{name: "client one ahead", client: ProtocolRange{2, 4}, daemon: ProtocolRange{2, 3}, want: 3},
		{name: "client one behind", client: ProtocolRange{1, 2}, daemon: ProtocolRange{2, 3}, want: 2},
		{name: "daemon without a range", client: ProtocolRange{1, 2}, daemon: AnnouncedProtocols(0, 1), want: 1},
		{name: "daemon without a version", client: ProtocolRange{1, 2}, daemon: AnnouncedProtocols(0, 0), want: 1},
		{name: "daemon too old", client: ProtocolRange{3, 4}, daemon: ProtocolRange{1, 2}, upgrade: "upgrade the daemon"},
		{name: "client too old", client: ProtocolRange{1, 1}, daemon: ProtocolRange{2, 3}, upgrade: "upgrade the app or CLI"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NegotiateProtocol(tc.client, tc.daemon)
			if tc.upgrade == "" {
				if err != nil || got != tc.want {
					t.Fatalf("got %d, %v; want %d", got, err, tc.want)
				}
				return
			}
			var mismatch *ProtocolMismatchError
			if !errors.As(err, &mismatch) || !strings.Contains(err.Error(), tc.upgrade) {
				t.Fatalf("got %d, %v; want %q", got, err, tc.upgrade)
			}
		})
	}
}
