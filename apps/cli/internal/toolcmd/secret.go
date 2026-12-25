//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/term"
)

// NewSecretCmd manages write-only secrets: values are read from stdin or a prompt that does not echo, and no command prints one back (Amp's secret store).
func NewSecretCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "secret", Short: "Manage write-only secrets injected into sessions, terminals and scripts as environment variables"}
	var scope secretScopeFlags
	setCmd := &cobra.Command{
		Use:   "set <NAME>",
		Short: "Add a secret or replace its value, read from stdin or a prompt that does not echo",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sc, id, err := scope.resolve()
			if err != nil {
				return err
			}
			if err := checkSecretName(args[0]); err != nil {
				return err
			}
			value, err := ReadSecretValue(os.Stdin, os.Stderr, args[0])
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				info, err := cl.SetSecret(ctx, protocol.SecretSetRequest{Scope: sc, ScopeID: id, Name: args[0], Value: value})
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(info, []string{info.Name}, func() {
					fmt.Printf("Saved %s secret %s\n", info.Scope, info.Name)
					if info.Short {
						fmt.Fprintf(os.Stderr, "Warning: values shorter than %d characters are masked wherever they appear, including normal words.\n", protocol.ShortSecretValueLen)
					}
				})
				return nil
			})
		},
	}
	scope.register(setCmd)

	var lsScope secretScopeFlags
	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List secret names of the daemon, a project or a workspace",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			sc, id, err := lsScope.resolve()
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListSecrets(ctx, sc, id)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, 0, len(list))
					for _, s := range list {
						rows = append(rows, []string{s.Name, string(s.Scope), cmdutil.OrDash(s.ScopeID), s.UpdatedAt.Local().Format("2006-01-02 15:04")})
					}
					cmdutil.PrintTable([]string{"NAME", "SCOPE", "SCOPE ID", "UPDATED"}, rows)
				})
				return nil
			})
		},
	}
	lsScope.register(lsCmd)

	var rmScope secretScopeFlags
	rmCmd := &cobra.Command{
		Use:   "rm <NAME>",
		Short: "Delete a secret",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sc, id, err := rmScope.resolve()
			if err != nil {
				return err
			}
			if err := checkSecretName(args[0]); err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				ok, err := cl.DeleteSecret(ctx, sc, id, args[0])
				if err != nil {
					return err
				}
				if !ok {
					return fmt.Errorf("no %s secret named %s", sc, args[0])
				}
				cmdutil.PrintOutputIDs(map[string]any{"deleted": true, "name": args[0]}, args[:1], func() { fmt.Printf("Deleted %s secret %s\n", sc, args[0]) })
				return nil
			})
		},
	}
	rmScope.register(rmCmd)

	cmd.AddCommand(setCmd, lsCmd, rmCmd)
	return cmd
}

// checkSecretName refuses a name the daemon would. The message does not repeat it, because a mistyped command can hold the value there, as NAME=value does.
func checkSecretName(name string) error {
	if !protocol.ValidSecretName(name) {
		return errors.New("a secret's name has only upper-case letters, digits and underscores and does not start with a digit; its value is not an argument, kaji secret set reads it from standard input or a prompt")
	}
	return nil
}

// secretScopeFlags picks the daemon scope, or a project or workspace with --project or --workspace.
type secretScopeFlags struct{ project, workspace string }

func (f *secretScopeFlags) register(cmd *cobra.Command) {
	cmdutil.NamedVar(cmd.Flags(), &f.project, "project", "Project ID: the secret applies to the project's workspaces")
	cmdutil.NamedVar(cmd.Flags(), &f.workspace, "workspace", "Workspace ID: the secret applies to that workspace only")
}

func (f secretScopeFlags) resolve() (protocol.SecretScope, string, error) {
	switch {
	case f.project != "" && f.workspace != "":
		return "", "", errors.New("pass at most one of --project and --workspace")
	case f.project != "":
		return protocol.SecretScopeProject, f.project, nil
	case f.workspace != "":
		return protocol.SecretScopeWorkspace, f.workspace, nil
	}
	return protocol.SecretScopeDaemon, "", nil
}

// ReadSecretValue reads a value from a prompt that does not echo when stdin is a terminal, else all of stdin without its final line break.
func ReadSecretValue(in *os.File, prompt io.Writer, name string) (string, error) {
	if term.IsTerminal(int(in.Fd())) {
		fmt.Fprintf(prompt, "Value for %s: ", name)
		b, err := term.ReadPassword(int(in.Fd()))
		fmt.Fprintln(prompt)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	b, err := io.ReadAll(io.LimitReader(in, protocol.MaxSecretValueBytes+2))
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r"), nil
}
