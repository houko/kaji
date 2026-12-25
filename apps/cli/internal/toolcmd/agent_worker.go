//go:build !js

package toolcmd

import (
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/packages/daemon/agentworker"
)

func NewAgentWorkerCmd() *cobra.Command {
	var opts agentworker.Options
	cmd := &cobra.Command{
		Use:    "_agent-worker",
		Short:  "Internal detached agent session process (survives daemon restarts)",
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return agentworker.Run(opts)
		},
	}
	cmd.Flags().StringVar(&opts.SessionID, "session", "", "Session ID")
	cmd.Flags().StringVar(&opts.SocketPath, "socket", "", "Unix domain socket path")
	cmd.Flags().StringVar(&opts.MetaPath, "meta", "", "Worker metadata JSON path")
	cmd.Flags().StringVar(&opts.Build, "build", "", "Build the worker runs")
	return cmd
}
