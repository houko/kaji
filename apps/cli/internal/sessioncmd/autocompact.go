//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newSessionAutoCompactCmd shows or changes whether a session compacts by itself; without a setting it shows it.
func newSessionAutoCompactCmd() *cobra.Command {
	var threshold int
	cmd := &cobra.Command{
		Use:       "auto-compact <session-id> [on|off|default]",
		Short:     "Show or set whether a session compacts by itself once its context fills up (default follows the daemon)",
		Args:      cobra.RangeArgs(1, 2),
		ValidArgs: []string{"on", "off", "default"},
		RunE: func(cmd *cobra.Command, args []string) error {
			setting := ""
			if len(args) == 2 {
				setting = args[1]
			}
			if setting != "" && !slices.Contains(cmd.ValidArgs, setting) {
				return fmt.Errorf("unknown setting %q (use on, off or default)", setting)
			}
			if cmd.Flags().Changed("threshold") {
				if setting == "off" || setting == "default" {
					return errors.New("--threshold only applies to on")
				}
				if threshold == 0 {
					return fmt.Errorf("--threshold must be between %d and %d", protocol.MinAutoCompactThreshold, protocol.MaxAutoCompactThreshold)
				}
				if err := protocol.ValidateAutoCompactThreshold(threshold); err != nil {
					return err
				}
				setting = "on"
			}
			req := protocol.SessionAutoCompactSetRequest{}
			if setting == "on" || setting == "off" {
				req.Setting = &protocol.AutoCompactSetting{Enabled: setting == "on", ThresholdPercent: threshold}
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if setting != "" {
					req.SessionID = a.ID
					if a, err = cl.SetSessionAutoCompact(ctx, req); err != nil {
						return err
					}
				}
				cfg, err := cl.GetDaemonConfig(ctx)
				if err != nil {
					return err
				}
				enabled, percent := protocol.ResolveAutoCompact(cfg.AutoCompact, a.AutoCompact)
				source := "daemon"
				if a.AutoCompact != nil {
					source = "session"
				}
				out := map[string]any{"sessionId": a.ID, "enabled": enabled, "thresholdPercent": percent, "source": source, "compactionCount": a.CompactionCount}
				cmdutil.PrintOutput(out, func() {
					state := "off"
					if enabled {
						state = fmt.Sprintf("on at %d%% of the context window", percent)
					}
					if source == "daemon" {
						state += " (daemon default)"
					}
					fmt.Printf("%s auto-compact %s, compacted %d times so far\n", a.ID, state, a.CompactionCount)
				})
				return nil
			})
		},
	}
	cmd.Flags().IntVar(&threshold, "threshold", 0, fmt.Sprintf("Share of the context window in percent, %d to %d, that triggers a compaction (default: the daemon's)", protocol.MinAutoCompactThreshold, protocol.MaxAutoCompactThreshold))
	return cmd
}
