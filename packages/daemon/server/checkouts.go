//go:build !js

package server

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/sync/errgroup"
)

// checkoutReads bounds how many workspaces are read at once.
const checkoutReads = 8

// readCheckouts fills in the checkout status of every workspace of list. A status runs git several times and may ask the forge for a pull request, so workspaces read one after another would outlast the time a client gives the list.
func (d *Daemon) readCheckouts(ctx context.Context, list []protocol.Workspace) {
	var g errgroup.Group
	g.SetLimit(checkoutReads)
	for i := range list {
		g.Go(func() error {
			if st, err := d.git.ReadStatus(ctx, list[i].Cwd, list[i].BaseBranch); err == nil {
				list[i].CheckoutStatus = &st
			}
			return nil
		})
	}
	_ = g.Wait()
}
