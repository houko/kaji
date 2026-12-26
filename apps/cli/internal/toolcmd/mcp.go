//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewMcpCmd manages the MCP servers all sessions of the daemon, or of one project, get.
func NewMcpCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "mcp", Short: "Manage the MCP servers that all sessions get, whatever their agent"}
	cmd.AddCommand(newMcpLsCmd(), newMcpSearchCmd(), newMcpAddCmd(), newMcpImportCmd(), newMcpRmCmd(), newMcpTestCmd(), newMcpLoginCmd(), newMcpLogoutCmd(), newMcpSwitchCmd("enable", "Turn a server on again", false), newMcpSwitchCmd("disable", "Turn a server off without removing it", true))
	return cmd
}

// mcpScopeFlags picks the servers of the daemon, or of a project with --project.
type mcpScopeFlags struct{ project string }

func (f *mcpScopeFlags) register(cmd *cobra.Command) {
	cmdutil.NamedVar(cmd.Flags(), &f.project, "project", "Project ID: the server belongs to the sessions of that project only")
}

func (f mcpScopeFlags) scope() protocol.SecretScope {
	if f.project != "" {
		return protocol.SecretScopeProject
	}
	return protocol.SecretScopeDaemon
}

func findMcpServer(ctx context.Context, cl *client.Client, scope protocol.SecretScope, scopeID, name string) (protocol.SharedMcpServer, error) {
	list, err := cl.ListMcpServers(ctx, scope, scopeID)
	if err != nil {
		return protocol.SharedMcpServer{}, err
	}
	i := slices.IndexFunc(list, func(s protocol.SharedMcpServer) bool { return s.Name == name })
	if i < 0 {
		return protocol.SharedMcpServer{}, fmt.Errorf("no %s MCP server is named %s", scope, name)
	}
	return list[i], nil
}

// mcpTarget is what a server runs or where it is reached, without its variables and headers, which may be credentials.
func mcpTarget(c protocol.McpServerConfig) string {
	if c.URL != "" {
		return c.URL
	}
	return strings.Join(append([]string{c.Command}, c.Args...), " ")
}

func newMcpLsCmd() *cobra.Command {
	var scope mcpScopeFlags
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List the servers of the daemon or a project",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListMcpServers(ctx, scope.scope(), scope.project)
				if err != nil {
					return err
				}
				names := make([]string, len(list))
				for i, s := range list {
					names[i] = s.Name
				}
				cmdutil.PrintOutputIDs(list, names, func() {
					rows := make([][]string, len(list))
					for i, s := range list {
						state := "on"
						if s.Disabled {
							state = "off"
						}
						if s.SignedIn {
							state += ", signed in"
						}
						rows[i] = []string{s.Name, state, s.Config.Type, cmdutil.OneLine(mcpTarget(s.Config), 80)}
					}
					cmdutil.PrintTable([]string{"NAME", "STATE", "TYPE", "COMMAND OR URL"}, rows)
				})
				return nil
			})
		},
	}
	scope.register(cmd)
	return cmd
}

func newMcpSearchCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "search <text>",
		Short: "Find servers in the official MCP registry by a part of their name",
		Long:  "Find servers in the official MCP registry, registry.modelcontextprotocol.io, by a part of their name. The daemon sends it the text and nothing else.\n\nAnybody can publish a server there: SERVER starts with who did. Nothing is installed. Add a server with kaji mcp add, with values of your own for each {name}, and keep credentials in kaji secret set.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if !cl.ServerInfo().Features.McpDirectory {
					return errors.New("this daemon does not search the MCP registry: update it")
				}
				res, err := cl.SearchMcpDirectory(ctx, args[0], "")
				if err != nil {
					return err
				}
				names := make([]string, len(res.Entries))
				for i, e := range res.Entries {
					names[i] = e.Name
				}
				cmdutil.PrintOutputIDs(res.Entries, names, func() {
					var rows [][]string
					for _, e := range res.Entries {
						version := e.Version
						if e.Deprecated {
							version += " (deprecated)"
						}
						if len(e.Options) == 0 {
							rows = append(rows, []string{e.Name, version, "cannot be used with kaji"})
						}
						for _, o := range e.Options {
							rows = append(rows, []string{e.Name, version, cmdutil.OneLine(mcpTarget(o.Config), 120)})
						}
					}
					cmdutil.PrintTable([]string{"SERVER", "VERSION", "COMMAND OR URL"}, rows)
					if res.NextCursor != "" {
						fmt.Println("There are more servers: search for a longer part of the name")
					}
				})
				return nil
			})
		},
	}
}

func newMcpAddCmd() *cobra.Command {
	var scope mcpScopeFlags
	var env, headers []string
	var transport string
	cmd := &cobra.Command{
		Use:   "add <name> <url> | add <name> -- <command> [args...]",
		Short: "Add a server or replace the one of that name",
		Long:  "Add a server or replace the one of that name.\n\n${NAME} in the command, the variables, the URL and the headers stands for the secret of that name (see kaji secret set), so a credential does not have to be written here.",
		Example: `  kaji mcp add docs https://example.com/mcp --header 'Authorization: Bearer ${DOCS_TOKEN}'
  kaji mcp add browser -- npx -y @playwright/mcp`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := protocol.McpServerConfig{Type: transport}
			var err error
			if cfg.Env, err = splitPairs(env, "=", "--env", "KEY=value"); err != nil {
				return err
			}
			if cfg.Headers, err = splitPairs(headers, ":", "--header", "'Name: value'"); err != nil {
				return err
			}
			if strings.HasPrefix(args[1], "http://") || strings.HasPrefix(args[1], "https://") {
				if len(args) > 2 || len(env) > 0 {
					return errors.New("a server with a URL takes neither arguments nor --env")
				}
				cfg.URL = args[1]
			} else {
				if len(headers) > 0 {
					return errors.New("--header is for a server with a URL")
				}
				cfg.Command, cfg.Args = args[1], args[2:]
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				return saveMcpServer(ctx, cl, protocol.SharedMcpServer{Name: args[0], Scope: scope.scope(), ScopeID: scope.project, Config: cfg})
			})
		},
	}
	scope.register(cmd)
	cmd.Flags().StringArrayVar(&env, "env", nil, "Environment variable of the command as KEY=value (repeatable)")
	cmd.Flags().StringArrayVar(&headers, "header", nil, "HTTP header of the URL as 'Name: value' (repeatable)")
	cmd.Flags().StringVar(&transport, "type", "", "Transport of the URL: http (default) or sse")
	return cmd
}

// splitPairs parses the values of a repeatable flag, each a name and a value around sep.
func splitPairs(values []string, sep, flag, form string) (map[string]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(values))
	for _, v := range values {
		name, value, ok := strings.Cut(v, sep)
		if name = strings.TrimSpace(name); !ok || name == "" {
			// The value may hold a credential, so the message does not repeat it.
			return nil, fmt.Errorf("%s takes %s", flag, form)
		}
		out[name] = strings.TrimSpace(value)
	}
	return out, nil
}

func newMcpImportCmd() *cobra.Command {
	var scope mcpScopeFlags
	cmd := &cobra.Command{
		Use:   "import <file>",
		Short: `Add the servers of a JSON file, as {"mcpServers": {"name": {"command": ...}}}`,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			servers, err := readMcpServers(args[0], "MCP server file")
			if err != nil {
				return err
			}
			if len(servers) == 0 {
				return fmt.Errorf("%s names no MCP server", args[0])
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				names := slices.Sorted(maps.Keys(servers))
				saved := make([]protocol.SharedMcpServer, len(names))
				for i, name := range names {
					var err error
					if saved[i], err = cl.SaveMcpServer(ctx, protocol.SharedMcpServer{Name: name, Scope: scope.scope(), ScopeID: scope.project, Config: servers[name]}); err != nil {
						return fmt.Errorf("%s: %w", name, err)
					}
				}
				cmdutil.PrintOutputIDs(saved, names, func() { fmt.Println("Saved MCP servers " + strings.Join(names, ", ")) })
				return nil
			})
		},
	}
	scope.register(cmd)
	return cmd
}

func saveMcpServer(ctx context.Context, cl *client.Client, srv protocol.SharedMcpServer) error {
	saved, err := cl.SaveMcpServer(ctx, srv)
	if err != nil {
		return err
	}
	cmdutil.PrintOutputIDs(saved, []string{saved.Name}, func() { fmt.Printf("Saved %s MCP server %s\n", saved.Scope, saved.Name) })
	return nil
}

func newMcpRmCmd() *cobra.Command {
	var scope mcpScopeFlags
	cmd := &cobra.Command{
		Use:   "rm <name>",
		Short: "Remove a server",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				ok, err := cl.DeleteMcpServer(ctx, scope.scope(), scope.project, args[0])
				if err != nil {
					return err
				}
				if !ok {
					return fmt.Errorf("no %s MCP server is named %s", scope.scope(), args[0])
				}
				cmdutil.PrintDone("deleted", args[0], "Deleted MCP server "+args[0])
				return nil
			})
		},
	}
	scope.register(cmd)
	return cmd
}

func newMcpTestCmd() *cobra.Command {
	var scope mcpScopeFlags
	cmd := &cobra.Command{
		Use:   "test <name>",
		Short: "Start or reach a server on the daemon's machine and list its tools",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The daemon gives a server a minute, which may include its download.
			return cmdutil.WithClient(cmdutil.RequestTimeout+time.Minute, func(ctx context.Context, cl *client.Client) error {
				srv, err := findMcpServer(ctx, cl, scope.scope(), scope.project, args[0])
				if err != nil {
					return err
				}
				res, err := cl.TestMcpServer(ctx, srv)
				if err != nil {
					return err
				}
				if res.NeedsSignIn {
					return fmt.Errorf("%s asks for a sign-in: run kaji mcp login %s", srv.Name, srv.Name)
				}
				if res.Error != "" {
					return fmt.Errorf("%s does not work: %s", srv.Name, res.Error)
				}
				cmdutil.PrintOutputIDs(res, res.Tools, func() {
					fmt.Printf("%s works and has %d tools\n", srv.Name, len(res.Tools))
					for _, t := range res.ToolList() {
						fmt.Println("  " + t.Name)
						if t.Description != "" {
							fmt.Println("    " + t.Description)
						}
					}
				})
				return nil
			})
		},
	}
	scope.register(cmd)
	return cmd
}

func newMcpLoginCmd() *cobra.Command {
	var scope mcpScopeFlags
	cmd := &cobra.Command{
		Use:   "login <name>",
		Short: "Sign in to a server with OAuth",
		Long:  "Sign in to a server with OAuth. Open the printed page in a browser on this computer, which need not be the daemon's. The daemon keeps the sign-in sealed, renews it, and adds it to what sessions send to the server; they never see it.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(10*time.Minute, func(ctx context.Context, cl *client.Client) error {
				srv, err := findMcpServer(ctx, cl, scope.scope(), scope.project, args[0])
				if err != nil {
					return err
				}
				res, err := cl.SignInMcpServer(ctx, srv, func(page string) {
					fmt.Fprintln(os.Stderr, "Sign in at "+page)
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(res, []string{srv.Name}, func() { fmt.Printf("Signed in to %s, which has %d tools\n", srv.Name, len(res.Tools)) })
				return nil
			})
		},
	}
	scope.register(cmd)
	return cmd
}

func newMcpLogoutCmd() *cobra.Command {
	var scope mcpScopeFlags
	cmd := &cobra.Command{
		Use:   "logout <name>",
		Short: "Forget the sign-in to a server",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				srv, err := findMcpServer(ctx, cl, scope.scope(), scope.project, args[0])
				if err != nil {
					return err
				}
				if err := cl.SignOutMcpServer(ctx, srv); err != nil {
					return err
				}
				cmdutil.PrintDone("signed-out", srv.Name, "Signed out of "+srv.Name)
				return nil
			})
		},
	}
	scope.register(cmd)
	return cmd
}

func newMcpSwitchCmd(use, short string, disabled bool) *cobra.Command {
	var scope mcpScopeFlags
	cmd := &cobra.Command{
		Use:   use + " <name>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				srv, err := findMcpServer(ctx, cl, scope.scope(), scope.project, args[0])
				if err != nil {
					return err
				}
				srv.Disabled = disabled
				return saveMcpServer(ctx, cl, srv)
			})
		},
	}
	scope.register(cmd)
	return cmd
}
