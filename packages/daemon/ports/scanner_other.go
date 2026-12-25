//go:build !unix || ios || android

package ports

import (
	"context"
	"path/filepath"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func scanPlatform(_ context.Context, _ []WorkspaceHint) []protocol.ListeningPort {
	return nil
}

func resolveSymlinkWithCache(clean string, _ map[string]string, _ *pathArena, _ *[512]byte, _ bool) string {
	if r, err := filepath.EvalSymlinks(clean); err == nil {
		return r
	}
	return clean
}
