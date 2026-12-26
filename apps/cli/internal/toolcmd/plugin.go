//go:build !js

package toolcmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/plugins"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewPluginCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "plugin", Short: "Manage Kaji plugins"}
	cmd.AddCommand(&cobra.Command{
		Use:   "ls",
		Short: "List installed plugins",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListPlugins(ctx)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(list, func() { printPluginTable(list) })
			return nil
		},
	})
	addPluginRuntimeCommands(cmd)
	cmd.AddCommand(newPluginShowCmd(), newPluginSettingsCmd(), newPluginCallCmd(), newPluginRunCmd())
	return cmd
}

func printPluginTable(list []protocol.PluginManifest) {
	for _, p := range list {
		status := p.Status
		if status == "" {
			if p.Enabled {
				status = "enabled"
			} else {
				status = "disabled"
			}
		}
		rev := ""
		if p.Installation != nil && p.Installation.Revision != "" {
			rev = p.Installation.Revision
			if len(rev) > 12 {
				rev = rev[:12]
			}
		}
		fmt.Printf("%-28s %-10s %-10s %-9s %-12s %s\n", p.ID, p.Version, p.Source, status, rev, p.Name)
		if p.StatusError != "" {
			fmt.Printf("    error: %s\n", p.StatusError)
		}
	}
}

func withPluginClient(timeout time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	return fn(ctx, cl)
}

// addPluginRuntimeCommands registers plugin lifecycle commands: init, install/add, logs, update, reload, enable, disable, remove, and the global switch.
func addPluginRuntimeCommands(cmd *cobra.Command) {
	var initID string
	initCmd := &cobra.Command{
		Use:   "init <directory>",
		Short: "Create a runnable local plugin (manifest and Node server)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			files, err := plugins.Scaffold(args[0], initID)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(files, func() {
				for _, f := range files {
					fmt.Println("created", f)
				}
				fmt.Printf("Install it with: kaji plugin install %s\n", filepath.Dir(files[0]))
			})
			return nil
		},
	}
	initCmd.Flags().StringVar(&initID, "id", "", "Manifest plugin ID (defaults to the directory name)")

	var installID, installRef string
	installCmd := &cobra.Command{
		Use:     "install <source>",
		Aliases: []string{"add"},
		Short:   "Trust and install a plugin from a directory, git:owner/repo[:subdir], a Git URL, or npm:package[@version]",
		Long:    "Plugins are trusted, unsandboxed code: their server process and build steps run with the daemon user's access on the daemon host.",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			source := args[0]
			if src, err := plugins.ParseSource(source); err == nil && src.Kind == "directory" {
				if source, err = cmdutil.WorkingDir(src.Path); err != nil {
					return err
				}
			}
			return withPluginClient(10*time.Minute, func(ctx context.Context, cl *client.Client) error {
				p, err := cl.InstallPluginSource(ctx, protocol.PluginSourceInstallRequest{Source: source, ID: installID, Ref: installRef})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(p, func() {
					fmt.Printf("Installed plugin %s (%s) from %s\n", p.ID, p.Version, p.Source)
					if p.Status == protocol.PluginStatusDisabled {
						fmt.Println("Plugins are globally disabled; run `kaji plugin global on` to start installed plugins.")
					}
				})
				return nil
			})
		},
	}
	installCmd.Flags().StringVar(&installID, "id", "", "Runtime plugin ID (defaults to the manifest id)")
	installCmd.Flags().StringVar(&installRef, "ref", "", "Git branch, tag, or commit (npm: version or tag)")

	var logLimit int
	logsCmd := &cobra.Command{
		Use:   "logs <id>",
		Short: "Show recent plugin output",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withPluginClient(15*time.Second, func(ctx context.Context, cl *client.Client) error {
				logs, err := cl.PluginLogs(ctx, args[0], logLimit)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(logs, func() {
					for _, l := range logs {
						fmt.Printf("%s [%s] %s\n", l.Time.Local().Format("15:04:05"), l.Stream, l.Text)
					}
				})
				return nil
			})
		},
	}
	logsCmd.Flags().IntVar(&logLimit, "tail", 200, "Number of lines (0 for all retained lines)")

	var updAll, updCheck, updYes bool
	var updRef, updVersion string
	updateCmd := &cobra.Command{
		Use:   "update [id]",
		Short: "Review and update git/npm plugins",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := ""
			if len(args) == 1 {
				id = args[0]
			}
			if (id == "") == !updAll {
				return errors.New("choose one plugin id or pass --all")
			}
			if updRef != "" && updVersion != "" {
				return errors.New("choose --ref or --version, not both")
			}
			var previews []protocol.PluginUpdatePreview
			err := withPluginClient(20*time.Minute, func(ctx context.Context, cl *client.Client) error {
				var err error
				previews, err = cl.PreviewPluginUpdates(ctx, protocol.PluginUpdatePreviewRequest{PluginID: id, Ref: updRef, Version: updVersion})
				return err
			})
			if err != nil {
				return err
			}
			var proposals []protocol.PluginUpdateProposal
			var unchecked error
			for _, pv := range previews {
				if pv.Outcome == "error" {
					unchecked = errors.Join(unchecked, fmt.Errorf("check %s: %s", pv.PluginID, pv.Error))
				}
				if pv.Proposal != nil {
					proposals = append(proposals, *pv.Proposal)
				}
			}
			if !cmdutil.StructuredOutput() && !cmdutil.FlagQuiet {
				for _, pv := range previews {
					line := fmt.Sprintf("%-28s %-12s", pv.PluginID, pv.Outcome)
					if pv.Outcome == "available" {
						line += fmt.Sprintf(" %s -> %s", cmdutil.ShortRev(pv.Current), cmdutil.ShortRev(pv.Target))
					}
					if pv.Error != "" {
						line += " " + pv.Error
					}
					fmt.Println(line)
				}
			}
			explicit := updRef != "" || updVersion != ""
			if updCheck || len(proposals) == 0 {
				if cmdutil.StructuredOutput() || cmdutil.FlagQuiet {
					cmdutil.PrintOutput(previews, func() {})
				}
				return unchecked
			}
			// The question waits for a person, so the connection is opened again after it.
			if !updYes && !explicit {
				if !cmdutil.Confirm(fmt.Sprintf("Apply %d update(s)?", len(proposals))) {
					return errors.New("update declined")
				}
			}
			return withPluginClient(20*time.Minute, func(ctx context.Context, cl *client.Client) error {
				results, err := cl.ApplyPluginUpdates(ctx, proposals)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(results, func() {
					for _, r := range results {
						line := fmt.Sprintf("%-28s %s", r.PluginID, r.Outcome)
						if r.Error != "" {
							line += " " + r.Error
						}
						fmt.Println(line)
					}
				})
				failed := unchecked
				for _, r := range results {
					if r.Outcome != "updated" {
						failed = errors.Join(failed, fmt.Errorf("update %s: %s", r.PluginID, cmp.Or(r.Error, r.Outcome)))
					}
				}
				return failed
			})
		},
	}
	updateCmd.Flags().BoolVar(&updAll, "all", false, "Review every managed plugin")
	updateCmd.Flags().BoolVar(&updCheck, "check", false, "Show available updates without installing")
	updateCmd.Flags().BoolVar(&updYes, "yes", false, "Apply displayed updates without asking")
	updateCmd.Flags().StringVar(&updRef, "ref", "", "Apply a Git branch, tag, or commit without asking")
	updateCmd.Flags().StringVar(&updVersion, "version", "", "Apply an npm version, tag, or range without asking")

	reloadCmd := &cobra.Command{
		Use:   "reload <id>",
		Short: "Stop a plugin, re-read it from disk and start it again",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withPluginClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				p, err := cl.ReloadPlugin(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(p, func() { printPluginTable([]protocol.PluginManifest{p}) })
				return nil
			})
		},
	}

	toggle := func(use, short string, enabled bool) *cobra.Command {
		return &cobra.Command{
			Use:   use + " <id>",
			Short: short,
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return withPluginClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
					p, err := cl.TogglePlugin(ctx, args[0], enabled)
					if err != nil {
						return err
					}
					cmdutil.PrintOutput(p, func() { printPluginTable([]protocol.PluginManifest{p}) })
					return nil
				})
			},
		}
	}

	removeCmd := &cobra.Command{
		Use:   "remove <id>",
		Short: "Remove a plugin (managed git/npm checkouts are deleted, directories are kept)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withPluginClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				if err := cl.RemovePlugin(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]string{"removed": args[0]}, func() { fmt.Println("Removed plugin", args[0]) })
				return nil
			})
		},
	}

	globalCmd := &cobra.Command{
		Use:       "global <on|off>",
		Short:     "Turn every installed plugin on or off (pluginsEnabled); built-in plugins are unaffected",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			var enabled bool
			switch strings.ToLower(args[0]) {
			case "on", "true", "enable":
				enabled = true
			case "off", "false", "disable":
				enabled = false
			default:
				return fmt.Errorf("expected on or off, got %q", args[0])
			}
			return withPluginClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				if err := cl.SetPluginsEnabled(ctx, enabled); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]bool{"pluginsEnabled": enabled}, func() { fmt.Println("pluginsEnabled:", enabled) })
				return nil
			})
		},
	}

	cmd.AddCommand(initCmd, installCmd, logsCmd, updateCmd, reloadCmd,
		toggle("enable", "Enable a plugin", true),
		toggle("disable", "Disable a plugin", false),
		removeCmd, globalCmd)
}
