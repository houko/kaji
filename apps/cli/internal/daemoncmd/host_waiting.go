//go:build !js

package daemoncmd

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// What a session waits on, most urgent first, as the app orders it.
var waitReasons = []string{"permission", "question", "failed", "usage_limit"}

type hostWait struct {
	WorkspaceID string    `json:"workspaceId"`
	Workspace   string    `json:"workspace"`
	SessionID   string    `json:"sessionId"`
	Session     string    `json:"session"`
	Reason      string    `json:"reason"` // permission | question | failed | usage_limit
	Since       time.Time `json:"since"`
	Command     string    `json:"command"` // answers the wait, or shows what went wrong
}

type hostWaits struct {
	HostID  string     `json:"hostId"` // empty for the daemon the command talks to
	Name    string     `json:"name"`
	Status  string     `json:"status"`
	Error   string     `json:"error,omitempty"`
	Waiting []hostWait `json:"waiting"`
}

// newHostWaitingCmd answers which computer waits for the user, over the daemon and every connected host.
func newHostWaitingCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "waiting",
		Short: "Show what waits for you on this daemon and on every connected host",
		Long:  "List the sessions that wait for you to act on this daemon and every connected host: a permission prompt, a question, an unread error or a usage limit. Snoozed and archived workspaces are left out. The command beside each one answers it from here; kaji permit ls and kaji question ls, with the same --on, show what is asked.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				hosts, err := cl.ListHubHosts(ctx)
				if err != nil {
					return err
				}
				here, err := waitsOn(cl.Call, ctx)
				if err != nil {
					return err
				}
				out := make([]hostWaits, 1+len(hosts))
				out[0] = hostWaits{Name: cmdutil.FirstNonEmpty(cl.ServerInfo().Hostname, "this daemon"), Status: "online", Waiting: here}
				var wg sync.WaitGroup
				for i, h := range hosts {
					row := &out[i+1]
					*row = hostWaits{HostID: h.ID, Name: h.Name, Status: h.Status, Error: h.Error, Waiting: []hostWait{}}
					if h.Status != "online" {
						if row.Error == "" && !h.Disabled {
							row.Error = "not connected yet"
						}
						continue
					}
					wg.Go(func() {
						// A host that hangs must not hold back the others.
						ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
						defer cancel()
						waiting, err := waitsOn(func(ctx context.Context, msgType string, req, res any) error {
							return cl.RouteCall(ctx, h.ID, msgType, req, res)
						}, ctx)
						if err != nil {
							row.Status, row.Error = "offline", err.Error()
							return
						}
						row.Status, row.Error, row.Waiting = "online", "", waiting
					})
				}
				wg.Wait()
				var ids []string
				for _, h := range out {
					for i := range h.Waiting {
						w := &h.Waiting[i]
						w.Command += cmdutil.OnHostArg(h.HostID)
						ids = append(ids, w.SessionID)
					}
				}
				cmdutil.PrintOutputIDs(out, ids, func() { printHostWaits(out) })
				return nil
			})
		},
	}
}

func printHostWaits(hosts []hostWaits) {
	var rows [][]string
	for _, h := range hosts {
		for _, w := range h.Waiting {
			rows = append(rows, []string{h.Name, w.Reason, time.Since(w.Since).Round(time.Second).String(), w.Workspace, w.SessionID, cmdutil.OneLine(w.Session, 40), w.Command})
		}
	}
	if len(rows) == 0 {
		fmt.Println("Nothing waits for you.")
	} else {
		cmdutil.PrintTable([]string{"HOST", "WAITS ON", "FOR", "WORKSPACE", "SESSION ID", "SESSION", "ANSWER WITH"}, rows)
	}
	for _, h := range hosts {
		if h.Status != "online" {
			status := h.Status
			if status == "error" {
				status = "refused"
			}
			line := fmt.Sprintf("%s is %s, so what waits there is unknown", h.Name, status)
			if h.Error != "" {
				line += ": " + h.Error
			}
			fmt.Println(line)
		}
	}
}

// waitsOn lists the sessions that wait on the user on the daemon call reaches.
func waitsOn(call func(ctx context.Context, msgType string, req, res any) error, ctx context.Context) ([]hostWait, error) {
	var workspaces []protocol.Workspace
	if err := call(ctx, protocol.MsgFetchWorkspacesReq, map[string]bool{"includeArchived": false}, &workspaces); err != nil {
		return nil, err
	}
	var sessions []protocol.SessionSnapshot
	if err := call(ctx, protocol.MsgFetchSessionsReq, map[string]any{"includeArchived": false}, &sessions); err != nil {
		return nil, err
	}
	return sessionWaits(workspaces, sessions, time.Now()), nil
}

func sessionWaits(workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot, now time.Time) []hostWait {
	byID := make(map[string]protocol.Workspace, len(workspaces))
	for _, w := range workspaces {
		byID[w.ID] = w
	}
	out := []hostWait{}
	for _, a := range sessions {
		w, ok := byID[a.WorkspaceID]
		if a.Archived || !ok || w.Archived || w.IsSnoozed(now) {
			continue
		}
		reason, command := "", ""
		switch protocol.SessionStateBucket(a) {
		case protocol.BucketNeedsInput:
			reason, command = "permission", "kaji permit allow "+a.ID
			switch q := a.PendingQuestions; {
			case len(a.PendingPermissions) > 0:
				command += " " + a.PendingPermissions[0].ID
			case len(q) > 0 && q[0].Kind == "plan":
				reason, command = "question", "kaji question approve "+a.ID
			case len(q) > 0 || strings.HasPrefix(a.AttentionReason, "question:"):
				reason, command = "question", "kaji question answer "+a.ID+" <answer>"
			}
		case protocol.BucketFailed:
			reason, command = "failed", "kaji logs "+a.ID+" --tail 5"
			// The daemon does not continue this one at the reset by itself.
			if lim := a.UsageLimit; lim != nil {
				reason, command = "usage_limit", "kaji session resume "+a.ID
				if lim.ResetAt == nil {
					command += " --now"
				}
			}
		case protocol.BucketWaitingReset:
			reason, command = "usage_limit", "kaji session resume "+a.ID+" --now"
		default:
			continue
		}
		since := a.UpdatedAt
		if a.AttentionRequired && a.AttentionTimestamp != nil {
			since = *a.AttentionTimestamp
		}
		out = append(out, hostWait{WorkspaceID: w.ID, Workspace: w.Title, SessionID: a.ID, Session: cmdutil.FirstNonEmpty(a.Title, a.Provider), Reason: reason, Since: since, Command: command})
	}
	slices.SortStableFunc(out, func(a, b hostWait) int {
		return cmp.Or(cmp.Compare(slices.Index(waitReasons, a.Reason), slices.Index(waitReasons, b.Reason)), a.Since.Compare(b.Since))
	})
	return out
}
