package cmdutil

import (
	"context"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ControlPages returns where the daemon's web pages can be opened, or nil when it is too old to say or this client may not ask.
func ControlPages(ctx context.Context, cl *client.Client) *protocol.ControlPages {
	if !cl.ServerInfo().Features.ControlPages {
		return nil
	}
	pages, err := cl.ControlPages(ctx)
	if err != nil {
		return nil
	}
	return &pages
}
