//go:build !js

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/automationcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/gitcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/lab"
	"github.com/yldm-ai/kaji/apps/cli/internal/projectcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/sessioncmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/toolcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/uicmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/welcome"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

func main() {
	root := newRootCmd()
	// Before the command line is parsed, so that the daemon's build can also run what this one does not know.
	daemoncmd.ForwardToDaemonBuild(root, os.Args[1:])
	// Set here rather than in newRootCmd: a test binary does not serve the shim command.
	if exe, err := os.Executable(); err == nil {
		providers.SetEveryAPIShimLauncher(exe)
	}
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	var useApp bool
	root := &cobra.Command{
		Use:   "kaji",
		Short: "Kaji — cross-platform coding agent orchestrator & daemon CLI",
		// main prints the error once, for usage mistakes too.
		SilenceErrors: true,
		// Cobra adds --version only when this is set; the template prints the line.
		Version: server.Version,
		Run:     func(*cobra.Command, []string) { welcome.Show() },
	}
	cobra.AddTemplateFunc("kajiVersion", daemoncmd.VersionLine)
	root.SetVersionTemplate("{{kajiVersion}}\n")
	root.PersistentFlags().StringVar(&cmdutil.FlagHost, "host", "", "Daemon host:port, ws:// or anytls:// URL or pairing link ($KAJI_HOST; default: auto-discover or 127.0.0.1:6767)")
	root.PersistentFlags().StringVar(&cmdutil.FlagHome, "home", "", "Kaji home directory ($KAJI_HOME)")
	root.PersistentFlags().StringVar(&cmdutil.FlagToken, "token", "", "Daemon password/auth token")
	root.PersistentFlags().BoolVar(&cmdutil.FlagJSONOut, "json", false, "Output raw JSON (alias for --format json)")
	root.PersistentFlags().StringVarP(&cmdutil.FlagFormat, "format", "o", cmdutil.FormatTable, "Output format: table, json, yaml")
	root.PersistentFlags().BoolVarP(&cmdutil.FlagQuiet, "quiet", "q", false, "Minimal output (IDs only)")
	root.PersistentFlags().BoolVar(&cmdutil.FlagNoHeaders, "no-headers", false, "Omit table headers")
	root.PersistentFlags().BoolVar(&useApp, "app", false, "Use the daemon of the running Kaji desktop app, such as Kaji Studio (macOS)")
	root.PersistentFlags().StringVar(&cmdutil.FlagChannel, "channel", "", "With --app or ui, choose the desktop app by build: dev or release")
	root.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		// The command line parsed, so a later failure is not a usage mistake.
		cmd.SilenceUsage = true
		// The app's own CLI differs between apps that share a home and its daemon.
		bundled := cmd.Flags().Changed("bundled")
		if err := checkChannel(cmd, useApp || bundled); err != nil {
			return err
		}
		if useApp {
			if err := targetApp(root, bundled); err != nil {
				return err
			}
		}
		return cmdutil.ValidateOutputFlags()
	}
	cmdutil.RootFlagChanged = func(name string) bool { return root.PersistentFlags().Changed(name) }

	// Top-level Docker-style shortcuts, which reach a connected host as the session group does
	for _, cmd := range []*cobra.Command{
		sessioncmd.NewRunCmd(),
		sessioncmd.NewListSessionsCmd("ls"),
		sessioncmd.NewSendCmd(),
		sessioncmd.NewStopCmd(),
		sessioncmd.NewWaitCmd(),
		sessioncmd.NewAttachCmd(),
		sessioncmd.NewInspectCmd(),
		sessioncmd.NewImportCmd(),
		sessioncmd.NewDeleteSessionCmd(),
		sessioncmd.NewArchiveSessionCmd(),
		sessioncmd.NewLogsCmd(),
	} {
		cmdutil.AddOnFlag(cmd)
		root.AddCommand(cmd)
	}
	root.AddCommand(
		lab.Command(),
		uicmd.Command(),
		newStudioCmd(),
		newDaemonCmd(),
		daemoncmd.NewDemoCmd(),
		sessioncmd.NewSessionCmd(),
		projectcmd.NewProjectCmd(),
		projectcmd.NewWorkspaceCmd(),
		projectcmd.NewGCCmd(),
		toolcmd.NewTerminalCmd(),
		automationcmd.NewScheduleCmd(),
		toolcmd.NewProviderCmd(),
		projectcmd.NewPermitCmd(),
		sessioncmd.NewQuestionCmd(),
		toolcmd.NewKilnCmd(),
		toolcmd.NewGoogleCmd(),
		toolcmd.NewPluginCmd(),
		toolcmd.NewSimulatorCmd(),
		sessioncmd.NewCreationCmd(),
		gitcmd.NewForgeCmd(),
		gitcmd.NewFileCmd(),
		toolcmd.NewPromptCmd(),
		gitcmd.NewReviewCmd(),
	)
	registerExtendedCommands(root)
	root.AddCommand(daemoncmd.NewRootDaemonAliases()...)
	root.AddCommand(toolcmd.NewMetadataCmd(), daemoncmd.NewVersionCmd())
	configureSubcommandValidation(root)
	return root
}

// configureSubcommandValidation rejects unknown subcommands of command groups and rejects extra arguments on leaf commands whose usage line names none, in one tree traversal.
func configureSubcommandValidation(parent *cobra.Command) {
	for _, cmd := range parent.Commands() {
		configureSubcommandValidation(cmd)
		if !cmd.HasSubCommands() {
			if cmd.Args == nil && !strings.Contains(cmd.Use, " ") {
				cmd.Args = cobra.NoArgs
			}
			continue
		}
		if cmd.Runnable() {
			continue
		}
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			msg := fmt.Sprintf("unknown command %q for %q", args[0], cmd.CommandPath())
			// Cobra applies its default typing distance only at the root; without one only prefixes match.
			cmd.SuggestionsMinimumDistance = 2
			if near := cmd.SuggestionsFor(args[0]); len(near) > 0 {
				msg += fmt.Sprintf(", did you mean %q?", near[0])
			}
			return errors.New(msg)
		}
	}
}

// checkChannel rejects --channel where no desktop app is chosen, because it would silently do nothing.
func checkChannel(cmd *cobra.Command, choosesApp bool) error {
	switch cmdutil.FlagChannel {
	case server.ChannelDev, server.ChannelRelease:
	case "":
		if cmd.Root().PersistentFlags().Changed("channel") {
			return errors.New("--channel must be dev or release")
		}
		return nil
	default:
		return fmt.Errorf("--channel must be dev or release, not %q", cmdutil.FlagChannel)
	}
	if choosesApp {
		return nil
	}
	for c := cmd; c.HasParent(); c = c.Parent() {
		if c.Name() == "ui" && c.Parent() == cmd.Root() {
			return nil
		}
	}
	return errors.New("--channel chooses a desktop app, use it with --app or kaji ui")
}

// targetApp points the command at the home of the running desktop app, as if --home had been passed. sharedHome lets --channel choose between apps that share a home.
func targetApp(root *cobra.Command, sharedHome bool) error {
	// Checked here because cobra validates flag groups after this has set --home.
	if root.PersistentFlags().Changed("home") || root.PersistentFlags().Changed("host") {
		return errors.New("choose only one of --app, --home and --host")
	}
	// The app never sees this shell's KAJI_HOME.
	dir, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	apps, err := uicmd.Apps()
	if err != nil {
		return err
	}
	home, err := appHome(apps, cmdutil.FlagChannel, filepath.Join(dir, ".kaji"), sharedHome)
	if err != nil {
		return err
	}
	return root.PersistentFlags().Set("home", home)
}

// appHome picks the home of the running app, among those of the wanted channel unless it is empty.
func appHome(apps []uicmd.App, channel, defaultHome string, sharedHome bool) (string, error) {
	if len(apps) == 0 {
		return "", errors.New("no Kaji desktop app is running")
	}
	var list, homes, others, hosts []string
	for _, app := range apps {
		if app.Home == "" {
			app.Home = defaultHome
		}
		target := fmt.Sprintf("--home %q", app.Home)
		if app.Daemon != "" {
			target = "--host " + app.Daemon
		}
		list = append(list, fmt.Sprintf("\n  %s (%s, PID %d) %s", app.Name, app.Channel, app.PID, target))
		if channel != "" && app.Channel != channel {
			if app.Daemon == "" {
				others = append(others, app.Home)
			}
		} else if app.Daemon != "" {
			hosts = append(hosts, app.Daemon)
		} else if !slices.Contains(homes, app.Home) {
			homes = append(homes, app.Home)
		}
	}
	running := strings.Join(list, "")
	switch {
	case len(homes) == 0 && len(hosts) > 0:
		return "", fmt.Errorf("the running Kaji app was started with a daemon of its own, choose it with --host:%s", running)
	case len(homes) == 0:
		return "", fmt.Errorf("no %s build of the Kaji desktop app is running, only:%s", channel, running)
	case len(homes)+len(hosts) > 1:
		return "", fmt.Errorf("several Kaji apps are running, choose one with --channel, --home or --host:%s", running)
	case !sharedHome && slices.Contains(others, homes[0]):
		// A home has one daemon, which either app may have started.
		return "", fmt.Errorf("--channel cannot tell apart apps that share a home and its daemon, use --app alone:%s", running)
	}
	return homes[0], nil
}

// bundledCLI finds the CLI in the bundle of the running desktop app that uses home, among those of --channel when it is set.
func bundledCLI(home string) (string, error) {
	dir, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	apps, err := uicmd.Apps()
	if err != nil {
		return "", err
	}
	return appCLI(apps, cmdutil.FlagChannel, home, filepath.Join(dir, ".kaji"))
}

func appCLI(apps []uicmd.App, channel, home, defaultHome string) (string, error) {
	var found, list []string
	for _, app := range apps {
		if app.Daemon != "" || channel != "" && app.Channel != channel {
			continue
		}
		if app.Home == "" {
			app.Home = defaultHome
		}
		if filepath.Clean(app.Home) == home && !slices.Contains(found, app.CLI) {
			found = append(found, app.CLI)
			list = append(list, fmt.Sprintf("\n  %s (%s, PID %d) %s", app.Name, app.Channel, app.PID, app.CLI))
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("no running Kaji desktop app uses the home %s, start it or choose another with --app", home)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("several running Kaji desktop apps use the home %s, choose one with --channel or quit the others:%s", home, strings.Join(list, ""))
}
