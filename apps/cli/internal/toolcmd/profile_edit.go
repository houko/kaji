//go:build !js

package toolcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// profileEditCommands show, create, change and delete the profiles that `kaji run --profile` starts sessions from.
func profileEditCommands() []*cobra.Command {
	showCmd := &cobra.Command{
		Use:   "show <profile>",
		Short: "Show a profile, by name or ID",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				p, err := cmdutil.FindProfile(ctx, cl, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(p, func() { printProfile(p) })
				return nil
			})
		},
	}
	var createFlags profileFlags
	createCmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a profile to start sessions from with kaji run --profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == "" {
				return errors.New("a profile name is required")
			}
			return cmdutil.WithClient(cmdutil.ProviderCheckTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := checkProfileName(ctx, cl, name, ""); err != nil {
					return err
				}
				p := protocol.SessionProfile{Name: name}
				if err := createFlags.apply(ctx, cmd, cl, &p); err != nil {
					return err
				}
				return saveProfile(ctx, cl, p, "Created")
			})
		},
	}
	createFlags.register(createCmd)
	_ = createCmd.MarkFlagRequired("provider")

	var updateFlags profileFlags
	var newName string
	updateCmd := &cobra.Command{
		Use:   "update <profile>",
		Short: "Change a profile; sessions that exist already keep what they were created with",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !slices.ContainsFunc([]string{"name", "provider", "model", "mode", "thinking", "option", "description", "system-prompt", "system-prompt-file", "mcp-file"}, cmd.Flags().Changed) {
				return errors.New("nothing to update: pass --name, --provider, --model, --mode, --thinking, --option, --description, --system-prompt, --system-prompt-file or --mcp-file")
			}
			if cmd.Flags().Changed("name") && strings.TrimSpace(newName) == "" {
				return errors.New("--name cannot be empty")
			}
			return cmdutil.WithClient(cmdutil.ProviderCheckTimeout, func(ctx context.Context, cl *client.Client) error {
				p, err := cmdutil.FindProfile(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if cmd.Flags().Changed("name") {
					p.Name = strings.TrimSpace(newName)
					if err := checkProfileName(ctx, cl, p.Name, p.ID); err != nil {
						return err
					}
				}
				if err := updateFlags.apply(ctx, cmd, cl, &p); err != nil {
					return err
				}
				return saveProfile(ctx, cl, p, "Updated")
			})
		},
	}
	updateCmd.Flags().StringVar(&newName, "name", "", "New name")
	updateFlags.register(updateCmd)

	deleteCmd := &cobra.Command{
		Use:   "delete <profile>",
		Short: "Delete a profile, or undo the changes made to a built-in one",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				p, err := cmdutil.FindProfile(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if p.Builtin {
					return fmt.Errorf("%s is built in and cannot be deleted", p.Name)
				}
				if err := cl.DeleteProfile(ctx, p.ID); err != nil {
					return err
				}
				cmdutil.PrintDone("deleted", p.ID, fmt.Sprintf("Deleted %s (%s)", p.Name, p.ID))
				return nil
			})
		},
	}
	return []*cobra.Command{showCmd, createCmd, updateCmd, deleteCmd}
}

// checkProfileName refuses a name that another profile than ownID already answers to, since neither could be named then.
func checkProfileName(ctx context.Context, cl *client.Client, name, ownID string) error {
	list, err := cl.ListProfiles(ctx)
	if err != nil {
		return err
	}
	for _, p := range list {
		if p.ID != ownID && (p.ID == name || strings.EqualFold(p.Name, name)) {
			return fmt.Errorf("a profile named %q exists (%s); change it with kaji profile update", p.Name, p.ID)
		}
	}
	return nil
}

type profileFlags struct {
	provider, model, mode, thinking, description string
	systemPrompt, systemPromptFile, mcpFile      string
	options                                      []string
}

func (o *profileFlags) register(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringVar(&o.provider, "provider", "", "Provider or provider/model (see kaji provider ls)")
	f.StringVar(&o.model, "model", "", "Model ID (empty: the provider's default)")
	f.StringVar(&o.mode, "mode", "", "Execution mode (default, plan, full-access)")
	f.StringVar(&o.thinking, "thinking", "", "Thinking option ID")
	f.StringArrayVar(&o.options, "option", nil, "Provider option key=value, on or off for a toggle; key= takes it out (repeatable; see kaji provider models --options)")
	f.StringVar(&o.description, "description", "", "What the profile is for")
	f.StringVar(&o.systemPrompt, "system-prompt", "", "Instructions a session of the profile starts with")
	f.StringVar(&o.systemPromptFile, "system-prompt-file", "", "Read the instructions from a UTF-8 text file")
	f.StringVar(&o.mcpFile, "mcp-file", "", `JSON file with the MCP servers of the profile, as {"mcpServers": {"name": {"command": ...}}}; an empty object removes them`)
	cmd.MarkFlagsMutuallyExclusive("system-prompt", "system-prompt-file")
}

// apply puts the flags that were given into p and checks the result against the provider's catalog.
func (o *profileFlags) apply(ctx context.Context, cmd *cobra.Command, cl *client.Client, p *protocol.SessionProfile) error {
	changed := cmd.Flags().Changed
	set := func(flag string, target *string, value string) {
		if changed(flag) {
			*target = strings.TrimSpace(value)
		}
	}
	if changed("provider") {
		provider, model := cmdutil.SplitProviderModel(o.provider)
		if provider != p.Provider {
			// Models, thinking levels and options belong to a provider.
			p.Provider, p.Model, p.ThinkingOption, p.ProviderOptions = provider, "", "", nil
		}
		if model != "" {
			p.Model = model
		}
	}
	set("model", &p.Model, o.model)
	set("mode", &p.Mode, o.mode)
	set("thinking", &p.ThinkingOption, o.thinking)
	set("description", &p.Description, o.description)
	set("system-prompt", &p.SystemPrompt, o.systemPrompt)
	if changed("system-prompt-file") {
		b, err := os.ReadFile(o.systemPromptFile)
		if err != nil {
			return fmt.Errorf("read --system-prompt-file: %w", err)
		}
		p.SystemPrompt = strings.TrimSpace(string(b))
	}
	if changed("mcp-file") {
		servers, err := readMcpServers(o.mcpFile, "--mcp-file")
		if err != nil {
			return err
		}
		p.McpServers = servers
	}
	if !changed("provider") && !changed("model") && !changed("mode") && !changed("thinking") && !changed("option") {
		return nil
	}
	entry, err := cmdutil.FindProvider(ctx, cl, p.Provider)
	if err != nil {
		return err
	}
	choice := cmdutil.ProviderChoice{CurrentModel: p.Model, Options: o.options, RemoveOptions: p.ID != ""}
	if changed("provider") || changed("model") {
		choice.Model = p.Model
	}
	if changed("provider") || changed("model") || changed("thinking") {
		choice.Thinking = p.ThinkingOption
	}
	if changed("mode") {
		choice.Mode = p.Mode
	}
	options, err := cmdutil.CheckProviderChoice(ctx, cl, entry, choice)
	if err != nil {
		return err
	}
	for key, value := range options {
		if value == nil {
			delete(p.ProviderOptions, key)
			continue
		}
		if p.ProviderOptions == nil {
			p.ProviderOptions = map[string]any{}
		}
		p.ProviderOptions[key] = value
	}
	return nil
}

// readMcpServers reads the servers of a JSON file; what names the file in its errors.
func readMcpServers(path, what string) (map[string]protocol.McpServerConfig, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", what, err)
	}
	var file struct {
		McpServers *map[string]protocol.McpServerConfig `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		return nil, fmt.Errorf("%s %s: %w", what, path, err)
	}
	if file.McpServers == nil {
		return nil, fmt.Errorf(`%s %s has no "mcpServers" object`, what, path)
	}
	servers := *file.McpServers
	for name, s := range servers {
		if (s.Command == "") == (s.URL == "") {
			return nil, fmt.Errorf("%s %s: server %q needs either a command or a url", what, path, name)
		}
		if s.Type == "" {
			s.Type = "stdio"
			if s.URL != "" {
				s.Type = "http"
			}
			servers[name] = s
		}
	}
	return servers, nil
}

func saveProfile(ctx context.Context, cl *client.Client, p protocol.SessionProfile, done string) error {
	saved, err := cl.SaveProfile(ctx, p)
	if err != nil {
		return err
	}
	cmdutil.PrintOutput(saved, func() { fmt.Printf("%s %s (%s)\n", done, saved.Name, saved.ID) })
	return nil
}

func printProfile(p protocol.SessionProfile) {
	kind := "own"
	if p.Builtin {
		kind = "built-in"
	}
	fmt.Printf("%s (%s, %s)\n", p.Name, p.ID, kind)
	for _, row := range [][2]string{
		{"Description", p.Description}, {"Provider", p.Provider}, {"Model", p.Model}, {"Mode", p.Mode}, {"Thinking", p.ThinkingOption},
		{"Options", cmdutil.OptionsLabel(p.ProviderOptions)},
		{"MCP servers", strings.Join(slices.Sorted(maps.Keys(p.McpServers)), ", ")}, {"Skills", strings.Join(p.Skills, ", ")},
	} {
		if row[1] != "" {
			fmt.Printf("  %-12s %s\n", row[0]+":", row[1])
		}
	}
	if p.SystemPrompt != "" {
		fmt.Printf("\n%s\n", p.SystemPrompt)
	}
}
