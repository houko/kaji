//go:build !js

package server

import (
	"slices"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Settings changed one right after the other are served at the same time. The providers the daemon then runs with must have all of them.
func TestProvidersFollowParallelConfigChanges(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	var ids []string
	for _, e := range providers.ACPCatalog() {
		if e.Plugin == "" && !providers.IsBuiltinProvider(e.ID) {
			ids = append(ids, e.ID)
		}
	}
	if len(ids) < 4 {
		t.Fatalf("too few ACP presets: %v", ids)
	}
	for _, group := range slices.Collect(slices.Chunk(ids, 4)) {
		var wg sync.WaitGroup
		for _, id := range group {
			wg.Go(func() {
				d.handleSessionRPC(t.Context(), newIdleClient(id), sessionRequest(t, protocol.MsgACPCatalogAddReq, protocol.ACPCatalogAddRequest{ID: id}))
			})
		}
		wg.Wait()
		for _, id := range group {
			if _, ok := d.providers.Get(id); !ok {
				t.Fatalf("%s is in the config, but the daemon runs without it", id)
			}
		}
	}
}
