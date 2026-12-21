//go:build !js

package toolcmd

import (
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/packages/daemon/terminal"
)

func NewPTYWorkerCmd() *cobra.Command {
	var opts terminal.WorkerOptions
	cmd := &cobra.Command{
		Use:    "_pty-worker",
		Short:  "Internal detached PTY worker process (survives daemon restarts)",
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return terminal.RunWorker(opts)
		},
	}
	cmd.Flags().StringVar(&opts.SocketPath, "socket", "", "Unix domain socket path")
	cmd.Flags().StringVar(&opts.MetaPath, "meta", "", "Terminal metadata JSON path")
	cmd.Flags().StringVar(&opts.Shell, "shell", "", "Shell executable")
	cmd.Flags().StringArrayVar(&opts.Args, "arg", nil, "Shell argument (repeatable)")
	cmd.Flags().StringVar(&opts.Cwd, "cwd", "", "Working directory")
	cmd.Flags().IntVar(&opts.Rows, "rows", 24, "Initial rows")
	cmd.Flags().IntVar(&opts.Cols, "cols", 80, "Initial cols")
	return cmd
}
