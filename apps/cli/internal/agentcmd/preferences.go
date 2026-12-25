//go:build !js

package agentcmd

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newAgentPreferencesCmd shows or changes what the apps preselect for a new agent; without flags it shows it.
func newAgentPreferencesCmd() *cobra.Command {
	var provider, model, mode, thinking, project, worktree string
	cmd := &cobra.Command{
		Use:     "preferences",
		Aliases: []string{"prefs"},
		Short:   "Show or change what the Kaji apps preselect for a new agent: provider, model, mode, thinking and worktree",
		Long:    "Show or change what the Kaji apps preselect for a new agent. The choices are kept per provider on the daemon and shared by every app connected to it. kaji run does not use them.",
		RunE: func(cmd *cobra.Command, args []string) error {
			changed := cmd.Flags().Changed
			forProvider := changed("model") || changed("mode") || changed("thinking")
			switch {
			case forProvider && provider == "":
				return errors.New("--model, --mode and --thinking need --provider")
			case changed("provider") && provider == "":
				return errors.New("--provider cannot be empty")
			case changed("mode") && mode == "", changed("thinking") && thinking == "":
				return errors.New("--mode and --thinking cannot be empty")
			case changed("project") != changed("worktree"):
				return errors.New("--project and --worktree go together")
			case changed("worktree") && worktree != "on" && worktree != "off":
				return errors.New("--worktree must be on or off")
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				prefs, err := cl.AgentPreferences(ctx)
				if err != nil {
					return err
				}
				var changes []protocol.AgentPreferenceChange
				if provider != "" {
					p, err := cmdutil.FindProvider(ctx, cl, provider)
					if err != nil {
						return err
					}
					forModel := prefs.ProviderPreferences[p.Provider].Model
					change := protocol.AgentPreferenceChange{Provider: p.Provider, Mode: mode, Thinking: thinking}
					if changed("model") {
						change.Model, forModel = &model, model
					}
					if thinking != "" && forModel == "" {
						return errors.New("--thinking is kept per model, so pass --model too")
					}
					if err := cmdutil.CheckProviderChoice(p, forModel, thinking); err != nil {
						return err
					}
					if mode != "" && len(p.Modes) > 0 && !slices.ContainsFunc(p.Modes, func(m protocol.AgentMode) bool { return m.ID == mode }) {
						return fmt.Errorf("%s has no mode %q", p.Provider, mode)
					}
					changes = append(changes, change)
				}
				if project != "" {
					path, err := preferenceProjectPath(ctx, cl, project)
					if err != nil {
						return err
					}
					changes = append(changes, protocol.AgentPreferenceChange{WorktreeByProject: map[string]bool{path: worktree == "on"}})
				}
				for _, change := range changes {
					if prefs, err = cl.UpdateAgentPreferences(ctx, change); err != nil {
						return err
					}
				}
				cmdutil.PrintOutput(prefs, func() { printPreferences(prefs) })
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&provider, "provider", "", "Provider to preselect")
	f.StringVar(&model, "model", "", "Model to preselect for --provider (empty: the provider's default)")
	f.StringVar(&mode, "mode", "", "Mode to preselect for --provider")
	f.StringVar(&thinking, "thinking", "", "Thinking option to preselect for the model of --provider")
	f.StringVar(&project, "project", "", "Project ID, name or path that --worktree applies to")
	f.StringVar(&worktree, "worktree", "", "Whether new work in --project starts in a worktree of its own: on or off")
	return cmd
}

func preferenceProjectPath(ctx context.Context, cl *client.Client, ref string) (string, error) {
	list, err := cl.ListProjects(ctx)
	if err != nil {
		return "", err
	}
	dir := ref
	if abs, err := filepath.Abs(ref); err == nil {
		dir = abs
	}
	var named []string
	for _, p := range list {
		if p.ID == ref || p.Path == ref || p.Path == dir {
			return p.Path, nil
		}
		if p.Name == ref {
			named = append(named, p.Path)
		}
	}
	switch len(named) {
	case 0:
		return "", fmt.Errorf("project not found: %s", ref)
	case 1:
		return named[0], nil
	}
	return "", fmt.Errorf("several projects are named %q; pass an ID or path", ref)
}

func printPreferences(prefs protocol.AgentPreferences) {
	var rows [][]string
	for _, id := range slices.Sorted(maps.Keys(prefs.ProviderPreferences)) {
		p := prefs.ProviderPreferences[id]
		name := id
		if id == prefs.Provider {
			name += " *"
		}
		rows = append(rows, []string{name, cmdutil.FirstNonEmpty(p.Model, "default"), cmdutil.FirstNonEmpty(p.Mode, "default"), cmdutil.FirstNonEmpty(p.ThinkingByModel[p.Model], "default")})
	}
	if _, ok := prefs.ProviderPreferences[prefs.Provider]; !ok && prefs.Provider != "" {
		rows = append(rows, []string{prefs.Provider + " *", "default", "default", "default"})
	}
	cmdutil.PrintTable([]string{"PROVIDER", "MODEL", "MODE", "THINKING"}, rows)
	if len(prefs.WorktreeByProject) > 0 {
		fmt.Println()
		rows = nil
		for _, path := range slices.Sorted(maps.Keys(prefs.WorktreeByProject)) {
			rows = append(rows, []string{path, strconv.FormatBool(prefs.WorktreeByProject[path])})
		}
		cmdutil.PrintTable([]string{"PROJECT", "NEW WORKTREE"}, rows)
	}
}
