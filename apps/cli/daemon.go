//go:build !js

package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newDaemonCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "daemon", Short: "Manage the local Kaji daemon"}

	var listen, webUIDir string
	var desktopManaged, serviceManaged, webUI, practice bool
	runCmd := &cobra.Command{
		Use:   "run",
		Short: "Run the Kaji daemon in the foreground",
		RunE: func(cmd *cobra.Command, args []string) error {
			if listen == "" {
				listen = os.Getenv("KAJI_LISTEN")
			}
			webHandler, err := resolveWebUI(webUI, webUIDir)
			if err != nil {
				return err
			}
			return daemoncmd.RunDaemonForeground(listen, desktopManaged, serviceManaged, webHandler, practice)
		},
	}
	runCmd.Flags().StringVar(&listen, "listen", "", "Listen address (default 127.0.0.1:6767)")
	runCmd.Flags().BoolVar(&practice, "studio-practice", false, "Run an isolated daily Studio rehearsal with the built-in demo provider only (requires --home and a loopback --listen)")
	runCmd.Flags().BoolVar(&desktopManaged, "desktop-managed", false, "Mark the daemon as launched and managed by the Kaji desktop app")
	_ = runCmd.Flags().MarkHidden("desktop-managed")
	runCmd.Flags().BoolVar(&serviceManaged, "service-managed", false, "Mark the daemon as run by launchd or systemd (`kaji daemon service install`)")
	_ = runCmd.Flags().MarkHidden("service-managed")
	runCmd.Flags().BoolVar(&webUI, "web-ui", false, "Serve the bundled web UI at the daemon's HTTP origin ($KAJI_WEB_UI_ENABLED)")
	runCmd.Flags().StringVar(&webUIDir, "web-ui-dir", "", "Serve the web UI from this `nsgo build -target web` directory ($KAJI_WEB_UI_DIR)")

	var anyTLSLink string
	pairCmd := &cobra.Command{
		Use:   "pair",
		Short: "Print a pairing link for mobile or remote clients",
		RunE: func(cmd *cobra.Command, args []string) error {
			if anyTLSLink == "-" {
				line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if err != nil && (err != io.EOF || line == "") {
					return err
				}
				anyTLSLink = strings.TrimSpace(line)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			inv, err := cl.CreateInvitation(ctx, protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
			if err != nil {
				return err
			}
			offer, link := inv.Offer, inv.Link
			if anyTLSLink != "" {
				if offer, link, err = daemoncmd.OfferThroughAnyTLS(offer, anyTLSLink); err != nil {
					return err
				}
			}
			cmdutil.PrintOutput(map[string]any{"offer": offer, "url": link}, func() {
				if qr, err := cmdutil.TerminalQR(link); err == nil {
					fmt.Print(qr)
				}
				fmt.Println("Pairing link:")
				fmt.Println(link)
			})
			return nil
		},
	}

	pairCmd.Flags().StringVar(&anyTLSLink, "anytls", "", "Lead the paired device through an AnyTLS server: anytls://password@server:port/?daemon=<this computer's LAN address>, or - to read the link from standard input. The pairing link then holds the AnyTLS password")

	setPassCmd := &cobra.Command{
		Use:   "set-password <password>",
		Short: "Configure daemon password authentication",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := config.Open(cmdutil.FlagHome)
			if err != nil {
				return err
			}
			if err := mgr.SetPassword(args[0]); err != nil {
				return err
			}
			cmdutil.PrintDone("password_updated", "", "Daemon password updated.")
			return nil
		},
	}

	cmd.AddCommand(runCmd, daemoncmd.NewDaemonStatusCmd(), pairCmd, setPassCmd, daemoncmd.NewDaemonDisconnectCmd())
	cmd.AddCommand(daemoncmd.NewDaemonAccessCmds()...)
	cmd.AddCommand(daemoncmd.NewDaemonLifecycleCmds(bundledCLI)...)
	return cmd
}
