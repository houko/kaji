//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const maxGroupHops = 10

// checkGroupRouting refuses a routing mode the daemon would silently replace with lead.
func checkGroupRouting(mode string) error {
	switch protocol.BotGroupRoutingMode(strings.TrimSpace(mode)) {
	case protocol.BotGroupRoutingAuto, protocol.BotGroupRoutingLead, protocol.BotGroupRoutingAll, protocol.BotGroupRoutingMentionOnly:
		return nil
	}
	return fmt.Errorf("--routing must be auto, lead, all or mention_only, not %q", mode)
}

func findBotGroup(ctx context.Context, cl *client.Client, id string) (protocol.BotGroup, error) {
	list, err := cl.ListBotGroups(ctx)
	if err != nil {
		return protocol.BotGroup{}, err
	}
	if i := slices.IndexFunc(list, func(g protocol.BotGroup) bool { return g.ID == id }); i >= 0 {
		return list[i], nil
	}
	return protocol.BotGroup{}, fmt.Errorf("bot group %q not found", id)
}

func newBotGroupSetCmd() *cobra.Command {
	var name, desc, routing, lead string
	var add, remove []string
	var maxHops int
	var noLead, readOnly bool
	cmd := &cobra.Command{
		Use:   "set <group-id>",
		Short: "Change a bot group's name, members, lead, routing, hand-off limit or read-only state",
		Long:  "Change only the settings passed as flags. A bot that leaves the group loses its session in it, and the lead it was.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			changed := cmd.Flags().Changed
			if !slices.ContainsFunc([]string{"name", "description", "add-member", "remove-member", "lead", "no-lead", "routing", "max-hops", "read-only"}, changed) {
				return errors.New("nothing to change; pass at least one setting flag")
			}
			if changed("name") && strings.TrimSpace(name) == "" {
				return errors.New("--name must not be empty")
			}
			if changed("routing") {
				if err := checkGroupRouting(routing); err != nil {
					return err
				}
			}
			if changed("max-hops") && (maxHops < 0 || maxHops > maxGroupHops) {
				return fmt.Errorf("--max-hops must be 0 to %d", maxGroupHops)
			}
			for flag, refs := range map[string][]string{"add-member": add, "remove-member": remove} {
				if changed(flag) && (len(refs) == 0 || slices.ContainsFunc(refs, func(r string) bool { return strings.TrimSpace(r) == "" })) {
					return fmt.Errorf("--%s must name a bot", flag)
				}
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				g, err := findBotGroup(ctx, cl, args[0])
				if err != nil {
					return err
				}
				for _, ref := range add {
					b, err := cl.GetBot(ctx, ref)
					if err != nil {
						return err
					}
					if !slices.Contains(g.MemberBotIDs, b.ID) {
						g.MemberBotIDs = append(g.MemberBotIDs, b.ID)
					}
				}
				for _, ref := range remove {
					// The bot itself may be deleted already, which leaves its ID in the group.
					id := ref
					if b, err := cl.GetBot(ctx, ref); err == nil {
						id = b.ID
					}
					i := slices.Index(g.MemberBotIDs, id)
					if i < 0 {
						return fmt.Errorf("bot %q is not a member of the group", ref)
					}
					g.MemberBotIDs = slices.Delete(g.MemberBotIDs, i, i+1)
				}
				if len(g.MemberBotIDs) == 0 {
					return errors.New("a group needs at least one member; use kaji bot group delete to remove it")
				}
				if changed("lead") {
					b, err := cl.GetBot(ctx, lead)
					if err != nil {
						return err
					}
					if !slices.Contains(g.MemberBotIDs, b.ID) {
						return fmt.Errorf("bot %q is not a member of the group, so it cannot lead it", lead)
					}
					g.LeadBotID = b.ID
				}
				if noLead {
					g.LeadBotID = ""
				}
				if changed("name") {
					g.Name = name
				}
				if changed("description") {
					g.Description = strings.TrimSpace(desc)
				}
				if changed("routing") {
					g.RoutingMode = protocol.BotGroupRoutingMode(strings.TrimSpace(routing))
				}
				if changed("max-hops") {
					// The daemon reads 0 hops as its default, so no hand-offs have a switch of their own.
					g.MaxAutoHops, g.DisableAutoHandoff = maxHops, maxHops == 0
				}
				if changed("read-only") {
					g.ReadOnly = readOnly
				}
				// Left out, the daemon keeps the sessions of the members and ends those of the bots that left.
				g.MemberSessions = nil
				saved, err := cl.UpsertBotGroup(ctx, g)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(saved, func() {
					fmt.Printf("Updated bot group %q (%s)\n", saved.Name, saved.ID)
					fmt.Printf("  description:  %s\n", cmdutil.OrDash(saved.Description))
					fmt.Printf("  members:      %s\n", strings.Join(saved.MemberBotIDs, ", "))
					fmt.Printf("  lead:         %s\n", cmdutil.OrDash(saved.LeadBotID))
					fmt.Printf("  routing:      %s\n", saved.EffectiveRoutingMode())
					fmt.Printf("  max hops:     %d\n", saved.EffectiveMaxAutoHops())
					fmt.Printf("  read-only:    %t\n", saved.ReadOnly)
				})
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "New group name")
	f.StringVar(&desc, "description", "", "Group description (empty clears it)")
	f.StringSliceVar(&add, "add-member", nil, "Bot ID or handle to add (repeatable)")
	f.StringSliceVar(&remove, "remove-member", nil, "Bot ID or handle to take out (repeatable)")
	cmdutil.NamedVar(f, &lead, "lead", "Member that leads the group, by bot ID or handle")
	f.BoolVar(&noLead, "no-lead", false, "Let no particular member lead")
	f.StringVar(&routing, "routing", "", "Plain-message routing mode: auto, lead, all, or mention_only")
	f.IntVar(&maxHops, "max-hops", 0, "Maximum autonomous bot-to-bot handoff depth, 1 to 10, or 0 for no hand-offs")
	f.BoolVar(&readOnly, "read-only", false, "Take no new messages (=false opens the group again)")
	cmd.MarkFlagsMutuallyExclusive("lead", "no-lead")
	return cmd
}
