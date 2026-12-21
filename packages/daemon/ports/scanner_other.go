//go:build !unix || ios || android

package ports

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func scanPlatform(_ context.Context, _ []WorkspaceHint) []protocol.ListeningPort {
	return nil
}
