//go:build js || ios || android

package state

import (
	"context"
	"errors"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
)

func (*AppState) WatchBackendReleases(*core.Scope)  {}
func (*AppState) canApplyRelease(DaemonUpdate) bool { return false }
func (*AppState) stageBackend(context.Context, *localdaemon.Handle, DaemonUpdate) (func() (localdaemon.ReplaceResult, error), error) {
	return nil, errors.New("backend updates require a desktop installation")
}
