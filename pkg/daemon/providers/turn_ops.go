//go:build !js

package providers

import (
	"context"
	"os"
	"os/exec"
	"sort"

	"github.com/yldm/kaji/pkg/protocol"
)

// AskPermissionDetailed asks for a tool permission and returns the full response (denial message, edited input, interrupt flag). It falls back to the decision-only AskPermission callback when the caller did not provide AskPermissionResponse.
func (r TurnRequest) AskPermissionDetailed(ctx context.Context, perm protocol.AgentPermissionRequest) (protocol.PermissionResponseRequest, error) {
	if r.AskPermissionResponse != nil {
		return r.AskPermissionResponse(ctx, perm)
	}
	dec, err := r.AskPermission(ctx, perm)
	return protocol.PermissionResponseRequest{AgentID: perm.AgentID, PermissionID: perm.ID, Decision: dec}, err
}

// applyTurnEnv appends the agent's per-run environment variables to a provider process. Keys are applied in sorted order so the resulting environment is deterministic; later entries win over inherited values.
func applyTurnEnv(cmd *exec.Cmd, env map[string]string) {
	if len(env) == 0 {
		return
	}
	base := cmd.Env
	if base == nil {
		base = os.Environ()
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		base = append(base, k+"="+env[k])
	}
	cmd.Env = base
}
