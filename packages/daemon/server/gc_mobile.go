//go:build ios || android

package server

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A phone has no daemon versions and no build caches.
func buildCaches(context.Context) []string { return nil }

func collectFiles(context.Context, string, protocol.GCConfig, bool) ([]protocol.GCItem, error) {
	return nil, nil
}

func collectCache(context.Context, string, int64, int64, bool) ([]protocol.GCItem, error) {
	return nil, nil
}
