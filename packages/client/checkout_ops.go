package client

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/google/uuid"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// checkoutDiffSubscriptions routes pushed diff updates to their subscription's callback. Its zero value is ready to use.
type checkoutDiffSubscriptions struct {
	mu        sync.Mutex
	callbacks map[string]func(protocol.CheckoutDiffResponse)
}

func (c *Client) dispatchCheckoutDiffUpdate(data json.RawMessage) {
	var ev protocol.CheckoutDiffUpdate
	if json.Unmarshal(data, &ev) != nil {
		return
	}
	c.diffSubs.mu.Lock()
	fn := c.diffSubs.callbacks[ev.SubscriptionID]
	c.diffSubs.mu.Unlock()
	if fn != nil {
		fn(ev.Diff)
	}
}

// checkoutOpError turns a typed checkout failure into a *protocol.CheckoutError.
func checkoutOpError(resp protocol.CheckoutOpResponse) error {
	if resp.Success {
		return nil
	}
	if resp.Error != nil {
		return resp.Error
	}
	return &protocol.CheckoutError{Code: protocol.CheckoutErrUnknown, Message: "checkout operation failed"}
}

// rpcError rebuilds a typed RPC failure a daemon attaches to an error reply, or returns the error text.
func rpcError(resp protocol.SessionMessage) error {
	if protocol.IsKilnErrorCode(resp.Code) {
		var ke protocol.KilnError
		if len(resp.Data) > 0 && json.Unmarshal(resp.Data, &ke) == nil && ke.Code != "" {
			return &ke
		}
		return &protocol.KilnError{Code: resp.Code, Message: resp.Error}
	}
	if protocol.IsGoogleWorkErrorCode(resp.Code) {
		var ge protocol.GoogleWorkError
		if len(resp.Data) > 0 && json.Unmarshal(resp.Data, &ge) == nil && ge.Code != "" {
			return &ge
		}
		return &protocol.GoogleWorkError{Code: resp.Code, Message: resp.Error}
	}
	if protocol.IsDeployErrorCode(resp.Code) {
		return deployError(&protocol.DeployError{Code: resp.Code, Message: resp.Error})
	}
	var ce protocol.CheckoutError
	if len(resp.Data) > 0 && json.Unmarshal(resp.Data, &ce) == nil && ce.Code != "" {
		return &ce
	}
	return errors.New(resp.Error)
}

// MergeToBase merges the checkout's branch into its base branch locally. Failures are *protocol.CheckoutError (MERGE_CONFLICT lists the conflicting files).
func (c *Client) MergeToBase(ctx context.Context, req protocol.MergeToBaseRequest) (protocol.CheckoutOpResponse, error) {
	var out protocol.CheckoutOpResponse
	if err := c.Call(ctx, protocol.MsgCheckoutMergeToBaseReq, req, &out); err != nil {
		return out, err
	}
	return out, checkoutOpError(out)
}

// MergeFromBase merges the base branch into the checkout's branch.
func (c *Client) MergeFromBase(ctx context.Context, req protocol.MergeFromBaseRequest) error {
	var out protocol.CheckoutOpResponse
	if err := c.Call(ctx, protocol.MsgCheckoutMergeFromBaseReq, req, &out); err != nil {
		return err
	}
	return checkoutOpError(out)
}

// RenameBranch renames the checked-out branch and returns its new name.
func (c *Client) RenameBranch(ctx context.Context, cwd, branch string) (string, error) {
	var out protocol.CheckoutOpResponse
	if err := c.Call(ctx, protocol.MsgCheckoutRenameBranchReq, protocol.RenameBranchRequest{Cwd: cwd, Branch: branch}, &out); err != nil {
		return "", err
	}
	return out.CurrentBranch, checkoutOpError(out)
}

// FetchUpstream brings the branch that cwd's branch pulls from up to date, unless the daemon did so in the last minutes, and reports whether it moved or why nothing was fetched.
func (c *Client) FetchUpstream(ctx context.Context, cwd string) (protocol.CheckoutFetchUpstreamResponse, error) {
	var out protocol.CheckoutFetchUpstreamResponse
	err := c.Call(ctx, protocol.MsgCheckoutFetchUpstreamReq, protocol.CheckoutFetchUpstreamRequest{Cwd: cwd}, &out)
	return out, err
}

func (c *Client) ValidateBranch(ctx context.Context, cwd, name string) (protocol.ValidateBranchResponse, error) {
	var out protocol.ValidateBranchResponse
	return out, c.Call(ctx, protocol.MsgValidateBranchReq, protocol.ValidateBranchRequest{Cwd: cwd, BranchName: name}, &out)
}

// CommitDiff returns the changes a commit introduced relative to its first parent.
func (c *Client) CommitDiff(ctx context.Context, cwd, sha string) (protocol.CommitDiffResponse, error) {
	var out protocol.CommitDiffResponse
	return out, c.Call(ctx, protocol.MsgCheckoutCommitDiffReq, protocol.CommitDiffRequest{Cwd: cwd, Sha: sha}, &out)
}

// CommitFileDiff returns one file's changes in a commit. oldPath is the earlier path of a renamed file, else "".
func (c *Client) CommitFileDiff(ctx context.Context, cwd, sha, path, oldPath string) (protocol.CommitDiffResponse, error) {
	var out protocol.CommitDiffResponse
	return out, c.Call(ctx, protocol.MsgCheckoutCommitFileDiffReq, protocol.CommitDiffRequest{Cwd: cwd, Sha: sha, Path: path, OldPath: oldPath}, &out)
}

// SubscribeCheckoutDiff starts a live diff subscription. onUpdate runs on the client's reader goroutine for every pushed change; the initial diff is returned. Call UnsubscribeCheckoutDiff with the returned id to stop it.
func (c *Client) SubscribeCheckoutDiff(ctx context.Context, req protocol.CheckoutDiffSubscribeRequest, onUpdate func(protocol.CheckoutDiffResponse)) (protocol.CheckoutDiffSubscribeResponse, error) {
	// Register the callback under a client-chosen id before the request goes out: the daemon may push an update right after its reply, and the reader goroutine dispatches it before Call returns here.
	if req.SubscriptionID == "" {
		req.SubscriptionID = "diff-" + uuid.NewString()
	}
	c.diffSubs.mu.Lock()
	if c.diffSubs.callbacks == nil {
		c.diffSubs.callbacks = make(map[string]func(protocol.CheckoutDiffResponse))
	}
	c.diffSubs.callbacks[req.SubscriptionID] = onUpdate
	c.diffSubs.mu.Unlock()
	var out protocol.CheckoutDiffSubscribeResponse
	if err := c.Call(ctx, protocol.MsgCheckoutDiffSubscribeReq, req, &out); err != nil {
		c.diffSubs.mu.Lock()
		delete(c.diffSubs.callbacks, req.SubscriptionID)
		c.diffSubs.mu.Unlock()
		return out, err
	}
	return out, nil
}

func (c *Client) UnsubscribeCheckoutDiff(ctx context.Context, subscriptionID string) error {
	c.diffSubs.mu.Lock()
	delete(c.diffSubs.callbacks, subscriptionID)
	c.diffSubs.mu.Unlock()
	return c.Call(ctx, protocol.MsgCheckoutDiffUnsubscribeReq, map[string]string{"subscriptionId": subscriptionID}, nil)
}

// SetPRAutoMerge enables auto-merge with a method ("squash", "merge" or "rebase") or disables it (method empty).
func (c *Client) SetPRAutoMerge(ctx context.Context, cwd string, number int, enabled bool, method string) error {
	return c.Call(ctx, protocol.MsgCheckoutSetAutoMergeReq, protocol.SetAutoMergeRequest{Cwd: cwd, Number: number, Enabled: enabled, MergeMethod: method}, nil)
}

func (c *Client) CheckDetails(ctx context.Context, req protocol.CheckDetailsRequest) (protocol.CheckDetails, error) {
	var out protocol.CheckDetails
	return out, c.Call(ctx, protocol.MsgCheckoutCheckDetailsReq, req, &out)
}

func (c *Client) PullRequestTimeline(ctx context.Context, cwd string, number int) (protocol.PullRequestTimelineResponse, error) {
	var out protocol.PullRequestTimelineResponse
	return out, c.Call(ctx, protocol.MsgPullRequestTimelineReq, protocol.PullRequestTimelineRequest{Cwd: cwd, Number: number}, &out)
}

// SetWorkspaceBaseBranch changes the branch a workspace compares and merges against.
func (c *Client) SetWorkspaceBaseBranch(ctx context.Context, workspaceID, baseRef string) (protocol.Workspace, error) {
	var out protocol.WorkspaceSetBaseBranchResponse
	if err := c.Call(ctx, protocol.MsgWorkspaceSetBaseBranchReq, protocol.WorkspaceSetBaseBranchRequest{WorkspaceID: workspaceID, BaseRef: baseRef}, &out); err != nil {
		return out.Workspace, err
	}
	if !out.Accepted {
		msg := out.Error
		if msg == "" {
			msg = "Changing the workspace base branch failed"
		}
		return out.Workspace, &protocol.CheckoutError{Code: protocol.CheckoutErrNotAllowed, Message: msg}
	}
	return out.Workspace, nil
}
