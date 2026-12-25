//go:build !js

package cmdutil

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ResolveAgent accepts a full ID, an ID prefix (with or without the "ag-" prefix) or an exact title, like Paseo's agent lookup.
func ResolveAgent(ctx context.Context, cl *client.Client, ref string) (protocol.AgentSnapshot, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return protocol.AgentSnapshot{}, errors.New("agent ID is required")
	}
	if snap, err := cl.GetAgent(ctx, ref); err == nil {
		return snap, nil
	}
	list, err := cl.ListAgents(ctx, "", true)
	if err != nil {
		return protocol.AgentSnapshot{}, err
	}
	return matchAgent(list, ref)
}

func matchAgent(list []protocol.AgentSnapshot, ref string) (protocol.AgentSnapshot, error) {
	var byPrefix, byTitle []protocol.AgentSnapshot
	for _, a := range list {
		if a.ID == ref {
			return a, nil
		}
		if strings.HasPrefix(a.ID, ref) || strings.HasPrefix(a.ID, "ag-"+ref) {
			byPrefix = append(byPrefix, a)
		}
		if strings.EqualFold(strings.TrimSpace(a.Title), ref) {
			byTitle = append(byTitle, a)
		}
	}
	for _, cands := range [][]protocol.AgentSnapshot{byPrefix, byTitle} {
		switch len(cands) {
		case 0:
			continue
		case 1:
			return cands[0], nil
		default:
			ids := make([]string, len(cands))
			for i, c := range cands {
				ids[i] = c.ID
			}
			sort.Strings(ids)
			return protocol.AgentSnapshot{}, fmt.Errorf("agent %q is ambiguous: %s", ref, strings.Join(ids, ", "))
		}
	}
	return protocol.AgentSnapshot{}, fmt.Errorf("agent not found: %s (use \"kaji ls -a%s\" to list agents)", ref, OnArg())
}

// AmbientTargetsDaemon reports whether KAJI_AGENT_ID / KAJI_WORKSPACE_ID describe the daemon this command talks to. They belong to the daemon that launched the process, so a command aimed elsewhere with --host, --home or --on has no caller there.
func AmbientTargetsDaemon() bool {
	return FlagHost == "" && FlagHome == "" && FlagOn == ""
}

// ResolveCallerAgentID returns the agent running this command ($KAJI_AGENT_ID) after confirming the daemon knows it, or "".
func ResolveCallerAgentID(ctx context.Context, cl *client.Client) string {
	id := strings.TrimSpace(os.Getenv("KAJI_AGENT_ID"))
	if id == "" || !AmbientTargetsDaemon() {
		return ""
	}
	ag, err := cl.GetAgent(ctx, id)
	if err != nil || ag.ID != id {
		return ""
	}
	return id
}
