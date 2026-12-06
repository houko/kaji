//go:build !js

package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/config"
	"github.com/yldm/kaji/packages/protocol"
)

// localAuthToken returns the explicit --token, or the local credential published by the daemon that owns the target address in this KAJI_HOME.
func localAuthToken(wsURL string) string {
	if flagToken != "" {
		return flagToken
	}
	home, err := config.ResolveHomeDir(flagHome)
	if err != nil {
		return ""
	}
	return config.ReadLocalCredentialForTarget(home, wsURL)
}

func parsePermissionFlags(preset string, perms []string) ([]protocol.DaemonPermission, error) {
	if len(perms) > 0 {
		return protocol.ParseDaemonPermissions(perms)
	}
	if preset == "" {
		return nil, nil
	}
	return protocol.PresetPermissions(protocol.AccessPreset(preset))
}

func formatPermissions(perms []protocol.DaemonPermission) string {
	if p := protocol.PresetFor(perms); p != "" {
		return string(p)
	}
	return strings.Join(permissionNames(perms), ",")
}

func permissionNames(perms []protocol.DaemonPermission) []string {
	out := make([]string, len(perms))
	for i, p := range perms {
		out[i] = string(p)
	}
	return out
}

// withDaemon dials the daemon with a short timeout and runs fn.
func withDaemon(fn func(ctx context.Context, cl *client.Client) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl, err := dialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	return fn(ctx, cl)
}

// newDaemonAccessCmds returns the `kaji daemon clients|invite|invitations|devices|mcp-client` commands.
func newDaemonAccessCmds() []*cobra.Command {
	var clientsAll bool
	clientsCmd := &cobra.Command{
		Use:   "clients",
		Short: "List apps and devices connected to the daemon",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.ListConnectedClients(ctx, clientsAll, false)
				if err != nil {
					return err
				}
				list := snap.Sessions
				printOutput(list, func() {
					for _, c := range list {
						cur := ""
						if c.IsCurrentSession {
							cur = " (this session)"
						}
						who := c.PrincipalID
						if c.PrincipalName != "" {
							who = c.PrincipalName + " (" + c.PrincipalID + ")"
						}
						name := c.Name
						if name == "" {
							name = string(c.ClientType)
						}
						fmt.Printf("%s  %-8s %-9s %-22s %-20s %s  %s  connected %s%s\n", c.SessionID, c.ClientType, c.Transport, c.RemoteAddr, name, who, formatPermissions(c.Permissions), time.Since(c.ConnectedAt).Round(time.Second), cur)
					}
				})
				return nil
			})
		},
	}

	clientsCmd.Flags().BoolVar(&clientsAll, "all", false, "Include CLI and MCP sessions")

	var invPreset, invLabel string
	var invPerms []string
	var invTTL time.Duration
	inviteCmd := &cobra.Command{
		Use:   "invite",
		Short: "Create a single-use pairing invitation with scoped permissions",
		RunE: func(cmd *cobra.Command, args []string) error {
			perms, err := parsePermissionFlags(invPreset, invPerms)
			if err != nil {
				return err
			}
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.CreateInvitation(ctx, protocol.CreateInvitationRequest{
					Label:       invLabel,
					Permissions: perms,
					TTLSeconds:  int(invTTL.Seconds()),
				})
				if err != nil {
					return err
				}
				printOutput(res, func() {
					fmt.Printf("Invitation %s (%s), expires %s\n", res.Invitation.ID, formatPermissions(res.Invitation.Permissions), res.Invitation.ExpiresAt.Local().Format(time.RFC3339))
					fmt.Println(res.Link)
				})
				return nil
			})
		},
	}
	inviteCmd.Flags().StringVar(&invPreset, "preset", string(protocol.PresetOperator), "Permission preset: owner, operator, or viewer")
	inviteCmd.Flags().StringSliceVar(&invPerms, "permissions", nil, "Explicit permissions (overrides --preset), e.g. workspace.read,workspace.write")
	inviteCmd.Flags().StringVar(&invLabel, "label", "", "Name for the device that redeems the invitation")
	inviteCmd.Flags().DurationVar(&invTTL, "ttl", 15*time.Minute, "Invitation lifetime (max 168h)")

	invitationsCmd := &cobra.Command{
		Use:   "invitations",
		Short: "List pending pairing invitations",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListInvitations(ctx)
				if err != nil {
					return err
				}
				printOutput(list, func() {
					for _, inv := range list {
						fmt.Printf("%s  %-16s %-10s expires %s\n", inv.ID, inv.Label, formatPermissions(inv.Permissions), inv.ExpiresAt.Local().Format(time.RFC3339))
					}
				})
				return nil
			})
		},
	}
	invitationsCmd.AddCommand(&cobra.Command{
		Use:   "revoke <invitation-id>",
		Short: "Cancel a pending invitation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				if err := cl.RevokeInvitation(ctx, args[0]); err != nil {
					return err
				}
				fmt.Printf("Revoked invitation %s\n", args[0])
				return nil
			})
		},
	})

	devicesCmd := &cobra.Command{
		Use:   "devices",
		Short: "List paired devices and their permissions",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListPrincipals(ctx)
				if err != nil {
					return err
				}
				printOutput(list, func() {
					for _, p := range list {
						state := "offline"
						if p.Online {
							state = "online"
						}
						fmt.Printf("%s  %-16s %-10s %s\n", p.ID, p.Name, formatPermissions(p.Permissions), state)
					}
				})
				return nil
			})
		},
	}
	devicesCmd.AddCommand(&cobra.Command{
		Use:   "revoke <device-id>",
		Short: "Revoke a paired device and disconnect its sessions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				if err := cl.RevokePrincipal(ctx, args[0]); err != nil {
					return err
				}
				fmt.Printf("Revoked device %s\n", args[0])
				return nil
			})
		},
	})
	var setPreset string
	var setPerms []string
	setCmd := &cobra.Command{
		Use:   "set <device-id>",
		Short: "Replace a paired device's permissions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			perms, err := parsePermissionFlags(setPreset, setPerms)
			if err != nil {
				return err
			}
			if len(perms) == 0 {
				return fmt.Errorf("pass --preset or --permissions")
			}
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				p, err := cl.UpdatePrincipal(ctx, protocol.UpdatePrincipalRequest{PrincipalID: args[0], Permissions: perms})
				if err != nil {
					return err
				}
				printOutput(p, func() { fmt.Printf("%s now has %s\n", p.ID, formatPermissions(p.Permissions)) })
				return nil
			})
		},
	}
	setCmd.Flags().StringVar(&setPreset, "preset", "", "Permission preset: owner, operator, or viewer")
	setCmd.Flags().StringSliceVar(&setPerms, "permissions", nil, "Explicit permissions (overrides --preset)")
	devicesCmd.AddCommand(setCmd)

	return []*cobra.Command{clientsCmd, inviteCmd, invitationsCmd, devicesCmd, newMCPClientCmd()}
}

// newMCPClientCmd returns `kaji daemon mcp-client create`, which signs in an outside agent (Claude Code, Codex CLI or any MCP client). Revoke it with `kaji daemon devices revoke`.
func newMCPClientCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp-client",
		Short: "Connect outside agents (Claude Code, Codex, other MCP clients) to this daemon",
	}
	var name, preset string
	var days int
	create := &cobra.Command{
		Use:   "create",
		Short: "Create a scoped MCP sign-in and print the client setup commands",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withDaemon(func(ctx context.Context, cl *client.Client) error {
				res, err := cl.CreateMCPClient(ctx, protocol.CreateMCPClientRequest{
					Name:          name,
					Preset:        protocol.MCPClientPreset(preset),
					ExpiresInDays: days,
				})
				if err != nil {
					return err
				}
				printOutput(res, func() {
					fmt.Printf("MCP client %s (%s, agents up to %s), expires %s\n", res.PrincipalID, preset, res.Principal.AgentModeCeiling(), res.Principal.ExpiresAt.Local().Format(time.RFC3339))
					fmt.Printf("Endpoint (%s): %s\n", res.URLSource, res.URL)
					if res.Insecure {
						fmt.Println("Warning: plain http on a non-loopback address sends the token unencrypted.")
					}
					fmt.Println("The token is shown only once.")
					fmt.Println()
					fmt.Println("Claude Code:")
					fmt.Println("  " + res.Commands.Claude)
					fmt.Println("Codex CLI (keep " + protocol.MCPTokenEnvVar + " exported in the shell that runs Codex):")
					fmt.Println("  " + res.Commands.Codex)
					fmt.Println("Other MCP clients:")
					fmt.Println(res.Commands.Generic)
				})
				return nil
			})
		},
	}
	create.Flags().StringVar(&name, "name", "", "Name shown in Settings > Access")
	create.Flags().StringVar(&preset, "preset", string(protocol.MCPClientSupervised), "Access level: read, supervised, or full")
	create.Flags().IntVar(&days, "days", protocol.DefaultMCPClientDays, "Days until the sign-in expires (max 365)")
	cmd.AddCommand(create)
	return cmd
}
