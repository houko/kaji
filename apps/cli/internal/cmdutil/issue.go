//go:build !js

package cmdutil

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// IssueRef names an issue on the command line: its number on the repository's forge, or its key in Tracker, which is linear or jira.
type IssueRef struct {
	Ref, Tracker string
	number       int
}

// Check reads the reference without asking the daemon.
func (r *IssueRef) Check() error {
	switch r.Tracker {
	case "":
		n, err := strconv.Atoi(strings.TrimPrefix(r.Ref, "#"))
		if err != nil || n <= 0 {
			return fmt.Errorf("--issue must be the number of an issue, or a key with --tracker linear or jira, not %q", r.Ref)
		}
		r.number = n
	case "linear", "jira":
	default:
		return fmt.Errorf("--tracker must be linear or jira, not %q", r.Tracker)
	}
	return nil
}

// Read fetches the issue; dir is the checkout whose forge has it.
func (r *IssueRef) Read(ctx context.Context, cl *client.Client, dir string) (*protocol.ForgeIssue, error) {
	if r.Tracker != "" {
		return r.trackerIssue(ctx, cl)
	}
	it, err := cl.GetForgeItem(ctx, dir, protocol.ForgeItemIssue, r.number)
	if err != nil {
		return nil, err
	}
	return new(it.Issue()), nil
}

// trackerLimit is how many issues a tracker lists at most.
const trackerLimit = 100

// trackerIssue finds the issue in the list the app offers it from, the only one the daemon has.
func (r *IssueRef) trackerIssue(ctx context.Context, cl *client.Client) (*protocol.ForgeIssue, error) {
	list := cl.ListLinearIssues
	if r.Tracker == "jira" {
		list = cl.ListJiraIssues
	}
	issues, err := list(ctx, "all", trackerLimit)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(issues, func(is protocol.ForgeIssue) bool { return strings.EqualFold(is.Identifier, r.Ref) })
	if i < 0 {
		return nil, fmt.Errorf("issue %s is not among the %d issues of %s that changed last", r.Ref, trackerLimit, r.Tracker)
	}
	return &issues[i], nil
}
