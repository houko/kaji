package state

import (
	"errors"
	"testing"
)

// The daemon's refusals of a hello offer another scan. Anything else is a computer that does not answer, which can be tried again.
func TestHelloRefused(t *testing.T) {
	for text, want := range map[string]bool{
		"invalid authentication token":                              true,
		"password required":                                         true,
		"device credential is unknown or revoked":                   true,
		"pairing invitation is invalid, expired, or already used":   true,
		"dial tcp 192.168.1.4:6767: connect: connection refused":    false,
		"dial tcp 192.168.1.4:6767: i/o timeout":                    false,
		"failed to WebSocket dial: context deadline exceeded":       false,
		"tls: failed to verify certificate: certificate is invalid": false,
	} {
		if got := helloRefused(errors.New(text)); got != want {
			t.Errorf("helloRefused(%q) = %v, want %v", text, got, want)
		}
	}
}
