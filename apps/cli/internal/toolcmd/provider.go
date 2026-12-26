//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewProviderCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "provider", Short: "Inspect coding agent providers"}
	cmd.AddCommand(&cobra.Command{
		Use:   "ls",
		Short: "List available providers and status",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			list, err := cl.ListProviders(ctx)
			if err != nil {
				return err
			}
			ids := make([]string, len(list))
			for i, p := range list {
				ids[i] = p.Provider
			}
			cmdutil.PrintOutputIDs(list, ids, func() {
				for _, p := range list {
					fmt.Printf("%-12s %-12s %s\n", p.Provider, p.Status, p.Label)
					if msg := cmdutil.FirstNonEmpty(p.Error, p.CatalogError); msg != "" {
						fmt.Printf("%-12s %-12s %s\n", "", "", cmdutil.OneLine(msg, 160))
					}
				}
			})
			return nil
		},
	})
	addProviderCatalogCommands(cmd)
	cmdutil.AddOnFlag(cmd)
	return cmd
}

// addProviderCatalogCommands adds the provider models, diagnostic, refresh, install, update, commands and ACP preset subcommands.
func addProviderCatalogCommands(cmd *cobra.Command) {
	withClient := func(timeout time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
		if err != nil {
			return err
		}
		defer cl.Close()
		return fn(ctx, cl)
	}
	findProvider := func(ctx context.Context, cl *client.Client, id string) (protocol.ProviderSnapshotEntry, error) {
		list, err := cl.ListProviders(ctx)
		if err != nil {
			return protocol.ProviderSnapshotEntry{}, err
		}
		id = strings.ToLower(id)
		for _, p := range list {
			if p.Provider == id {
				return p, nil
			}
		}
		return protocol.ProviderSnapshotEntry{}, fmt.Errorf("unknown provider %q", id)
	}

	var thinking, options bool
	modelsCmd := &cobra.Command{
		Use:   "models <provider>",
		Short: "List a provider's models",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(15*time.Second, func(ctx context.Context, cl *client.Client) error {
				p, err := findProvider(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if p.CatalogError != "" && len(p.Models) == 0 {
					return fmt.Errorf("failed to fetch models for %s: %s", p.Provider, p.CatalogError)
				}
				if options {
					cmdutil.PrintOutput(p.Controls, func() { printProviderOptions(p.Controls) })
					return nil
				}
				cmdutil.PrintOutput(p.Models, func() {
					w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
					if thinking {
						fmt.Fprintln(w, "ID\tMODEL\tTHINKING IDS\tDEFAULT THINKING")
					} else {
						fmt.Fprintln(w, "ID\tMODEL\tDESCRIPTION")
					}
					for _, m := range p.Models {
						if thinking {
							ids := make([]string, 0, len(m.ThinkingOptions))
							for _, o := range m.ThinkingOptions {
								ids = append(ids, o.ID)
							}
							thinkingIDs := strings.Join(ids, ", ")
							if thinkingIDs == "" {
								thinkingIDs = "none"
							}
							def := m.DefaultThinkingOptionID
							if def == "" {
								def = "auto"
							}
							fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", m.ID, m.Label, thinkingIDs, def)
							continue
						}
						fmt.Fprintf(w, "%s\t%s\t%s\n", m.ID, m.Label, m.Description)
					}
					_ = w.Flush()
				})
				return nil
			})
		},
	}
	modelsCmd.Flags().BoolVar(&thinking, "thinking", false, "Show thinking option ids for each model")
	modelsCmd.Flags().BoolVar(&options, "options", false, "List the provider options that --option sets, with their values and models, instead of the models")
	modelsCmd.MarkFlagsMutuallyExclusive("thinking", "options")

	diagnosticCmd := &cobra.Command{
		Use:   "diagnostic <provider>",
		Short: "Show a provider's installation, version and catalog diagnostics",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(60*time.Second, func(ctx context.Context, cl *client.Client) error {
				diag, err := cl.ProviderDiagnostic(ctx, strings.ToLower(args[0]))
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(diag, func() { fmt.Println(diag.Text) })
				return nil
			})
		},
	}

	refreshCmd := &cobra.Command{
		Use:   "refresh <provider>",
		Short: "Re-discover a provider's models, modes and controls",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(3*time.Minute, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.RefreshProvider(ctx, strings.ToLower(args[0]))
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(snap, func() {
					fmt.Printf("%s: %d models, %d modes\n", snap.Provider, len(snap.Models), len(snap.Modes))
				})
				return nil
			})
		},
	}

	installCmd := &cobra.Command{
		Use:   "install <provider>",
		Short: "Run a provider's install command",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(3*time.Minute, func(ctx context.Context, cl *client.Client) error {
				out, err := cl.InstallProvider(ctx, strings.ToLower(args[0]))
				if cmdutil.StructuredOutput() {
					if err != nil {
						fmt.Fprint(os.Stderr, out)
						return err
					}
					cmdutil.PrintOutput(map[string]any{"action": "installed", "id": strings.ToLower(args[0]), "output": out}, nil)
					return nil
				}
				if out != "" {
					fmt.Println(out)
				}
				return err
			})
		},
	}

	var force bool
	checkCmd := &cobra.Command{
		Use:   "check-update [provider]",
		Short: "Check providers for newer CLI releases",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(60*time.Second, func(ctx context.Context, cl *client.Client) error {
				var checks []protocol.ProviderUpdateCheck
				if len(args) == 1 {
					c, err := cl.CheckProviderUpdate(ctx, strings.ToLower(args[0]), force)
					if err != nil {
						return err
					}
					checks = append(checks, c)
				} else {
					list, err := cl.ListProviders(ctx)
					if err != nil {
						return err
					}
					for _, p := range list {
						if p.Status != protocol.ProviderStatusReady {
							continue
						}
						c, err := cl.CheckProviderUpdate(ctx, p.Provider, force)
						if err != nil {
							return err
						}
						checks = append(checks, c)
					}
				}
				cmdutil.PrintOutput(checks, func() {
					w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
					fmt.Fprintln(w, "PROVIDER\tSTATUS\tINSTALLED\tLATEST\tMESSAGE")
					for _, c := range checks {
						fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", c.Provider, c.Status, c.InstalledVersion, c.LatestVersion, c.Message)
					}
					_ = w.Flush()
				})
				return nil
			})
		},
	}
	checkCmd.Flags().BoolVar(&force, "force", false, "Ignore cached results")

	var updateAll bool
	updateCmd := &cobra.Command{
		Use:   "update <provider>",
		Short: "Update a provider CLI, or all of them",
		Long:  "Update a provider CLI with its own updater, or with the package manager that installed it. --all updates every one that has a newer release, one after another, and leaves those alone that a session is working with.",
		Args: func(cmd *cobra.Command, args []string) error {
			if updateAll {
				return cobra.NoArgs(cmd, args)
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if updateAll {
				return withClient(2*time.Hour, updateAllProviders)
			}
			return withClient(11*time.Minute, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.UpdateProvider(ctx, strings.ToLower(args[0]))
				cmdutil.PrintOutput(res, func() {
					if res.Output != "" {
						fmt.Println(res.Output)
					}
					if err == nil && res.Version != "" {
						fmt.Printf("%s is now %s\n", res.Provider, res.Version)
					}
				})
				return err
			})
		},
	}

	updateCmd.Flags().BoolVar(&updateAll, "all", false, "Update every provider CLI that has a newer release")

	var cwd string
	commandsCmd := &cobra.Command{
		Use:   "commands <provider>",
		Short: "List a provider's native slash commands and skills",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, err := cmdutil.WorkingDir(cwd)
			if err != nil {
				return err
			}
			return withClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				cmds, err := cl.ListProviderCommands(ctx, strings.ToLower(args[0]), cwd)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(cmds, func() {
					w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
					for _, c := range cmds {
						fmt.Fprintf(w, "%s\t%s\t%s\n", c.Name, c.ArgsHint, c.Description)
					}
					_ = w.Flush()
				})
				return nil
			})
		},
	}
	commandsCmd.Flags().StringVar(&cwd, "cwd", "", "Working directory for project commands (default: current directory)")

	var agentsCwd string
	agentsCmd := &cobra.Command{
		Use:   "agents <provider>",
		Short: "List the subagents a message to a provider can call",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, err := cmdutil.WorkingDir(agentsCwd)
			if err != nil {
				return err
			}
			return withClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListSubagentDefinitions(ctx, strings.ToLower(args[0]), cwd)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
					for _, a := range list {
						fmt.Fprintf(w, "%s\t%s\t%s\n", a.Mention, a.Source, a.Description)
					}
					_ = w.Flush()
				})
				return nil
			})
		},
	}
	agentsCmd.Flags().StringVar(&agentsCwd, "cwd", "", "Working directory for the project's subagents (default: current directory)")

	acpCmd := &cobra.Command{Use: "acp", Short: "Browse and add ACP agent presets"}
	acpCmd.AddCommand(&cobra.Command{
		Use:   "ls",
		Short: "List ACP agent presets",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(15*time.Second, func(ctx context.Context, cl *client.Client) error {
				entries, err := cl.ListACPCatalog(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(entries, func() {
					w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
					fmt.Fprintln(w, "ID\tTITLE\tSTATE\tCOMMAND")
					for _, e := range entries {
						state := ""
						if e.Added {
							state = "added"
						} else if e.Installed {
							state = "installed"
						}
						fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", e.ID, e.Title, state, strings.Join(e.Command, " "))
					}
					_ = w.Flush()
				})
				return nil
			})
		},
	})
	acpCmd.AddCommand(&cobra.Command{
		Use:   "add <preset-id>",
		Short: "Add an ACP agent preset as a provider",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(15*time.Second, func(ctx context.Context, cl *client.Client) error {
				if _, err := cl.AddACPCatalogEntry(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintDone("added", args[0], "Added "+args[0])
				return nil
			})
		},
	})

	cmd.AddCommand(modelsCmd, diagnosticCmd, refreshCmd, installCmd, checkCmd, updateCmd, commandsCmd, agentsCmd, acpCmd)
	cmd.AddCommand(newProviderConfigureCmd(), newProviderVerifyCmd())
}

// printProviderOptions lists what --option can set on a provider's agents: each option's key, its values and the models that have it.
func printProviderOptions(controls []protocol.AgentOptionControl) {
	if cmdutil.FlagQuiet {
		for _, c := range controls {
			fmt.Println(c.Key)
		}
		return
	}
	if len(controls) == 0 {
		fmt.Println("This provider has no options.")
		return
	}
	rows := make([][]string, len(controls))
	for i, c := range controls {
		values := "on, off"
		if c.Type != "toggle" {
			choices := make([]string, len(c.Choices))
			for j, choice := range c.Choices {
				choices[j] = choice.Value
			}
			values = strings.Join(choices, ", ")
		}
		models := strings.Join(c.Models, ", ")
		if len(c.Models) == 0 && len(c.ModelPrefixes) == 0 {
			models = "all"
		} else if len(c.Models) == 0 {
			models = strings.Join(c.ModelPrefixes, "*, ") + "*"
		}
		rows[i] = []string{c.Key, values, models, cmdutil.OrDash(cmdutil.FirstNonEmpty(c.Description, c.Label))}
	}
	cmdutil.PrintTable([]string{"OPTION", "VALUES", "MODELS", "DESCRIPTION"}, rows)
}

// updateAllProviders updates every outdated provider CLI in turn and goes on after one that fails.
func updateAllProviders(ctx context.Context, cl *client.Client) error {
	list, err := cl.CheckProviderUpdates(ctx, true)
	if err != nil {
		return err
	}
	results := []protocol.ProviderUpdateResult{}
	var failed []error
	for _, p := range protocol.OutdatedProviders(list) {
		res, err := cl.UpdateIdleProvider(ctx, p.Provider)
		if err != nil {
			failed = append(failed, err)
			if !cmdutil.StructuredOutput() {
				fmt.Fprintln(os.Stderr, res.Output)
			}
			continue
		}
		results = append(results, res)
		if cmdutil.StructuredOutput() {
			continue
		}
		if res.Busy {
			fmt.Printf("%s was left alone: a session is working with it\n", p.Provider)
		} else {
			fmt.Printf("%s is now %s\n", p.Provider, res.Version)
		}
	}
	if cmdutil.StructuredOutput() {
		cmdutil.PrintOutput(results, nil)
	} else if len(results)+len(failed) == 0 {
		fmt.Println("Every provider CLI is up to date")
	}
	return errors.Join(failed...)
}
