//go:build js

package workspace

import (
	"context"
	"io"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// documentViews is false in the browser: its build is public and does without the private viewers.
const documentViews = false

type documentSource func(ctx context.Context) (io.ReadCloser, error)

func documentView(*core.Scope, *state.AppState, string, documentSource, bool, core.Node) core.Node {
	return nil
}
