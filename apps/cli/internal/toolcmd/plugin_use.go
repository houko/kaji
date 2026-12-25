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
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/plugins"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// findPlugin returns an installed plugin. The daemon stores settings for any ID, so commands check the plugin exists first.
func findPlugin(ctx context.Context, cl *client.Client, id string) (protocol.PluginManifest, error) {
	list, err := cl.ListPlugins(ctx)
	if err != nil {
		return protocol.PluginManifest{}, err
	}
	for _, p := range list {
		if p.ID == id {
			return p, nil
		}
	}
	return protocol.PluginManifest{}, fmt.Errorf("plugin %q is not installed; see kaji plugin ls", id)
}

func newPluginShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <id>",
		Short: "Show a plugin's commands, panels, settings and hooks",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withPluginClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				p, err := findPlugin(ctx, cl, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(p, func() {
					printPluginTable([]protocol.PluginManifest{p})
					if p.Description != "" {
						fmt.Println(p.Description)
					}
					if p.Path != "" {
						fmt.Println("Path:", p.Path)
					}
					printPluginSection("Commands", len(p.Commands), func(i int) (string, string) {
						c := p.Commands[i]
						return strings.TrimSpace("/" + strings.TrimPrefix(c.Name, "/") + " " + c.ArgsHint), c.Description
					})
					printPluginSection("Panels", len(p.Panels), func(i int) (string, string) { return p.Panels[i].Method, p.Panels[i].Title })
					printPluginSection("Buttons", len(p.Buttons), func(i int) (string, string) {
						b := p.Buttons[i]
						return cmdutil.FirstNonEmpty(b.Method, "/"+strings.TrimPrefix(b.Command, "/")), b.Label
					})
					printPluginSection("Settings", len(p.Settings), func(i int) (string, string) {
						s := p.Settings[i]
						return s.Key, strings.TrimSpace(cmdutil.FirstNonEmpty(s.Type, "string") + "  " + cmdutil.FirstNonEmpty(s.Description, s.Label))
					})
					printPluginSection("Hooks", len(p.ActiveHooks), func(i int) (string, string) {
						return p.ActiveHooks[i].Name, "priority " + strconv.Itoa(p.ActiveHooks[i].Priority)
					})
				})
				return nil
			})
		},
	}
}

func printPluginSection(title string, n int, row func(i int) (name, note string)) {
	if n == 0 {
		return
	}
	fmt.Println(title + ":")
	for i := range n {
		name, note := row(i)
		fmt.Printf("  %-28s %s\n", name, note)
	}
}

func newPluginSettingsCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "settings", Short: "Read and change a plugin's settings"}
	var showSecrets bool
	show := &cobra.Command{
		Use:   "show <id>",
		Short: "Show a plugin's settings with the value each one has",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withPluginClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				p, err := findPlugin(ctx, cl, args[0])
				if err != nil {
					return err
				}
				values, err := cl.GetPluginSettings(ctx, p.ID)
				if err != nil {
					return err
				}
				printPluginSettings(p, values, showSecrets)
				return nil
			})
		},
	}
	show.Flags().BoolVar(&showSecrets, "show-secrets", false, "Print the values of secret settings")

	var unset []string
	var secretKey string
	set := &cobra.Command{
		Use:     "set <id> [key=value...]",
		Short:   "Change settings, leaving the others as they are",
		Long:    "Change settings, leaving the others as they are. --secret takes one value from standard input or a prompt that does not echo, so it stays out of the shell history.",
		Example: "  kaji plugin settings set my-plugin greeting=Hello retries=3\n  printf %s \"$TOKEN\" | kaji plugin settings set my-plugin --secret token",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && len(unset) == 0 && secretKey == "" {
				return errors.New("nothing to change; pass key=value, --secret or --unset")
			}
			return withPluginClient(10*time.Minute, func(ctx context.Context, cl *client.Client) error {
				p, err := findPlugin(ctx, cl, args[0])
				if err != nil {
					return err
				}
				changes := map[string]any{}
				for i, raw := range args[1:] {
					key, value, ok := strings.Cut(raw, "=")
					if !ok || key == "" {
						return fmt.Errorf("setting %d is not key=value", i+1)
					}
					if changes[key], err = pluginSettingValue(p, key, value); err != nil {
						return err
					}
				}
				for _, key := range unset {
					if _, err := pluginSettingField(p, key); err != nil {
						return err
					}
				}
				if secretKey != "" {
					if _, err := pluginSettingField(p, secretKey); err != nil {
						return err
					}
					value, err := ReadSecretValue(os.Stdin, os.Stderr, secretKey)
					if err != nil {
						return err
					}
					if value == "" {
						return fmt.Errorf("no value was given for %s; use --unset %s to clear it", secretKey, secretKey)
					}
					if changes[secretKey], err = pluginSettingValue(p, secretKey, value); err != nil {
						return err
					}
				}
				values, err := cl.GetPluginSettings(ctx, p.ID)
				if err != nil {
					return err
				}
				if values == nil {
					values = map[string]any{}
				}
				for _, key := range unset {
					delete(values, key)
				}
				maps.Copy(values, changes)
				if err := cl.SavePluginSettings(ctx, p.ID, values); err != nil {
					return err
				}
				printPluginSettings(p, values, false, secretKey)
				return nil
			})
		},
	}
	set.Flags().StringArrayVar(&unset, "unset", nil, "Go back to this setting's default (repeatable)")
	cmdutil.NamedVar(set.Flags(), &secretKey, "secret", "Read this setting's value from standard input or a prompt that does not echo")
	cmd.AddCommand(show, set)
	return cmd
}

// pluginSettingField is the declared setting, or an empty field for a plugin that declares none, such as the built-in tunnels.
func pluginSettingField(p protocol.PluginManifest, key string) (protocol.PluginSettingField, error) {
	if len(p.Settings) == 0 {
		return protocol.PluginSettingField{Key: key}, nil
	}
	keys := make([]string, len(p.Settings))
	for i, f := range p.Settings {
		if f.Key == key {
			return f, nil
		}
		keys[i] = f.Key
	}
	// --unset and --secret take a key alone; what follows a = there may be the value.
	key, _, _ = strings.Cut(key, "=")
	return protocol.PluginSettingField{}, fmt.Errorf("plugin %s has no setting %q (it has %s)", p.ID, key, strings.Join(keys, ", "))
}

// pluginSettingValue converts a value to the type the setting is declared with, as the settings form saves it.
func pluginSettingValue(p protocol.PluginManifest, key, raw string) (any, error) {
	f, err := pluginSettingField(p, key)
	if err != nil {
		return nil, err
	}
	switch f.Type {
	case "boolean":
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("%s must be true or false", key)
		}
		return v, nil
	case "number":
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil, fmt.Errorf("%s must be a number", key)
		}
		return v, nil
	case "select":
		if len(f.Options) > 0 && !slices.Contains(f.Options, raw) {
			return nil, fmt.Errorf("%s must be one of %s", key, strings.Join(f.Options, ", "))
		}
	}
	return raw, nil
}

// printPluginSettings masks the settings declared as secret unless showSecrets is set, and always those named by hidden, which the plugin may not declare as such.
func printPluginSettings(p protocol.PluginManifest, values map[string]any, showSecrets bool, hidden ...string) {
	shown := maps.Clone(values)
	if shown == nil {
		shown = map[string]any{}
	}
	keys := []string{}
	for _, f := range p.Settings {
		keys = append(keys, f.Key)
		if f.Type == "secret" && !showSecrets {
			hidden = append(hidden, f.Key)
		}
	}
	for _, key := range hidden {
		if v, ok := shown[key]; ok && v != "" {
			shown[key] = "********"
		}
	}
	for _, key := range slices.Sorted(maps.Keys(shown)) {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	cmdutil.PrintOutput(map[string]any{"pluginId": p.ID, "values": shown}, func() {
		if len(keys) == 0 {
			fmt.Printf("%s has no settings\n", p.ID)
			return
		}
		rows := make([][]string, len(keys))
		for i, key := range keys {
			f, _ := pluginSettingField(p, key)
			value := "-"
			if v, ok := shown[key]; ok {
				value = fmt.Sprint(v)
			} else if f.Default != nil {
				value = fmt.Sprintf("%v (default)", f.Default)
			}
			rows[i] = []string{key, cmdutil.FirstNonEmpty(f.Type, "string"), value, cmdutil.OrDash(cmdutil.FirstNonEmpty(f.Label, f.Description))}
		}
		cmdutil.PrintTable([]string{"KEY", "TYPE", "VALUE", "LABEL"}, rows)
	})
}

func newPluginCallCmd() *cobra.Command {
	var paramsJSON string
	cmd := &cobra.Command{
		Use:   "call <id> <method> [key=value...]",
		Short: "Call a method of a plugin and print its answer as JSON",
		Long:  "Call a method of a plugin, such as the one behind a panel or button (see kaji plugin show), and print its answer as JSON.",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			params := map[string]any{}
			if paramsJSON != "" {
				if err := json.Unmarshal([]byte(paramsJSON), &params); err != nil || params == nil {
					return fmt.Errorf("--params must be a JSON object, not %s", cmdutil.OneLine(paramsJSON, 60))
				}
			}
			for i, raw := range args[2:] {
				key, value, ok := strings.Cut(raw, "=")
				if !ok || key == "" {
					return fmt.Errorf("parameter %d is not key=value", i+1)
				}
				params[key] = value
			}
			return withPluginClient(2*time.Minute, func(ctx context.Context, cl *client.Client) error {
				p, err := findPlugin(ctx, cl, args[0])
				if err != nil {
					return err
				}
				res, err := cl.InvokePlugin(ctx, p.ID, args[1], params)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					b, err := json.MarshalIndent(res, "", "  ")
					if err != nil {
						fmt.Println(res)
						return
					}
					fmt.Println(string(b))
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&paramsJSON, "params", "", "Parameters as a JSON object, for values that are not text")
	return cmd
}

// pluginCommandError explains a command the daemon does not find because the plugin that adds it is not enabled.
func pluginCommandError(ctx context.Context, cl *client.Client, command string, err error) error {
	list, listErr := cl.ListPlugins(ctx)
	if listErr != nil {
		return err
	}
	name := strings.TrimPrefix(command, "/")
	for _, p := range list {
		has := slices.ContainsFunc(p.Commands, func(c protocol.SlashCommand) bool { return strings.TrimPrefix(c.Name, "/") == name })
		if has && (!p.Enabled || p.Status == protocol.PluginStatusDisabled) {
			return fmt.Errorf("plugin %s, which adds /%s, is disabled; see kaji plugin enable and kaji plugin global", p.ID, name)
		}
	}
	return err
}

func newPluginRunCmd() *cobra.Command {
	var cwd string
	cmd := &cobra.Command{
		Use:   "run <command> [args...]",
		Short: "Run a slash command an enabled plugin adds and print its output",
		Long:  "Run a slash command an enabled plugin adds. It prints what the command wrote, or the prompt it would put in the chat; nothing is sent to a session. A script that is still running after " + plugins.ScriptTimeout.String() + " is stopped.",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := cmdutil.WorkingDir(cwd)
			if err != nil {
				return err
			}
			return withPluginClient(2*time.Minute, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.ExecutePluginCommand(ctx, protocol.PluginExecCommandRequest{Command: args[0], Args: strings.Join(args[1:], " "), Cwd: dir})
				if err != nil {
					return pluginCommandError(ctx, cl, args[0], err)
				}
				cmdutil.PrintOutput(res, func() {
					if res.Stderr != "" {
						fmt.Fprintln(os.Stderr, strings.TrimRight(res.Stderr, "\n"))
					}
					if out := cmdutil.FirstNonEmpty(res.Stdout, res.Prompt); out != "" {
						fmt.Println(strings.TrimRight(out, "\n"))
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&cwd, "cwd", "", "Directory the command works in (default: the current one)")
	return cmd
}
