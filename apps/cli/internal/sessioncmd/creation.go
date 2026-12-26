//go:build !js

package sessioncmd

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewCreationCmd inspects keyed workspace/session creations (creation.subscribe.request).
func NewCreationCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "creation", Short: "Inspect idempotent workspace and session creations"}
	var follow bool
	status := &cobra.Command{
		Use:   "status <workspace|session> <idempotency-key>",
		Short: "Show the progress of a keyed creation",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind := protocol.CreationKind(args[0])
			if kind != protocol.CreationKindWorkspace && kind != protocol.CreationKindSession {
				return fmt.Errorf("kind must be workspace or session, got %q", args[0])
			}
			timeout := 10 * time.Second
			if follow {
				timeout = cmdutil.WorktreeTimeout
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			settled := make(chan protocol.CreationSnapshot, 1)
			lost, onDisconnect := cmdutil.ConnectionLost()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{
				OnDisconnect: onDisconnect,
				OnCreationUpdate: func(snap protocol.CreationSnapshot) {
					if snap.Kind != kind || snap.IdempotencyKey != args[1] {
						return
					}
					if !cmdutil.StructuredOutput() && !cmdutil.FlagQuiet {
						printCreationProgress(snap)
					}
					if snap.Phase.Terminal() {
						select {
						case settled <- snap:
						default:
						}
					}
				},
			})
			if err != nil {
				return err
			}
			defer cl.Close()
			snap, err := cl.SubscribeCreation(ctx, kind, args[1], follow)
			if err != nil {
				return err
			}
			if snap == nil {
				return fmt.Errorf("no %s creation with key %q", kind, args[1])
			}
			fromEvent := false
			if follow && !snap.Phase.Terminal() {
				if !cmdutil.StructuredOutput() && !cmdutil.FlagQuiet {
					printCreationProgress(*snap)
				}
				select {
				case final := <-settled:
					snap = &final
					fromEvent = true
				case err := <-lost:
					return err
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			cmdutil.PrintOutput(snap, func() {
				if !fromEvent {
					printCreationProgress(*snap)
				}
			})
			if follow && snap.Phase == protocol.CreationFailed {
				return fmt.Errorf("the %s creation failed: %s", kind, snap.Error)
			}
			return nil
		},
	}
	status.Flags().BoolVarP(&follow, "follow", "f", false, "Wait until the creation completes or fails")
	cmd.AddCommand(status)
	cmdutil.AddOnFlag(cmd)
	return cmd
}

func printCreationProgress(snap protocol.CreationSnapshot) {
	line := fmt.Sprintf("[%s %s] %s", snap.Kind, snap.IdempotencyKey, snap.Phase)
	if snap.WorkspaceID != "" {
		line += " workspace=" + snap.WorkspaceID
	}
	if snap.SessionID != "" {
		line += " session=" + snap.SessionID
	}
	if snap.Error != "" {
		line += fmt.Sprintf(" error=%q", snap.Error)
		if snap.FailedStage != "" {
			line += " stage=" + string(snap.FailedStage)
		}
		if snap.OutcomeUnknown {
			line += " (outcome unknown)"
		}
	}
	fmt.Println(line)
}
