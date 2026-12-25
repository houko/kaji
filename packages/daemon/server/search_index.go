//go:build !js

package server

import (
	"context"
	"errors"
)

// searchBackfill indexes, in the background, the session timelines recorded before the search index existed (see store.BackfillSearchIndex).
type searchBackfill struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func (d *Daemon) startSearchBackfill() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	d.searchBackfill = searchBackfill{cancel: cancel, done: done}
	go func() {
		defer close(done)
		if err := d.sessions.BackfillSearchIndex(ctx); err != nil && !errors.Is(err, context.Canceled) {
			d.logger().Warn("search index backfill", "err", err)
		}
	}()
}

// stopSearchBackfill stops a running backfill and waits for it to leave the store; the next start resumes it.
func (d *Daemon) stopSearchBackfill() {
	if d.searchBackfill.cancel == nil {
		return
	}
	d.searchBackfill.cancel()
	<-d.searchBackfill.done
}
