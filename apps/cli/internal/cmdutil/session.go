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

// ResolveSession accepts a full ID, an ID prefix (with or without the "se-" prefix) or an exact title, like Paseo's session lookup.
func ResolveSession(ctx context.Context, cl *client.Client, ref string) (protocol.SessionSnapshot, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return protocol.SessionSnapshot{}, errors.New("session ID is required")
	}
	if snap, err := cl.GetSession(ctx, ref); err == nil {
		return snap, nil
	}
	list, err := cl.ListSessions(ctx, "", true)
	if err != nil {
		return protocol.SessionSnapshot{}, err
	}
	return matchSession(list, ref)
}

func matchSession(list []protocol.SessionSnapshot, ref string) (protocol.SessionSnapshot, error) {
	var byPrefix, byTitle []protocol.SessionSnapshot
	for _, a := range list {
		if a.ID == ref {
			return a, nil
		}
		if strings.HasPrefix(a.ID, ref) || strings.HasPrefix(a.ID, "se-"+ref) {
			byPrefix = append(byPrefix, a)
		}
		if strings.EqualFold(strings.TrimSpace(a.Title), ref) {
			byTitle = append(byTitle, a)
		}
	}
	for _, cands := range [][]protocol.SessionSnapshot{byPrefix, byTitle} {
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
			return protocol.SessionSnapshot{}, fmt.Errorf("session %q is ambiguous: %s", ref, strings.Join(ids, ", "))
		}
	}
	return protocol.SessionSnapshot{}, fmt.Errorf("session not found: %s (use \"kaji ls -a%s\" to list sessions)", ref, OnArg())
}

// AmbientTargetsDaemon reports whether KAJI_SESSION_ID / KAJI_WORKSPACE_ID describe the daemon this command talks to. They belong to the daemon that launched the process, so a command aimed elsewhere with --host, --home or --on has no caller there.
func AmbientTargetsDaemon() bool {
	return FlagHost == "" && FlagHome == "" && FlagOn == ""
}

// ResolveCallerSessionID returns the session running this command ($KAJI_SESSION_ID) after confirming the daemon knows it, or "".
func ResolveCallerSessionID(ctx context.Context, cl *client.Client) string {
	id := strings.TrimSpace(os.Getenv("KAJI_SESSION_ID"))
	if id == "" || !AmbientTargetsDaemon() {
		return ""
	}
	ag, err := cl.GetSession(ctx, id)
	if err != nil || ag.ID != id {
		return ""
	}
	return id
}
