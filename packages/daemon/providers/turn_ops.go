//go:build !js

package providers

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// AskPermissionDetailed asks for a tool permission and returns the full response (denial message, edited input, interrupt flag). It falls back to the decision-only AskPermission callback when the caller did not provide AskPermissionResponse.
func (r TurnRequest) AskPermissionDetailed(ctx context.Context, perm protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
	if r.AskPermissionResponse != nil {
		return r.AskPermissionResponse(ctx, perm)
	}
	dec, err := r.AskPermission(ctx, perm)
	return protocol.PermissionResponseRequest{SessionID: perm.SessionID, PermissionID: perm.ID, Decision: dec}, err
}
