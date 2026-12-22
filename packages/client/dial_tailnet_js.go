package client

import (
	"context"
	"errors"

	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
)

// A stored native host must never fall through to an unauthenticated browser dial.
func TailnetDialer(*tailnet.Node, string, string) func(context.Context) (relay.Transport, error) {
	return func(context.Context) (relay.Transport, error) {
		return nil, errors.New("Tailscale requires the native Kaji app")
	}
}
