package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// RepositorySkills lists the skills installed from repositories.
func (c *Client) RepositorySkills(ctx context.Context) ([]protocol.RepositorySkill, error) {
	var out protocol.RepositorySkillsResponse
	err := c.Call(ctx, protocol.MsgRepositorySkillListReq, nil, &out)
	return out.Skills, err
}

// ReviewRepositorySkills reads the skills of a repository without installing any.
func (c *Client) ReviewRepositorySkills(ctx context.Context, req protocol.RepositorySkillReviewRequest) (protocol.RepositorySkillReview, error) {
	var out protocol.RepositorySkillReview
	err := c.Call(ctx, protocol.MsgRepositorySkillReviewReq, req, &out)
	return out, err
}

// AddRepositorySkills installs skills at the commit that was reviewed and returns all that are installed from repositories.
func (c *Client) AddRepositorySkills(ctx context.Context, req protocol.RepositorySkillAddRequest) ([]protocol.RepositorySkill, error) {
	var out protocol.RepositorySkillsResponse
	err := c.Call(ctx, protocol.MsgRepositorySkillAddReq, req, &out)
	return out.Skills, err
}

// RemoveRepositorySkill deletes the folders of an installed skill and returns the others.
func (c *Client) RemoveRepositorySkill(ctx context.Context, name string) ([]protocol.RepositorySkill, error) {
	var out protocol.RepositorySkillsResponse
	err := c.Call(ctx, protocol.MsgRepositorySkillRemoveReq, protocol.RepositorySkillRemoveRequest{Name: name}, &out)
	return out.Skills, err
}
