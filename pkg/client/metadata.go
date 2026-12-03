package client

import (
	"context"

	"github.com/yldm/kaji/pkg/protocol"
)

// --- Metadata generation ---

// GenerateCommitMessage asks the daemon's metadata model to draft a commit message for cwd's staged changes, or all uncommitted changes when nothing is staged.
func (c *Client) GenerateCommitMessage(ctx context.Context, cwd string) (string, error) {
	var out protocol.MetadataCommitMessageResponse
	err := c.Call(ctx, protocol.MsgMetadataCommitMessageReq, protocol.MetadataCommitMessageRequest{Cwd: cwd}, &out)
	return out.Message, err
}

// GeneratePullRequestText asks the daemon's metadata model to draft a pull request title and body from the diff against baseRef.
func (c *Client) GeneratePullRequestText(ctx context.Context, cwd, baseRef string) (protocol.MetadataPullRequestResponse, error) {
	var out protocol.MetadataPullRequestResponse
	err := c.Call(ctx, protocol.MsgMetadataPullRequestReq, protocol.MetadataPullRequestRequest{Cwd: cwd, BaseRef: baseRef}, &out)
	return out, err
}

// RankDiffFiles asks the daemon for the order a reviewer should read a diff's files in.
func (c *Client) RankDiffFiles(ctx context.Context, req protocol.CheckoutDiffRankRequest) (protocol.CheckoutDiffRankResponse, error) {
	var out protocol.CheckoutDiffRankResponse
	err := c.Call(ctx, protocol.MsgCheckoutDiffRankReq, req, &out)
	return out, err
}
