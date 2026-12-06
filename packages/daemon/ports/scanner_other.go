//go:build !unix || ios || android

package ports

import (
	"context"

	"github.com/yldm/kaji/packages/protocol"
)

func scanPlatform(_ context.Context, _ []WorkspaceHint) []protocol.ListeningPort {
	return nil
}
