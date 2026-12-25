//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/prompts"
	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/shell"
)

// NewPromptCmd manages saved prompts: named, reusable prompt templates the composer, sessions and this command share.
func NewPromptCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "prompt", Aliases: []string{"prompts"}, Short: "List, show, run and edit saved prompts"}
	cmd.AddCommand(newPromptListCmd(), newPromptShowCmd(), newPromptRunCmd(), newPromptEditCmd(), newPromptResetCmd())
	return cmd
}

func newPromptListCmd() *cobra.Command {
	var workspaceID string
	cmd := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List saved prompts: the workspace repository's (with --workspace), this host's and the built-in ones",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				resp, err := cl.ListPrompts(ctx, workspaceID)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(resp.Prompts, func() {
					tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
					if !cmdutil.FlagNoHeaders {
						fmt.Fprintln(tw, "NAME\tSCOPE\tFIELDS\tTITLE")
					}
					for _, p := range resp.Prompts {
						fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p.Name, describePromptScope(p), promptFieldNames(p), p.DisplayTitle())
					}
					_ = tw.Flush()
					if resp.RepoError != "" {
						fmt.Fprintln(os.Stderr, "Some repository prompts were skipped:", resp.RepoError)
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&workspaceID, "workspace", "", "Include this workspace's repository prompts")
	return cmd
}

func newPromptShowCmd() *cobra.Command {
	var workspaceID string
	var fieldPairs []string
	var render bool
	cmd := &cobra.Command{
		Use:   "show <name>",
		Short: "Show a saved prompt, or with --render the text it renders to",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fields, err := parseFieldPairs(fieldPairs)
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if render {
					out, err := cl.RenderPrompt(ctx, protocol.PromptRenderRequest{Name: args[0], WorkspaceID: workspaceID, Fields: fields})
					if err != nil {
						return err
					}
					cmdutil.PrintOutput(out, func() { fmt.Println(out.Text) })
					return nil
				}
				p, err := findPrompt(ctx, cl, workspaceID, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(p, func() {
					fmt.Printf("%s (%s)\n", p.Name, describePromptScope(p))
					if p.Title != "" {
						fmt.Println("Title:      ", p.Title)
					}
					if p.Description != "" {
						fmt.Println("Description:", p.Description)
					}
					if p.Source != "" {
						fmt.Println("Source:     ", p.Source)
					}
					for _, f := range p.Fields {
						req := ""
						if f.Required {
							req = ", required"
						}
						fmt.Printf("Field:       %s (%s%s)\n", f.Name, f.EffectiveType(), req)
					}
					fmt.Println()
					fmt.Println(p.Body)
				})
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&workspaceID, "workspace", "", "Resolve the name in this workspace, so its repository prompts win")
	f.StringArrayVar(&fieldPairs, "field", nil, "Field value as key=value, repeatable (with --render)")
	f.BoolVar(&render, "render", false, "Print the rendered text instead of the template")
	return cmd
}

func newPromptRunCmd() *cobra.Command {
	var sessionID, workspaceID, behavior string
	var newSession bool
	var fieldPairs []string
	cmd := &cobra.Command{
		Use:   "run <name>",
		Short: "Render a saved prompt and send it to a session (--session), or start a session with it (--workspace with --new)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fields, err := parseFieldPairs(fieldPairs)
			if err != nil {
				return err
			}
			if (sessionID == "") == !newSession {
				return errors.New("pass --session ID, or --workspace ID with --new")
			}
			if newSession && workspaceID == "" {
				return errors.New("--new needs --workspace")
			}
			req := protocol.PromptRunRequest{Name: args[0], SessionID: sessionID, WorkspaceID: workspaceID, NewSession: newSession, Fields: fields, ActiveTurnBehavior: behavior}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.RunPrompt(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					verb := "Sent to"
					if res.Created {
						verb = "Started"
					}
					fmt.Printf("%s %s (%s)\n", verb, res.Session.ID, res.Session.Title)
				})
				return nil
			})
		},
	}
	f := cmd.Flags()
	cmdutil.SessionFlag(cmd, &sessionID, "Session to send the prompt to")
	f.StringVar(&workspaceID, "workspace", "", "Workspace to start the new session in (with --new)")
	f.BoolVar(&newSession, "new", false, "Start a new session with the prompt's provider, model and mode")
	f.StringArrayVar(&fieldPairs, "field", nil, "Field value as key=value, repeatable")
	f.StringVar(&behavior, "behavior", "", "For a running session: queue (default), steer or interrupt")
	return cmd
}

func newPromptEditCmd() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "edit <name>",
		Short: "Create or edit one of this host's saved prompts in $EDITOR (or from --file), as Markdown with YAML front matter; editing a built-in prompt saves a copy that replaces it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if err := protocol.ValidatePromptName(name); err != nil {
				return err
			}
			var content []byte
			if file != "" {
				b, err := os.ReadFile(file)
				if err != nil {
					return err
				}
				content = b
			} else {
				current := protocol.SavedPrompt{Name: name, Body: "Describe the task. Use {{field}} placeholders and {{branch}}, {{base}}, {{diff_files}} or {{selection}}."}
				if err := cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					p, err := findPrompt(ctx, cl, "", name)
					if err == nil {
						current = p
					}
					return nil
				}); err != nil {
					return err
				}
				// The editor runs outside any daemon call, so it can stay open as long as the user needs.
				b, err := editInEditor(name, current)
				if err != nil {
					return err
				}
				content = b
			}
			p, err := prompts.ParseFile(name, content)
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				saved, err := cl.UpsertPrompt(ctx, p)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(saved, func() { fmt.Printf("Saved %s\n", saved.Name) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "Read the prompt from this Markdown file instead of opening $EDITOR")
	return cmd
}

func newPromptResetCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "rm <name>",
		Aliases: []string{"reset"},
		Short:   "Delete one of this host's saved prompts; for an edited built-in prompt this restores the default",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.DeletePrompt(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]string{"deleted": args[0]}, func() { fmt.Printf("Deleted %s\n", args[0]) })
				return nil
			})
		},
	}
}

// editInEditor writes p to a temporary Markdown file, opens it in $VISUAL or $EDITOR (vi when neither is set) and returns what the editor saved.
func editInEditor(name string, p protocol.SavedPrompt) ([]byte, error) {
	content, err := prompts.FormatFile(p)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "kaji-prompt-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, name+".md")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		return nil, err
	}
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}
	argv, err := shell.Fields(editor, nil)
	if err != nil || len(argv) == 0 {
		return nil, fmt.Errorf("cannot run editor %q: %v", editor, err)
	}
	c := exec.Command(argv[0], append(argv[1:], path)...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		return nil, fmt.Errorf("editor %s: %w", argv[0], err)
	}
	return os.ReadFile(path)
}

// findPrompt resolves name among the prompts workspaceID can use.
func findPrompt(ctx context.Context, cl *client.Client, workspaceID, name string) (protocol.SavedPrompt, error) {
	resp, err := cl.ListPrompts(ctx, workspaceID)
	if err != nil {
		return protocol.SavedPrompt{}, err
	}
	for _, p := range resp.Prompts {
		if p.Name == name {
			return p, nil
		}
	}
	return protocol.SavedPrompt{}, fmt.Errorf("no saved prompt named %q", name)
}

// parseFieldPairs reads --field key=value flags.
func parseFieldPairs(pairs []string) (map[string]string, error) {
	out := make(map[string]string, len(pairs))
	for _, kv := range pairs {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("--field %q: want key=value", kv)
		}
		out[strings.TrimSpace(k)] = v
	}
	return out, nil
}

func describePromptScope(p protocol.SavedPrompt) string {
	switch {
	case p.Scope == protocol.PromptScopeDaemon && p.ShadowsBuiltin():
		return "edited builtin"
	case p.Scope == protocol.PromptScopeRepo && p.Source != "":
		return "repo " + p.Source
	}
	return string(p.Scope)
}

func promptFieldNames(p protocol.SavedPrompt) string {
	names := make([]string, 0, len(p.Fields))
	for _, f := range p.Fields {
		names = append(names, f.Name)
	}
	if len(names) == 0 {
		return "-"
	}
	return strings.Join(names, ",")
}
