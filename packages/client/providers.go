package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func (c *Client) SessionPreferences(ctx context.Context) (protocol.SessionPreferences, error) {
	var out protocol.SessionPreferences
	err := c.Call(ctx, protocol.MsgSessionPreferencesGetReq, nil, &out)
	return out, err
}

func (c *Client) UpdateSessionPreferences(ctx context.Context, change protocol.SessionPreferenceChange) (protocol.SessionPreferences, error) {
	var out protocol.SessionPreferences
	err := c.Call(ctx, protocol.MsgSessionPreferencesUpdateReq, change, &out)
	return out, err
}

// VerifyProvider checks the exact session and model with one short prompt.
func (c *Client) VerifyProvider(ctx context.Context, provider, model string) (protocol.ProviderVerification, error) {
	var out protocol.ProviderVerification
	err := c.Call(ctx, protocol.MsgProviderVerifyReq, protocol.ProviderVerifyRequest{Provider: provider, Model: model}, &out)
	return out, err
}

// RefreshProvider re-discovers a provider's models, modes and controls.
func (c *Client) RefreshProvider(ctx context.Context, provider string) (protocol.ProviderSnapshotEntry, error) {
	var out protocol.ProviderSnapshotEntry
	err := c.Call(ctx, protocol.MsgProviderRefreshReq, protocol.ProviderTargetRequest{Provider: provider}, &out)
	return out, err
}

// ProviderInDirectory returns a provider with the models and modes it reports for a session in cwd, where the configuration of a project can add its own. An older daemon answers with those outside any project.
func (c *Client) ProviderInDirectory(ctx context.Context, provider, cwd string) (protocol.ProviderSnapshotEntry, error) {
	var out protocol.ProviderSnapshotEntry
	err := c.Call(ctx, protocol.MsgProviderRefreshReq, protocol.ProviderTargetRequest{Provider: provider, Cwd: cwd}, &out)
	return out, err
}

// ProviderDiagnostic returns a provider's installation and catalog diagnostics.
func (c *Client) ProviderDiagnostic(ctx context.Context, provider string) (protocol.ProviderDiagnostic, error) {
	var out protocol.ProviderDiagnostic
	err := c.Call(ctx, protocol.MsgProviderDiagnosticReq, protocol.ProviderTargetRequest{Provider: provider}, &out)
	return out, err
}

// CheckProviderUpdate checks one provider for a newer CLI release.
func (c *Client) CheckProviderUpdate(ctx context.Context, provider string, force bool) (protocol.ProviderUpdateCheck, error) {
	var out protocol.ProviderUpdateCheck
	err := c.Call(ctx, protocol.MsgProviderUpdateCheckReq, protocol.ProviderTargetRequest{Provider: provider, Force: force}, &out)
	return out, err
}

// UpdateProvider runs the provider CLI's own updater.
func (c *Client) UpdateProvider(ctx context.Context, provider string) (protocol.ProviderUpdateResult, error) {
	var out protocol.ProviderUpdateResult
	err := c.Call(ctx, protocol.MsgProviderUpdateReq, protocol.ProviderTargetRequest{Provider: provider}, &out)
	return out, err
}

// UpdateIdleProvider is UpdateProvider unless a session is working with the program, which the result says then.
func (c *Client) UpdateIdleProvider(ctx context.Context, provider string) (protocol.ProviderUpdateResult, error) {
	var out protocol.ProviderUpdateResult
	err := c.Call(ctx, protocol.MsgProviderUpdateReq, protocol.ProviderTargetRequest{Provider: provider, WhenIdle: true}, &out)
	return out, err
}

// ListProviderCommands lists a provider's native slash commands and skills for cwd.
func (c *Client) ListProviderCommands(ctx context.Context, provider, cwd string) ([]protocol.SlashCommand, error) {
	var out []protocol.SlashCommand
	err := c.Call(ctx, protocol.MsgProviderCommandsReq, protocol.ProviderCommandsRequest{Provider: provider, Cwd: cwd}, &out)
	return out, err
}

// ListSubagentDefinitions lists the subagents a message to a provider can call in cwd.
func (c *Client) ListSubagentDefinitions(ctx context.Context, provider, cwd string) ([]protocol.SubagentDefinition, error) {
	var out []protocol.SubagentDefinition
	err := c.Call(ctx, protocol.MsgSubagentDefinitionsReq, protocol.SubagentDefinitionsRequest{Provider: provider, Cwd: cwd}, &out)
	return out, err
}

// ListCommandsFor lists built-in, plugin and provider-native slash commands for a provider and working directory.
func (c *Client) ListCommandsFor(ctx context.Context, provider, cwd string) ([]protocol.SlashCommand, error) {
	var out []protocol.SlashCommand
	err := c.Call(ctx, protocol.MsgListCommandsReq, protocol.ProviderCommandsRequest{Provider: provider, Cwd: cwd}, &out)
	return out, err
}

// ListACPCatalog returns the ACP provider presets.
func (c *Client) ListACPCatalog(ctx context.Context) ([]protocol.ACPCatalogEntry, error) {
	var out []protocol.ACPCatalogEntry
	err := c.Call(ctx, protocol.MsgACPCatalogListReq, nil, &out)
	return out, err
}

// AddProviderAccount adds a further account of an agent and returns the provider it became.
func (c *Client) AddProviderAccount(ctx context.Context, provider, name string) (protocol.ProviderAccountAddResult, error) {
	var out protocol.ProviderAccountAddResult
	err := c.Call(ctx, protocol.MsgProviderAccountAddReq, protocol.ProviderAccountAddRequest{Provider: provider, Name: name}, &out)
	return out, err
}

// AddACPCatalogEntry adds an ACP preset as a provider and returns the saved daemon config.
func (c *Client) AddACPCatalogEntry(ctx context.Context, id string) (protocol.DaemonConfig, error) {
	var out protocol.DaemonConfig
	err := c.Call(ctx, protocol.MsgACPCatalogAddReq, protocol.ACPCatalogAddRequest{ID: id}, &out)
	return out, err
}
