//go:build !js

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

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
	var useApp bool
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
	root.PersistentFlags().BoolVar(&useApp, "app", false, "Use the daemon of the running Kaji desktop app, such as Kaji Studio (macOS)")
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if useApp {
			if err := targetApp(root); err != nil {
				return err
			}
		}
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

// targetApp points the command at the home of the running desktop app, as if --home had been passed.
func targetApp(root *cobra.Command) error {
	// Checked here because cobra validates flag groups after this has set --home.
	if root.PersistentFlags().Changed("home") || root.PersistentFlags().Changed("host") {
		return errors.New("choose only one of --app, --home and --host")
	}
	homes, err := uicmd.AppHomes()
	if err != nil {
		return err
	}
	switch {
	case len(homes) == 0:
		return errors.New("no Kaji desktop app is running")
	case len(homes) > 1:
		return fmt.Errorf("several Kaji apps are running, choose one with --home (%q)", homes)
	}
	home := homes[0]
	if home == "" {
		// The app never sees this shell's KAJI_HOME.
		dir, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		home = filepath.Join(dir, ".kaji")
	}
	return root.PersistentFlags().Set("home", home)
}
