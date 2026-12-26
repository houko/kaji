//go:build !js

package daemoncmd

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newDaemonAwakeCmd shows or sets whether the daemon keeps its host awake (Orca's computer-awake mode): off, on, or session while sessions and runs work.
func newDaemonAwakeCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "awake [off|on|session]",
		Short:     "Show or set whether the daemon keeps its computer awake (session: only while sessions work)",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{string(protocol.KeepAwakeOff), string(protocol.KeepAwakeOn), string(protocol.KeepAwakeSession)},
		RunE: func(cmd *cobra.Command, args []string) error {
			var mode protocol.KeepAwakeMode
			if len(args) == 1 {
				m, ok := protocol.ParseKeepAwakeMode(args[0])
				if !ok {
					return fmt.Errorf("unknown mode %q (want off, on or session)", args[0])
				}
				mode = m
			}
			host, err := cmdutil.RemoteHost()
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				// With no daemon running, a local mode change is saved for the next start.
				if mode == "" || host != "" {
					return fmt.Errorf("daemon unreachable (%w)", err)
				}
				mgr, oerr := config.Open(cmdutil.FlagHome)
				if oerr != nil {
					return oerr
				}
				if _, serr := mgr.SetConfigValue("keep_awake", string(mode)); serr != nil {
					return serr
				}
				// The daemon may run and only have been too busy to answer above.
				applied, _, aerr := ApplyConfig(mgr.HomeDir())
				if aerr != nil {
					return aerr
				}
				cmdutil.PrintOutput(map[string]any{"action": "saved", "applied": applied, "mode": mode}, func() {
					if applied {
						fmt.Printf("Keep awake: %s\n", mode)
						return
					}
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
			cmdutil.PrintOutput(st, func() {
				state := "inactive"
				switch {
				case !st.Supported:
					state = "not supported on this platform"
				case st.Partial:
					state = "holding the computer awake, unless a desktop on it puts it to sleep"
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
