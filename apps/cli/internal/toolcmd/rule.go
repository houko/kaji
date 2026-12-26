//go:build !js

package toolcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewRuleCmd manages the rules that the daemon gives to every new session.
func NewRuleCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "rule",
		Aliases: []string{"rules"},
		Short:   "Manage what every new session of a project, or of the host, is told",
		Long:    "Manage what every new session of a project, or of the host, is told, whoever starts it: the app, a board, a schedule, a workflow or this command. Sessions that run already keep the rules they started with (see kaji session brief).",
	}
	cmd.AddCommand(newRuleLsCmd(), newRuleAddCmd(), newRuleEditCmd(), newRuleSwitchCmd("on", "Give a rule to new sessions again", false), newRuleSwitchCmd("off", "Keep a rule without giving it to new sessions", true), newRuleRmCmd())
	return cmd
}

// withRules runs fn against a daemon that keeps rules.
func withRules(fn func(ctx context.Context, cl *client.Client) error) error {
	return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
		if !cl.ServerInfo().Features.StoredRules {
			return errors.New("this daemon does not keep rules: update it")
		}
		return fn(ctx, cl)
	})
}

// refuseSessionRules keeps a session from adopting its own rules, which nobody would have read. It is a guard against eagerness, not a boundary: a program with the user's rights can clear the variable.
func refuseSessionRules() error {
	if os.Getenv("KAJI_SESSION_ID") != "" {
		return errors.New("a session cannot change the rules of later sessions; offer one with the propose_project_rule tool, or ask the user to run this command")
	}
	return nil
}

func liveRules(ctx context.Context, cl *client.Client) ([]protocol.StoredRule, error) {
	list, err := cl.ListRules(ctx)
	return slices.DeleteFunc(list, func(r protocol.StoredRule) bool { return r.Deleted }), err
}

// changeRule saves what change makes of the rule that ref names, by its ID or the beginning of it.
func changeRule(ref, action string, change func(*protocol.StoredRule) error) error {
	if err := refuseSessionRules(); err != nil {
		return err
	}
	return withRules(func(ctx context.Context, cl *client.Client) error {
		r, err := findRule(ctx, cl, ref)
		if err != nil {
			return err
		}
		if err := change(&r); err != nil {
			return err
		}
		r.Version++
		saved, err := cl.SaveRule(ctx, r)
		if err != nil {
			return err
		}
		if saved.Version != r.Version || saved.Body != r.Body || saved.Disabled != r.Disabled {
			return fmt.Errorf("rule %s changed meanwhile; try again", r.ID)
		}
		cmdutil.PrintOutputIDs(saved, []string{saved.ID}, func() { fmt.Printf("%s rule %s\n", action, saved.ID) })
		return nil
	})
}

func findRule(ctx context.Context, cl *client.Client, ref string) (protocol.StoredRule, error) {
	list, err := liveRules(ctx, cl)
	if err != nil {
		return protocol.StoredRule{}, err
	}
	var found []protocol.StoredRule
	for _, r := range list {
		if r.ID == ref {
			return r, nil
		}
		if ref != "" && strings.HasPrefix(r.ID, ref) {
			found = append(found, r)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return protocol.StoredRule{}, fmt.Errorf("rule not found: %s (see kaji rule ls)", ref)
	}
	return protocol.StoredRule{}, fmt.Errorf("%s names %d rules; write more of the ID", ref, len(found))
}

func newRuleLsCmd() *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List the rules of this host",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRules(func(ctx context.Context, cl *client.Client) error {
				list, err := liveRules(ctx, cl)
				if err != nil {
					return err
				}
				if project != "" {
					list = slices.DeleteFunc(list, func(r protocol.StoredRule) bool {
						return r.Scope == protocol.RuleScopeProject && r.ProjectID != project
					})
				}
				ids, rows := make([]string, len(list)), make([][]string, len(list))
				for i, r := range list {
					where := r.Scope
					if r.ProjectID != "" {
						where = r.ProjectID
					}
					state := "on"
					if r.Disabled {
						state = "off"
					}
					ids[i], rows[i] = r.ID, []string{r.ID, state, where, cmdutil.OrDash(r.Author), cmdutil.OneLine(r.Body, 100)}
				}
				cmdutil.PrintOutputIDs(list, ids, func() {
					cmdutil.PrintTable([]string{"ID", "STATE", "FOR", "AUTHOR", "RULE"}, rows)
				})
				return nil
			})
		},
	}
	cmdutil.NamedVar(cmd.Flags(), &project, "project", "Project ID: only the rules its sessions get")
	return cmd
}

func newRuleAddCmd() *cobra.Command {
	var scope, project, reason string
	cmd := &cobra.Command{
		Use:   "add <rule>",
		Short: "Add a rule for new sessions",
		Example: `  kaji rule add "Run make generate before the tests: the API client is not checked in"
  kaji rule add --scope host "Use pnpm, not npm"`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseSessionRules(); err != nil {
				return err
			}
			r := protocol.StoredRule{Scope: scope, ProjectID: project, Body: strings.TrimSpace(strings.Join(args, " ")), Reason: reason, Version: 1}
			if project != "" && scope != protocol.RuleScopeProject {
				return errors.New("--project is for a rule of a project, not with --scope " + scope)
			}
			return withRules(func(ctx context.Context, cl *client.Client) (err error) {
				if scope == protocol.RuleScopeProject && project == "" {
					if r.ProjectID, err = cmdutil.CurrentProjectID(ctx, cl); err != nil {
						return fmt.Errorf("%w, or use --scope host", err)
					}
				}
				saved, err := cl.SaveRule(ctx, r)
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(saved, []string{saved.ID}, func() { fmt.Printf("Added rule %s\n", saved.ID) })
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&scope, "scope", protocol.RuleScopeProject, "Sessions that get it: project, host, or global for every host you use with the app")
	cmdutil.NamedVar(f, &project, "project", "Project ID (default: the project of the current directory)")
	f.StringVar(&reason, "reason", "", "Why you keep the rule")
	return cmd
}

func newRuleEditCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "edit <id> <rule>",
		Short: "Replace the text of a rule",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return changeRule(args[0], "Changed", func(r *protocol.StoredRule) error {
				r.Body = strings.TrimSpace(strings.Join(args[1:], " "))
				return nil
			})
		},
	}
}

func newRuleSwitchCmd(name, short string, off bool) *cobra.Command {
	return &cobra.Command{
		Use:   name + " <id>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return changeRule(args[0], "Switched "+name, func(r *protocol.StoredRule) error {
				if r.Disabled == off {
					return fmt.Errorf("rule %s is %s already", r.ID, name)
				}
				r.Disabled = off
				return nil
			})
		},
	}
}

func newRuleRmCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "rm <id>",
		Aliases: []string{"delete"},
		Short:   "Delete a rule",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseSessionRules(); err != nil {
				return err
			}
			return withRules(func(ctx context.Context, cl *client.Client) error {
				r, err := findRule(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if err := cl.DeleteRule(ctx, r.ID); err != nil {
					return err
				}
				cmdutil.PrintDone("deleted", r.ID, "Deleted rule "+r.ID)
				return nil
			})
		},
	}
}
