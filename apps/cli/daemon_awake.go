//go:build !js

package main

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/config"
	"github.com/yldm/kaji/packages/protocol"
)

// newDaemonAwakeCmd shows or sets whether the daemon keeps its host awake (Orca's computer-awake mode): off, on, or agent while agents and runs work.
func newDaemonAwakeCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "awake [off|on|agent]",
		Short:     "Show or set whether the daemon keeps its computer awake (agent: only while agents work)",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{string(protocol.KeepAwakeOff), string(protocol.KeepAwakeOn), string(protocol.KeepAwakeAgent)},
		RunE: func(cmd *cobra.Command, args []string) error {
			var mode protocol.KeepAwakeMode
			if len(args) == 1 {
				m, ok := protocol.ParseKeepAwakeMode(args[0])
				if !ok {
					return fmt.Errorf("unknown mode %q (want off, on or agent)", args[0])
				}
				mode = m
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cl, err := dialClient(ctx, client.EventHandlers{})
			if err != nil {
				// With no daemon running, a local mode change is saved for the next start.
				if mode == "" || flagHost != "" {
					return fmt.Errorf("daemon unreachable (%w)", err)
				}
				mgr, oerr := config.Open(flagHome)
				if oerr != nil {
					return oerr
				}
				if _, serr := mgr.SetConfigValue("keep_awake", string(mode)); serr != nil {
					return serr
				}
				printOutput(map[string]any{"action": "saved", "applied": false, "mode": mode}, func() {
					fmt.Printf("Keep awake: %s (saved; applies when the daemon starts)\n", mode)
				})
				return nil
			}
			defer cl.Close()
			var st protocol.KeepAwakeStatus
			if mode == "" {
				st, err = cl.KeepAwake(ctx)
			} else {
				st, err = cl.SetKeepAwake(ctx, mode)
			}
			if err != nil {
				return err
			}
			printOutput(st, func() {
				state := "inactive"
				switch {
				case !st.Supported:
					state = "not supported on this platform"
				case st.Active:
					state = "holding the computer awake"
				}
				fmt.Printf("Keep awake: %s · %s\n", st.Mode, state)
				if st.Error != "" {
					fmt.Printf("Error: %s\n", st.Error)
				}
			})
			return nil
		},
	}
}
