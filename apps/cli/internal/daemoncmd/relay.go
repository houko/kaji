//go:build !js

package daemoncmd

import (
	"fmt"
	"net/http"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/packages/relay"
)

func NewRelayCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "relay", Short: "Run a standalone E2EE Noise NK rendezvous relay server"}
	var listenAddr string
	serveCmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the blind E2EE WebSocket rendezvous relay server",
		RunE: func(cmd *cobra.Command, args []string) error {
			srv := relay.NewRendezvousServer()
			fmt.Printf("Kaji E2EE Relay listening on %s (/ws, /health)\n", listenAddr)
			return http.ListenAndServe(listenAddr, srv)
		},
	}
	serveCmd.Flags().StringVar(&listenAddr, "listen", "0.0.0.0:8787", "Address to listen on")
	cmd.AddCommand(serveCmd)
	return cmd
}
