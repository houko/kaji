//go:build !js

package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/agentcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/automationcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/gitcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/lab"
	"github.com/yldm-ai/kaji/apps/cli/internal/projectcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/toolcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/uicmd"
)

func main() {
	if err := newRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "kaji",
		Short: "Kaji — cross-platform coding agent orchestrator & daemon CLI",
	}
	root.PersistentFlags().StringVar(&cmdutil.FlagHost, "host", "", "Daemon host:port, ws:// URL or pairing link ($KAJI_HOST; default: auto-discover or 127.0.0.1:6767)")
	root.PersistentFlags().StringVar(&cmdutil.FlagHome, "home", "", "Kaji home directory ($KAJI_HOME)")
	root.PersistentFlags().StringVar(&cmdutil.FlagToken, "token", "", "Daemon password/auth token")
	root.PersistentFlags().BoolVar(&cmdutil.FlagJSONOut, "json", false, "Output raw JSON (alias for --format json)")
	root.PersistentFlags().StringVarP(&cmdutil.FlagFormat, "format", "o", cmdutil.FormatTable, "Output format: table, json, yaml")
	root.PersistentFlags().BoolVarP(&cmdutil.FlagQuiet, "quiet", "q", false, "Minimal output (IDs only)")
	root.PersistentFlags().BoolVar(&cmdutil.FlagNoHeaders, "no-headers", false, "Omit table headers")
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		return cmdutil.ValidateOutputFlags()
	}
	cmdutil.RootFlagChanged = func(name string) bool { return root.PersistentFlags().Changed(name) }

	// Top-level Docker-style shortcuts
	root.AddCommand(
		lab.Command(),
		uicmd.Command(),
		newStudioCmd(),
		agentcmd.NewRunCmd(),
		agentcmd.NewListAgentsCmd("ls"),
		agentcmd.NewSendCmd(),
		agentcmd.NewStopCmd(),
		agentcmd.NewWaitCmd(),
		agentcmd.NewAttachCmd(),
		agentcmd.NewInspectCmd(),
		agentcmd.NewImportCmd(),
		agentcmd.NewDeleteAgentCmd(),
		agentcmd.NewArchiveAgentCmd(),
		agentcmd.NewLogsCmd(),
		newDaemonCmd(),
		agentcmd.NewAgentCmd(),
		projectcmd.NewProjectCmd(),
		projectcmd.NewWorkspaceCmd(),
		toolcmd.NewTerminalCmd(),
		automationcmd.NewScheduleCmd(),
		toolcmd.NewProviderCmd(),
		projectcmd.NewPermitCmd(),
		toolcmd.NewPluginCmd(),
		agentcmd.NewCreationCmd(),
		gitcmd.NewForgeCmd(),
		gitcmd.NewFileCmd(),
		toolcmd.NewPromptCmd(),
		gitcmd.NewReviewCmd(),
	)
	registerExtendedCommands(root)
	root.AddCommand(daemoncmd.NewRootDaemonAliases()...)
	root.AddCommand(toolcmd.NewMetadataCmd(), daemoncmd.NewVersionCmd())
	return root
}
