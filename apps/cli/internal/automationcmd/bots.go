//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewBotCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "bot",
		Aliases: []string{"bots"},
		Short:   "Manage persistent Orca bots, memory, items, groups, access, connectors, and imports",
	}
	cmd.AddCommand(
		newBotLsCmd(),
		newBotTemplatesCmd(),
		newBotCreateCmd(),
		newBotPrimaryCmd(),
		newBotInspectCmd(),
		newBotSetCmd(), newBotPauseCmd(true),
		newBotPauseCmd(false),
		newBotDeleteCmd(),
		newBotChatCmd(),
		newBotWorkerCmd(),
		newBotSoulCmd(),
		newBotMemoryCmd(),
		newBotLookAroundCmd(),
		newBotSuggestionCmd(),
		newBotItemCmd(),
		newBotGroupCmd(),
		newBotAccessCmd(),
		newBotConnectorCmd(),
		newBotImportCmd(),
	)
	return cmd
}

func newBotLsCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List all bots on this daemon",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListBots(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, b := range list {
						state := "active"
						if b.Paused {
							state = "paused"
						}
						if b.IsPrimary {
							state += " (primary)"
						}
						rows[i] = []string{
							b.ID,
							"@" + b.Handle,
							b.Name,
							cmdutil.OrDash(b.Provider),
							string(b.PermissionMode),
							state,
							strconv.Itoa(b.NeedsYouCount),
							strconv.Itoa(b.OpenItemsCount),
						}
					}
					cmdutil.PrintTable([]string{"BOT ID", "HANDLE", "NAME", "PROVIDER", "PERM", "STATE", "NEEDS YOU", "OPEN"}, rows)
				})
				return nil
			})
		},
	}
}

func newBotTemplatesCmd() *cobra.Command {
	var category string
	cmd := &cobra.Command{
		Use:   "templates",
		Short: "Browse the 24 built-in Orca bot templates",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListBotTemplates(ctx)
				if err != nil {
					return err
				}
				if cat := strings.ToLower(strings.TrimSpace(category)); cat != "" {
					filtered := make([]protocol.BotTemplate, 0, len(list))
					for _, t := range list {
						if strings.ToLower(t.Category) == cat {
							filtered = append(filtered, t)
						}
					}
					list = filtered
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, t := range list {
						rows[i] = []string{t.ID, t.Category, t.Name, t.Line}
					}
					cmdutil.PrintTable([]string{"TEMPLATE ID", "CATEGORY", "NAME", "SUMMARY"}, rows)
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&category, "category", "", "Filter by category: coding, releases, support, planning, ops")
	return cmd
}

func newBotCreateCmd() *cobra.Command {
	var handle, purpose, templateID, provider, model, perm, upkeep string
	var lookAroundHours int
	var noLookAround, isPrimary bool
	cmd := &cobra.Command{
		Use:   "create [name]",
		Short: "Create a new bot from scratch or a built-in template",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := protocol.BotCreateRequest{
				Handle:          strings.TrimSpace(handle),
				Purpose:         strings.TrimSpace(purpose),
				TemplateID:      strings.TrimSpace(templateID),
				Provider:        strings.ToLower(strings.TrimSpace(provider)),
				Model:           strings.TrimSpace(model),
				PermissionMode:  protocol.BotPermissionMode(strings.TrimSpace(perm)),
				LookAroundHours: lookAroundHours,
				MemoryUpkeep:    protocol.BotMemoryUpkeepFrequency(strings.TrimSpace(upkeep)),
				IsPrimary:       isPrimary,
			}
			if len(args) > 0 {
				req.Name = strings.TrimSpace(args[0])
			}
			if req.MemoryUpkeep != "" {
				if err := checkMemoryUpkeep(req.MemoryUpkeep); err != nil {
					return err
				}
			}
			if req.PermissionMode != "" {
				if err := checkBotPermission(req.PermissionMode); err != nil {
					return err
				}
			}
			if cmd.Flags().Changed("look-around-hours") && lookAroundHours <= 0 {
				return errLookAroundHours
			}
			if noLookAround {
				v := false
				req.LookAroundEnabled = &v
			}
			return cmdutil.WithClient(cmdutil.ProviderCheckTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cmdutil.CheckProviderAndModel(ctx, cl, req.Provider, req.Model, ""); err != nil {
					return err
				}
				b, err := cl.CreateBot(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(b, func() {
					role := ""
					if b.IsPrimary {
						role = ", primary=true"
					}
					fmt.Printf("Created bot %s (@%s, id=%s%s, dir=%s)\n", b.Name, b.Handle, b.ID, role, b.Dir)
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&handle, "handle", "", "Unique @handle (auto-derived from name if omitted)")
	cmd.Flags().StringVar(&purpose, "purpose", "", "Short purpose description")
	cmd.Flags().StringVar(&templateID, "template", "", "Built-in template ID (see `kaji bot templates`)")
	cmd.Flags().StringVar(&provider, "provider", "", "Agent provider (default: daemon default)")
	cmd.Flags().StringVar(&model, "model", "", "Model override")
	cmd.Flags().StringVar(&perm, "permission", "", "Permission mode: ask, accept_edits, auto, full")
	cmd.Flags().IntVar(&lookAroundHours, "look-around-hours", 0, "Read-only Look Around interval in hours")
	cmd.Flags().BoolVar(&noLookAround, "no-look-around", false, "Disable periodic Look Around")
	cmd.Flags().StringVar(&upkeep, "memory-upkeep", "", "Memory upkeep frequency: daily, weekly, off")
	cmd.Flags().BoolVar(&isPrimary, "primary", false, "Set this bot as the global primary (chief-of-staff) bot")
	return cmd
}

func newBotPrimaryCmd() *cobra.Command {
	var clear bool
	cmd := &cobra.Command{
		Use:   "primary [bot-id-or-handle]",
		Short: "Show, set, or clear the global primary (chief-of-staff) bot",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if clear {
					if _, err := cl.SetPrimaryBot(ctx, ""); err != nil {
						return err
					}
					cmdutil.PrintOutput(map[string]any{"primaryBotId": ""}, func() {
						fmt.Println("Cleared primary bot")
					})
					return nil
				}
				if len(args) == 1 {
					b, err := cl.SetPrimaryBot(ctx, args[0])
					if err != nil {
						return err
					}
					cmdutil.PrintOutput(b, func() {
						fmt.Printf("Primary bot set to %s (@%s, id=%s)\n", b.Name, b.Handle, b.ID)
					})
					return nil
				}
				list, err := cl.ListBots(ctx)
				if err != nil {
					return err
				}
				for _, b := range list {
					if b.IsPrimary {
						cmdutil.PrintOutput(b, func() {
							fmt.Printf("Primary bot: %s (@%s, id=%s)\n", b.Name, b.Handle, b.ID)
						})
						return nil
					}
				}
				cmdutil.PrintOutput(map[string]any{"primaryBotId": ""}, func() {
					fmt.Println("No primary bot configured")
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&clear, "clear", false, "Clear the current primary bot")
	return cmd
}

func newBotInspectCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <bot-id-or-handle>",
		Short: "Inspect a bot's configuration, counts, and folder path",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				b, err := cl.GetBot(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(b, func() {
					fmt.Printf("ID:          %s\n", b.ID)
					fmt.Printf("Handle:      @%s\n", b.Handle)
					fmt.Printf("Name:        %s\n", b.Name)
					fmt.Printf("Primary:     %v\n", b.IsPrimary)
					fmt.Printf("Purpose:     %s\n", cmdutil.OrDash(b.Purpose))
					fmt.Printf("Provider:    %s (%s)\n", cmdutil.OrDash(b.Provider), cmdutil.OrDash(b.Model))
					fmt.Printf("Permission:  %s\n", b.PermissionMode)
					fmt.Printf("Paused:      %v\n", b.Paused)
					fmt.Printf("Look Around: enabled=%v every %dh\n", b.LookAroundEnabled, b.LookAroundHours)
					fmt.Printf("Upkeep:      %s\n", b.MemoryUpkeep)
					fmt.Printf("Dir:         %s\n", b.Dir)
					fmt.Printf("Items:       needs_you=%d open=%d open_suggestions=%d\n", b.NeedsYouCount, b.OpenItemsCount, b.OpenSuggestions)
				})
				return nil
			})
		},
	}
}

func newBotSetCmd() *cobra.Command {
	var name, purpose, provider, model, permission, upkeep string
	var lookAroundHours int
	var noLookAround bool
	cmd := &cobra.Command{
		Use:   "set <bot-id-or-handle>",
		Short: "Change a bot's name, purpose, model, permission mode, Look Around or memory upkeep",
		Long:  "Change only the settings passed as flags. Another provider also clears the model, unless --model is given too. The head of a Studio department works with the provider and model of its bot.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("look-around-hours") && lookAroundHours <= 0 {
				return errLookAroundHours
			}
			provider, model = strings.ToLower(strings.TrimSpace(provider)), strings.TrimSpace(model)
			for flag, value := range map[string]string{"name": strings.TrimSpace(name), "provider": provider} {
				if cmd.Flags().Changed(flag) && value == "" {
					return fmt.Errorf("--%s must not be empty", flag)
				}
			}
			mode := protocol.BotPermissionMode(strings.TrimSpace(permission))
			if cmd.Flags().Changed("permission") {
				if err := checkBotPermission(mode); err != nil {
					return err
				}
			}
			frequency := protocol.BotMemoryUpkeepFrequency(strings.TrimSpace(upkeep))
			if cmd.Flags().Changed("memory-upkeep") {
				if err := checkMemoryUpkeep(frequency); err != nil {
					return err
				}
			}
			req := protocol.BotUpdateRequest{BotID: args[0]}
			edited := false
			for flag, set := range map[string]func(){
				"name":       func() { req.Name = &name },
				"purpose":    func() { req.Purpose = &purpose },
				"provider":   func() { req.Provider = &provider },
				"model":      func() { req.Model = &model },
				"permission": func() { req.PermissionMode = &mode },
				"look-around-hours": func() {
					enabled := true
					req.LookAroundEnabled, req.LookAroundHours = &enabled, &lookAroundHours
				},
				"no-look-around": func() {
					enabled := !noLookAround
					req.LookAroundEnabled = &enabled
				},
				"memory-upkeep": func() { req.MemoryUpkeep = &frequency },
			} {
				if cmd.Flags().Changed(flag) {
					set()
					edited = true
				}
			}
			if !edited {
				return errors.New("nothing to change; pass at least one setting flag")
			}
			return cmdutil.WithClient(cmdutil.ProviderCheckTimeout, func(ctx context.Context, cl *client.Client) error {
				if provider != "" || model != "" {
					b, err := cl.GetBot(ctx, req.BotID)
					if err != nil {
						return err
					}
					if err := cmdutil.CheckProviderAndModel(ctx, cl, cmdutil.FirstNonEmpty(provider, b.Provider), model, b.Dir); err != nil {
						return err
					}
				}
				b, err := cl.UpdateBot(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(b, func() {
					lookAround := "off"
					if b.LookAroundEnabled {
						lookAround = fmt.Sprintf("every %dh", b.LookAroundHours)
					}
					fmt.Printf("%s  @%s  %s  %s/%s  %s  look around: %s  memory upkeep: %s\n", b.ID, b.Handle, b.Name, cmdutil.OrDash(b.Provider), cmdutil.OrDash(b.Model), b.PermissionMode, lookAround, b.MemoryUpkeep)
				})
				return nil
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&name, "name", "", "Name")
	f.StringVar(&purpose, "purpose", "", "Short purpose description")
	f.StringVar(&provider, "provider", "", "Agent provider")
	f.StringVar(&model, "model", "", "Model")
	f.StringVar(&permission, "permission", "", "Permission mode: ask, accept_edits, auto, full")
	f.IntVar(&lookAroundHours, "look-around-hours", 0, "Look around every so many hours, turning Look Around on")
	f.BoolVar(&noLookAround, "no-look-around", false, "Turn the periodic Look Around off")
	f.StringVar(&upkeep, "memory-upkeep", "", "Memory upkeep frequency: daily, weekly, off")
	cmd.MarkFlagsMutuallyExclusive("look-around-hours", "no-look-around")
	return cmd
}

var errLookAroundHours = errors.New("--look-around-hours must be at least 1; use --no-look-around to turn it off")

// checkBotPermission refuses a permission mode the daemon would store and treat as ask.
func checkBotPermission(m protocol.BotPermissionMode) error {
	switch m {
	case protocol.BotPermAsk, protocol.BotPermAcceptEdits, protocol.BotPermAuto, protocol.BotPermFull:
		return nil
	}
	return fmt.Errorf("--permission must be ask, accept_edits, auto or full, not %q", m)
}

// checkMemoryUpkeep refuses a frequency the daemon would store and never act on.
func checkMemoryUpkeep(f protocol.BotMemoryUpkeepFrequency) error {
	switch f {
	case protocol.BotMemoryUpkeepDaily, protocol.BotMemoryUpkeepWeekly, protocol.BotMemoryUpkeepOff:
		return nil
	}
	return fmt.Errorf("--memory-upkeep must be daily, weekly or off, not %q", f)
}

func newBotPauseCmd(pause bool) *cobra.Command {
	use, short := "pause <bot-id-or-handle>", "Pause a bot (stops proactive runs)"
	if !pause {
		use, short = "resume <bot-id-or-handle>", "Resume a paused bot"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				b, err := cl.UpdateBot(ctx, protocol.BotUpdateRequest{BotID: args[0], Paused: &pause})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(b, func() {
					if pause {
						fmt.Printf("Paused @%s (%s)\n", b.Handle, b.ID)
					} else {
						fmt.Printf("Resumed @%s (%s)\n", b.Handle, b.ID)
					}
				})
				return nil
			})
		},
	}
}

func newBotDeleteCmd() *cobra.Command {
	var removeFiles bool
	cmd := &cobra.Command{
		Use:     "delete <bot-id-or-handle>",
		Aliases: []string{"rm"},
		Short:   "Delete a bot (keeps folder files unless --remove-files is set)",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.DeleteBot(ctx, args[0], removeFiles); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"deleted": args[0], "removeFiles": removeFiles}, func() {
					fmt.Printf("Deleted bot %s\n", args[0])
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&removeFiles, "remove-files", false, "Also delete the bot's folder on disk")
	return cmd
}

func newBotChatCmd() *cobra.Command {
	var newChat bool
	var itemID, askedBy string
	cmd := &cobra.Command{
		Use:   "chat <bot-id-or-handle> <prompt...>",
		Short: "Send a prompt to a bot's home session",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			prompt := strings.Join(args[1:], " ")
			return cmdutil.WithClient(60*time.Second, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.ChatBot(ctx, protocol.BotChatRequest{
					BotID:   args[0],
					Prompt:  prompt,
					NewChat: newChat,
					ItemID:  strings.TrimSpace(itemID),
					AskedBy: strings.TrimSpace(askedBy),
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					fmt.Printf("Sent to @%s -> session %s (status=%s)\n", res.Bot.Handle, res.Session.ID, res.Session.Status)
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&newChat, "new", false, "Start a fresh session instead of continuing the bot's home session")
	cmd.Flags().StringVar(&itemID, "item", "", "Attach chat turn to an existing bot work item ID")
	cmd.Flags().StringVar(&askedBy, "asked-by", "", "Optional attribution name (recorded as 'asked by <name> via <bot>')")
	return cmd
}

func newBotWorkerCmd() *cobra.Command {
	var projectID, cwd, title, branch, prompt, itemID, provider, model string
	cmd := &cobra.Command{
		Use:   "worker <bot-id-or-handle>",
		Short: "Spawn an isolated git worktree worker session linked back to the bot",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(prompt) == "" {
				return errors.New("--prompt is required")
			}
			dir := strings.TrimSpace(cwd)
			if dir != "" {
				var err error
				if dir, err = cmdutil.WorkingDir(dir); err != nil {
					return err
				}
			}
			return cmdutil.WithClient(cmdutil.WorktreeTimeout, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.SpawnBotWorker(ctx, protocol.BotWorkerSpawnRequest{
					BotID:     args[0],
					ProjectID: strings.TrimSpace(projectID),
					Cwd:       dir,
					Title:     strings.TrimSpace(title),
					Branch:    strings.TrimSpace(branch),
					Prompt:    prompt,
					ItemID:    strings.TrimSpace(itemID),
					Provider:  strings.TrimSpace(provider),
					Model:     strings.TrimSpace(model),
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					fmt.Printf("Spawned worker session %s in workspace %s (%s)\n", res.Session.ID, res.Workspace.ID, res.Workspace.Cwd)
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&projectID, "project", "", "Project ID")
	cmd.Flags().StringVar(&cwd, "cwd", "", "Repository path when --project is omitted")
	cmd.Flags().StringVar(&title, "title", "", "Worker task title")
	cmd.Flags().StringVar(&branch, "branch", "", "Optional git branch name")
	cmd.Flags().StringVar(&prompt, "prompt", "", "Worker instructions")
	cmd.Flags().StringVar(&itemID, "item", "", "Link worker to an existing bot item ID")
	cmd.Flags().StringVar(&provider, "provider", "", "Override provider")
	cmd.Flags().StringVar(&model, "model", "", "Override model")
	return cmd
}

func newBotSoulCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "soul", Short: "Inspect or edit a bot's SOUL.md"}

	showCmd := &cobra.Command{
		Use:   "show <bot-id-or-handle>",
		Short: "Print a bot's SOUL.md",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.GetBotMemory(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(snap, func() { fmt.Println(snap.Soul) })
				return nil
			})
		},
	}

	var filePath string
	setCmd := &cobra.Command{
		Use:   "set <bot-id-or-handle> [text...]",
		Short: "Replace a bot's SOUL.md from arguments or --file",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			content, err := readInlineOrFile(filePath, args[1:])
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.SetBotSoul(ctx, args[0], content)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(snap, func() { fmt.Printf("Updated SOUL.md for %s (%d bytes)\n", snap.BotID, len(snap.Soul)) })
				return nil
			})
		},
	}
	setCmd.Flags().StringVarP(&filePath, "file", "f", "", "Read Markdown content from file")

	cmd.AddCommand(showCmd, setCmd)
	return cmd
}

func newBotMemoryCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "memory", Short: "Inspect, edit, tidy, or undo a bot's memory and skills"}

	showCmd := &cobra.Command{
		Use:   "show <bot-id-or-handle>",
		Short: "Show MEMORY.md, topics, and skills",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.GetBotMemory(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(snap, func() {
					fmt.Println(snap.Memory)
					if len(snap.Topics) > 0 {
						fmt.Printf("\nTopics (%d):\n", len(snap.Topics))
						for _, t := range snap.Topics {
							fmt.Printf("  - memory/%s.md\n", t.Slug)
						}
					}
					if len(snap.Skills) > 0 {
						fmt.Printf("\nSkills (%d):\n", len(snap.Skills))
						for _, s := range snap.Skills {
							fmt.Printf("  - skills/%s/SKILL.md\n", s.Slug)
						}
					}
					if snap.CanUndoMemory {
						fmt.Println("\nUndo available (`kaji bot memory undo <bot>`)")
					}
				})
				return nil
			})
		},
	}

	var memFile string
	setCmd := &cobra.Command{
		Use:   "set <bot-id-or-handle> [text...]",
		Short: "Replace MEMORY.md (keeps backup for undo)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			content, err := readInlineOrFile(memFile, args[1:])
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.SetBotMemory(ctx, args[0], content)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(snap, func() { fmt.Printf("Updated MEMORY.md for %s\n", snap.BotID) })
				return nil
			})
		},
	}
	setCmd.Flags().StringVarP(&memFile, "file", "f", "", "Read Markdown content from file")

	var topicFile string
	topicCmd := &cobra.Command{
		Use:   "topic <bot-id-or-handle> <slug> [text...]",
		Short: "Set or delete (with empty text) a memory/<slug>.md file",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			content, err := readInlineOrFileOptional(topicFile, args[2:])
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.SetBotMemoryTopic(ctx, args[0], args[1], content)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(snap, func() { fmt.Printf("Saved memory topic %q for %s\n", args[1], snap.BotID) })
				return nil
			})
		},
	}
	topicCmd.Flags().StringVarP(&topicFile, "file", "f", "", "Read topic Markdown from file")

	var skillFile string
	skillCmd := &cobra.Command{
		Use:   "skill <bot-id-or-handle> <slug> [text...]",
		Short: "Set or delete (with empty text) a skills/<slug>/SKILL.md ability",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			content, err := readInlineOrFileOptional(skillFile, args[2:])
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.SetBotSkill(ctx, args[0], args[1], content)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(snap, func() { fmt.Printf("Saved skill %q for %s\n", args[1], snap.BotID) })
				return nil
			})
		},
	}
	skillCmd.Flags().StringVarP(&skillFile, "file", "f", "", "Read SKILL.md from file")

	upkeepCmd := &cobra.Command{
		Use:   "upkeep <bot-id-or-handle>",
		Short: "Run a no-tools memory tidy-up pass",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(60*time.Second, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.RunBotMemoryUpkeep(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					fmt.Printf("Memory upkeep (changed=%v): %s\n", res.Changed, res.Summary)
				})
				return nil
			})
		},
	}

	undoCmd := &cobra.Command{
		Use:   "undo <bot-id-or-handle>",
		Short: "Undo the most recent MEMORY.md change",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.UndoBotMemory(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(snap, func() { fmt.Printf("Restored previous MEMORY.md for %s\n", snap.BotID) })
				return nil
			})
		},
	}

	cmd.AddCommand(showCmd, setCmd, topicCmd, skillCmd, upkeepCmd, undoCmd)
	return cmd
}

func newBotLookAroundCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "look-around <bot-id-or-handle>",
		Short: "Run a read-only Look Around scan to surface next-step suggestions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(60*time.Second, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.RunBotLookAround(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					fmt.Println(res.Summary)
					for _, s := range res.Suggestions {
						fmt.Printf("  - [%s] %s: %s\n", s.ID, s.Title, s.Reason)
					}
				})
				return nil
			})
		},
	}
}

func newBotSuggestionCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "suggestion", Aliases: []string{"suggestions"}, Short: "Manage Look Around suggestions"}

	var includeResolved bool
	lsCmd := &cobra.Command{
		Use:     "ls <bot-id-or-handle>",
		Aliases: []string{"list"},
		Short:   "List Look Around suggestions for a bot",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListBotSuggestions(ctx, args[0], includeResolved)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, s := range list {
						rows[i] = []string{s.ID, string(s.Status), s.Title, s.Reason}
					}
					cmdutil.PrintTable([]string{"SUGGESTION ID", "STATUS", "TITLE", "REASON"}, rows)
				})
				return nil
			})
		},
	}
	lsCmd.Flags().BoolVar(&includeResolved, "all", false, "Include accepted and dismissed suggestions")

	acceptCmd := &cobra.Command{
		Use:   "accept <suggestion-id>",
		Short: "Accept a suggestion, creating an active work item and waking the bot",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(60*time.Second, func(ctx context.Context, cl *client.Client) error {
				item, err := cl.AcceptBotSuggestion(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(item, func() { fmt.Printf("Accepted suggestion -> item #%d (%s)\n", item.Number, item.ID) })
				return nil
			})
		},
	}

	dismissCmd := &cobra.Command{
		Use:   "dismiss <suggestion-id>",
		Short: "Dismiss a Look Around suggestion",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				sug, err := cl.DismissBotSuggestion(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(sug, func() { fmt.Printf("Dismissed suggestion %s\n", sug.ID) })
				return nil
			})
		},
	}

	cmd.AddCommand(lsCmd, acceptCmd, dismissCmd)
	return cmd
}

func newBotItemCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "item", Aliases: []string{"items"}, Short: "Manage tracked bot work items (Needs You, In Progress, Waiting, Planned, Closed)"}

	var botID, groupID, status string
	var includeClosed bool
	lsCmd := &cobra.Command{
		Use:     "ls [bot-id-or-handle]",
		Aliases: []string{"list"},
		Short:   "List work items",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			targetBot := strings.TrimSpace(botID)
			if len(args) == 1 {
				targetBot = args[0]
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{
					BotID:         targetBot,
					GroupID:       strings.TrimSpace(groupID),
					Status:        protocol.BotItemStatus(strings.TrimSpace(status)),
					IncludeClosed: includeClosed,
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, it := range list {
						assignee := it.AssigneeType
						if it.AssigneeID != "" {
							assignee += ":" + it.AssigneeID
						}
						rows[i] = []string{it.ID, "#" + strconv.Itoa(it.Number), string(it.Status), assignee, it.Title}
					}
					cmdutil.PrintTable([]string{"ITEM ID", "NUM", "STATUS", "ASSIGNEE", "TITLE"}, rows)
				})
				return nil
			})
		},
	}
	lsCmd.Flags().StringVar(&botID, "bot", "", "Filter by bot ID or handle")
	lsCmd.Flags().StringVar(&groupID, "group", "", "Filter by bot group ID")
	lsCmd.Flags().StringVar(&status, "status", "", "Filter by status: needs_you, in_progress, waiting, planned, closed")
	lsCmd.Flags().BoolVar(&includeClosed, "all", false, "Include closed items")

	var createSummary, createStatus, createWait string
	var suggestedReplies []string
	createCmd := &cobra.Command{
		Use:   "create <bot-id-or-handle> <title...>",
		Short: "Create a work item on a bot",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				item, err := cl.UpsertBotItem(ctx, protocol.BotItem{
					BotID:            args[0],
					Title:            strings.Join(args[1:], " "),
					Summary:          strings.TrimSpace(createSummary),
					Status:           protocol.BotItemStatus(strings.TrimSpace(createStatus)),
					WaitReason:       strings.TrimSpace(createWait),
					SuggestedReplies: suggestedReplies,
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(item, func() { fmt.Printf("Created item #%d (%s) [%s]\n", item.Number, item.ID, item.Status) })
				return nil
			})
		},
	}
	createCmd.Flags().StringVar(&createSummary, "summary", "", "Item summary")
	createCmd.Flags().StringVar(&createStatus, "status", "planned", "Status: needs_you, in_progress, waiting, planned")
	createCmd.Flags().StringVar(&createWait, "wait-reason", "", "Wait reason")
	createCmd.Flags().StringSliceVar(&suggestedReplies, "reply-option", nil, "Suggested reply chip (repeatable)")

	var noWake bool
	replyCmd := &cobra.Command{
		Use:   "reply <item-id> <message...>",
		Short: "Reply to a Needs You item and wake the bot",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			wake := !noWake
			return cmdutil.WithClient(60*time.Second, func(ctx context.Context, cl *client.Client) error {
				item, err := cl.ReplyBotItem(ctx, protocol.BotItemReplyRequest{
					ItemID:  args[0],
					Reply:   strings.Join(args[1:], " "),
					WakeBot: &wake,
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(item, func() { fmt.Printf("Replied to #%d (%s) -> status=%s\n", item.Number, item.ID, item.Status) })
				return nil
			})
		},
	}
	replyCmd.Flags().BoolVar(&noWake, "no-wake", false, "Record the reply without waking the bot")

	var toBot, toOwnerNote string
	var toOwner bool
	reassignCmd := &cobra.Command{
		Use:   "reassign <item-id>",
		Short: "Reassign an item to the owner (--owner) or another bot (--bot <handle>)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := protocol.BotItemReassignRequest{ItemID: args[0], Note: strings.TrimSpace(toOwnerNote)}
			if toOwner {
				req.AssigneeType = "owner"
			} else if strings.TrimSpace(toBot) != "" {
				req.AssigneeType = "bot"
				req.AssigneeID = strings.TrimSpace(toBot)
			} else {
				return errors.New("pass either --owner or --bot <handle>")
			}
			return cmdutil.WithClient(60*time.Second, func(ctx context.Context, cl *client.Client) error {
				item, err := cl.ReassignBotItem(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(item, func() {
					fmt.Printf("Reassigned #%d (%s) -> %s %s\n", item.Number, item.ID, item.AssigneeType, item.AssigneeID)
				})
				return nil
			})
		},
	}
	reassignCmd.Flags().BoolVar(&toOwner, "owner", false, "Reassign to the owner (does not wake a bot)")
	reassignCmd.Flags().StringVar(&toBot, "bot", "", "Target bot ID or handle (wakes target bot with handoff)")
	reassignCmd.Flags().StringVar(&toOwnerNote, "note", "", "Optional handoff note")

	closeCmd := &cobra.Command{
		Use:   "close <item-id>",
		Short: "Mark a bot work item closed",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				items, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
				if err != nil {
					return err
				}
				for _, it := range items {
					if it.ID == args[0] {
						it.Status = protocol.BotItemClosed
						saved, err := cl.UpsertBotItem(ctx, it)
						if err != nil {
							return err
						}
						cmdutil.PrintOutput(saved, func() { fmt.Printf("Closed item #%d (%s)\n", saved.Number, saved.ID) })
						return nil
					}
				}
				return fmt.Errorf("bot item %q not found", args[0])
			})
		},
	}

	deleteCmd := &cobra.Command{
		Use:     "delete <item-id>",
		Aliases: []string{"rm"},
		Short:   "Delete a bot work item",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.DeleteBotItem(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"deleted": args[0]}, func() { fmt.Printf("Deleted item %s\n", args[0]) })
				return nil
			})
		},
	}

	cmd.AddCommand(lsCmd, createCmd, replyCmd, reassignCmd, closeCmd, deleteCmd)
	return cmd
}

func newBotGroupCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "group", Aliases: []string{"groups"}, Short: "Manage multi-bot groups and @mention chat"}

	lsCmd := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List bot groups",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListBotGroups(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, g := range list {
						rows[i] = []string{g.ID, g.Name, strconv.Itoa(len(g.MemberBotIDs)), cmdutil.OrDash(g.Description)}
					}
					cmdutil.PrintTable([]string{"GROUP ID", "NAME", "MEMBERS", "DESCRIPTION"}, rows)
				})
				return nil
			})
		},
	}

	var desc, routing, lead string
	var maxHops int
	var members []string
	createCmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a bot group with member bots",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkGroupRouting(routing); err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				g, err := cl.UpsertBotGroup(ctx, protocol.BotGroup{
					Name:         args[0],
					Description:  strings.TrimSpace(desc),
					MemberBotIDs: members,
					RoutingMode:  protocol.BotGroupRoutingMode(strings.TrimSpace(routing)),
					LeadBotID:    strings.TrimSpace(lead),
					MaxAutoHops:  maxHops,
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(g, func() {
					fmt.Printf("Created bot group %q (%s) with %d members (routing=%s)\n", g.Name, g.ID, len(g.MemberBotIDs), g.EffectiveRoutingMode())
				})
				return nil
			})
		},
	}
	createCmd.Flags().StringVar(&desc, "description", "", "Group description")
	createCmd.Flags().StringSliceVar(&members, "member", nil, "Member bot ID or handle (repeatable)")
	createCmd.Flags().StringVar(&routing, "routing", "lead", "Plain-message routing mode: auto, lead, all, or mention_only")
	createCmd.Flags().StringVar(&lead, "lead", "", "Optional Lead/Coordinator bot ID or handle")
	createCmd.Flags().IntVar(&maxHops, "max-hops", 4, "Maximum autonomous bot-to-bot handoff depth (1-10)")

	deleteCmd := &cobra.Command{
		Use:     "delete <group-id>",
		Aliases: []string{"rm"},
		Short:   "Delete a bot group",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.DeleteBotGroup(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"deleted": args[0]}, func() { fmt.Printf("Deleted bot group %s\n", args[0]) })
				return nil
			})
		},
	}

	var limit int
	messagesCmd := &cobra.Command{
		Use:   "messages <group-id>",
		Short: "List recent messages in a bot group",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListBotGroupMessages(ctx, args[0], limit)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					for _, m := range list {
						fmt.Printf("[%s] %s: %s\n", m.CreatedAt.Local().Format(time.Kitchen), m.SenderName, m.Content)
					}
				})
				return nil
			})
		},
	}
	messagesCmd.Flags().IntVar(&limit, "limit", 50, "Maximum messages to show")

	var replyTo string
	sendCmd := &cobra.Command{
		Use:   "send <group-id> <message...>",
		Short: "Send a message to a bot group and wake targeted member bots",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(60*time.Second, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.SendBotGroupMessage(ctx, protocol.BotGroupSendRequest{
					GroupID:   args[0],
					Content:   strings.Join(args[1:], " "),
					ReplyToID: strings.TrimSpace(replyTo),
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					fmt.Printf("Sent message %s (woken=%s)\n", res.Message.ID, cmdutil.OrDash(strings.Join(res.WokenBots, ", ")))
				})
				return nil
			})
		},
	}
	sendCmd.Flags().StringVar(&replyTo, "reply-to", "", "Optional group message ID to reply to")

	stopCmd := &cobra.Command{
		Use:   "stop <group-id>",
		Short: "Stop all running bot turns and pending handoffs in a group",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				stopped, err := cl.StopBotGroup(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"stopped": stopped}, func() { fmt.Printf("Stopped %d active bot turn(s)\n", stopped) })
				return nil
			})
		},
	}

	clearCmd := &cobra.Command{
		Use:   "clear <group-id>",
		Short: "Clear group transcript and reset member group sessions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				g, err := cl.ClearBotGroupMessages(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(g, func() { fmt.Printf("Cleared bot group %q (%s)\n", g.Name, g.ID) })
				return nil
			})
		},
	}

	continueCmd := &cobra.Command{
		Use:   "continue <group-id> <bot-id-or-handle> [prompt...]",
		Short: "Continue a group discussion privately 1-on-1 with one member bot",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			prompt := ""
			if len(args) > 2 {
				prompt = strings.Join(args[2:], " ")
			}
			return cmdutil.WithClient(60*time.Second, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.ContinueBotGroupWithBot(ctx, protocol.BotGroupContinueRequest{
					GroupID: args[0],
					BotID:   args[1],
					Prompt:  prompt,
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() { fmt.Printf("Continued with @%s -> session %s\n", res.Bot.Handle, res.Session.ID) })
				return nil
			})
		},
	}

	var memSet, memAppend string
	memoryCmd := &cobra.Command{
		Use:   "memory <group-id>",
		Short: "Inspect or update shared group memory (SHARED_MEMORY.md) and files",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if strings.TrimSpace(memSet) != "" || strings.TrimSpace(memAppend) != "" {
					mode := "replace"
					body := memSet
					if strings.TrimSpace(memAppend) != "" {
						mode = "append"
						body = memAppend
					}
					snap, err := cl.SetBotGroupMemory(ctx, protocol.BotGroupMemoryUpdateRequest{
						GroupID: args[0],
						Content: body,
						Mode:    mode,
					})
					if err != nil {
						return err
					}
					cmdutil.PrintOutput(snap, func() { fmt.Printf("Updated shared memory for group %s (%s)\n", snap.GroupID, snap.Dir) })
					return nil
				}
				snap, err := cl.GetBotGroupMemory(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(snap, func() {
					fmt.Printf("Dir: %s\n", snap.Dir)
					if strings.TrimSpace(snap.SharedMemory) != "" {
						fmt.Printf("\n%s\n", strings.TrimSpace(snap.SharedMemory))
					}
					if len(snap.Files) > 0 {
						fmt.Printf("\nShared files (%d):\n", len(snap.Files))
						for _, f := range snap.Files {
							fmt.Printf("  - %s (%d bytes)\n", f.Name, f.SizeBytes)
						}
					}
				})
				return nil
			})
		},
	}
	memoryCmd.Flags().StringVar(&memSet, "set", "", "Replace SHARED_MEMORY.md with the given text")
	memoryCmd.Flags().StringVar(&memAppend, "append", "", "Append a shared note to SHARED_MEMORY.md")

	cmd.AddCommand(lsCmd, createCmd, newBotGroupSetCmd(), deleteCmd, messagesCmd, sendCmd, stopCmd, clearCmd, continueCmd, memoryCmd, newBotGroupFileCmd())
	return cmd
}

func newBotAccessCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "access", Short: "Manage Who Can Ask access rules on a bot"}

	lsCmd := &cobra.Command{
		Use:     "ls <bot-id-or-handle>",
		Aliases: []string{"list"},
		Short:   "List allowed external requesters for a bot",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListBotAccessRules(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, r := range list {
						rows[i] = []string{r.ID, string(r.Source), r.Principal, cmdutil.OrDash(r.DisplayName)}
					}
					cmdutil.PrintTable([]string{"RULE ID", "SOURCE", "PRINCIPAL", "NAME"}, rows)
				})
				return nil
			})
		},
	}

	var source, displayName string
	addCmd := &cobra.Command{
		Use:   "add <bot-id-or-handle> <principal>",
		Short: "Allow an external requester to ask a bot",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				rule, err := cl.AddBotAccessRule(ctx, protocol.BotAccessRule{
					BotID:       args[0],
					Source:      protocol.BotConnectorKind(strings.TrimSpace(source)),
					Principal:   args[1],
					DisplayName: strings.TrimSpace(displayName),
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(rule, func() { fmt.Printf("Added access rule %s (%s:%s)\n", rule.ID, rule.Source, rule.Principal) })
				return nil
			})
		},
	}
	addCmd.Flags().StringVar(&source, "source", "slack", "Connector source: slack, github, linear, google, webhook, mcp, telegram, discord (for the last two a user ID or @name)")
	addCmd.Flags().StringVar(&displayName, "name", "", "Display name for attribution")

	removeCmd := &cobra.Command{
		Use:     "remove <rule-id>",
		Aliases: []string{"rm"},
		Short:   "Remove a Who Can Ask rule",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.RemoveBotAccessRule(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"removed": args[0]}, func() { fmt.Printf("Removed access rule %s\n", args[0]) })
				return nil
			})
		},
	}

	ownerOnlyCmd := &cobra.Command{
		Use:   "owner-only <bot-id-or-handle>",
		Short: "Remove all external access rules ('Keep only me')",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.KeepBotOwnerOnly(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"botId": args[0], "ownerOnly": true}, func() { fmt.Printf("Restricted %s to owner only\n", args[0]) })
				return nil
			})
		},
	}

	cmd.AddCommand(lsCmd, addCmd, removeCmd, ownerOnlyCmd)
	return cmd
}

// readBotToken reads a token from a file or standard input. It is no argument, which other programs could read.
func readBotToken(file string) (string, error) {
	in := io.Reader(os.Stdin)
	if file != "-" {
		f, err := os.Open(file)
		if err != nil {
			return "", err
		}
		defer f.Close()
		in = f
	}
	b, err := io.ReadAll(io.LimitReader(in, 4096))
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(b))
	if token == "" {
		return "", errors.New("the token is empty")
	}
	return token, nil
}

func newBotConnectorCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "connector", Aliases: []string{"connectors"}, Short: "Manage external connectors and signed webhooks on a bot"}

	lsCmd := &cobra.Command{
		Use:     "ls <bot-id-or-handle>",
		Aliases: []string{"list"},
		Short:   "List connectors for a bot",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListBotConnectors(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, c := range list {
						state := "off"
						switch {
						case c.Enabled && c.Problem == protocol.BotConnectorProblemToken && c.Kind.NeedsApp():
							state = "app refused"
						case c.Enabled && c.Problem == protocol.BotConnectorProblemToken:
							state = "token refused"
						case c.Enabled && c.Problem == protocol.BotConnectorProblemTaken:
							state = "used elsewhere"
						case c.Enabled:
							state = "on"
						}
						rows[i] = []string{c.ID, string(c.Kind), state, cmdutil.OrDash(c.ChannelOrRepo), cmdutil.OrDash(c.HowToAsk), cmdutil.OrDash(c.WebhookURL)}
					}
					cmdutil.PrintTable([]string{"CONNECTOR ID", "KIND", "STATE", "TARGET", "HOW TO ASK", "WEBHOOK URL"}, rows)
					for _, c := range list {
						if c.OpenURL != "" {
							fmt.Printf("%s: open it at %s\n", c.ID, c.OpenURL)
						}
						for _, who := range c.Refused {
							fmt.Printf("%s was not answered. Let them ask with: kaji bots access add %s %s --source %s\n", who.Name, args[0], who.ID, c.Kind)
						}
					}
				})
				return nil
			})
		},
	}

	var account, target, appID, tokenFile string
	var disabled bool
	addCmd := &cobra.Command{
		Use:   "add <bot-id-or-handle> <kind>",
		Short: "Add a connector (slack, github, linear, google, webhook, mcp, telegram, discord, feishu, lark, dingtalk)",
		Long:  "Add a connector (slack, github, linear, google, webhook, mcp, telegram, discord, feishu, lark, dingtalk).\n\nA telegram, discord, feishu, lark or dingtalk connector makes the bot answer in that service. Make a bot with @BotFather in Telegram or in the Discord Developer Portal, and give its token with --token-file. For Feishu, Lark and DingTalk make an app in the developer console, and give its App ID or Client ID with --app-id and its secret with --token-file. A Feishu or Lark app needs the bot, the permissions im:message.p2p_msg:readonly, im:message.group_at_msg:readonly and im:message:send_as_bot, the event im.message.receive_v1 over a persistent connection, and a published version. A DingTalk app needs a robot in Stream mode. This computer fetches the messages, so it needs no public address. Only the people you allow get an answer: kaji bots access add <bot> <user ID or @name> --source telegram. kaji bots connector list shows the page that opens the bot or adds it to a Discord server.",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			kind := protocol.BotConnectorKind(strings.ToLower(strings.TrimSpace(args[1])))
			token := ""
			switch {
			case kind.NeedsApp() && (tokenFile == "" || strings.TrimSpace(appID) == ""):
				return fmt.Errorf("a %s connector needs an app: pass --app-id, and its secret with --token-file, - for standard input", kind)
			case kind.ChatService() && tokenFile == "":
				return fmt.Errorf("a %s connector needs the token of a bot: pass --token-file, - for standard input", kind)
			case tokenFile != "":
				b, err := readBotToken(tokenFile)
				if err != nil {
					return err
				}
				token = b
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if f := cl.ServerInfo().Features; kind.ChatService() && !f.ChatBots || kind.NeedsApp() && !f.ChatApps {
					return fmt.Errorf("the daemon is too old for %s connectors: update Kaji there first", kind)
				}
				c, err := cl.UpsertBotConnector(ctx, protocol.BotConnector{
					BotID:         args[0],
					Kind:          kind,
					AppID:         strings.TrimSpace(appID),
					SigningSecret: token,
					Enabled:       !disabled,
					AccountLabel:  strings.TrimSpace(account),
					ChannelOrRepo: strings.TrimSpace(target),
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(c, func() {
					fmt.Printf("Added %s connector %s (how to ask: %s)\n", c.Kind, c.ID, cmdutil.OrDash(c.HowToAsk))
					if c.WebhookURL != "" {
						fmt.Printf("Webhook URL: %s (key hint: %s)\n", c.WebhookURL, c.WebhookKeyHint)
					}
				})
				return nil
			})
		},
	}
	addCmd.Flags().StringVar(&account, "account", "", "Account or workspace label")
	addCmd.Flags().StringVar(&target, "target", "", "Channel, repo, or team name; for a chat service the ID of the only chat to answer in")
	addCmd.Flags().StringVar(&appID, "app-id", "", "App ID or Client ID of the app (feishu, lark, dingtalk)")
	addCmd.Flags().StringVar(&tokenFile, "token-file", "", "File with the bot's token or the app's secret, - for standard input (telegram, discord, feishu, lark, dingtalk)")
	addCmd.Flags().BoolVar(&disabled, "disabled", false, "Create connector in paused state")

	var enableFlag bool
	toggleCmd := &cobra.Command{
		Use:   "toggle <bot-id-or-handle> <connector-id>",
		Short: "Enable or disable an existing connector",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListBotConnectors(ctx, args[0])
				if err != nil {
					return err
				}
				for _, c := range list {
					if c.ID == args[1] {
						c.Enabled = enableFlag
						saved, err := cl.UpsertBotConnector(ctx, c)
						if err != nil {
							return err
						}
						cmdutil.PrintOutput(saved, func() { fmt.Printf("Connector %s enabled=%v\n", saved.ID, saved.Enabled) })
						return nil
					}
				}
				return fmt.Errorf("connector %q not found", args[1])
			})
		},
	}
	toggleCmd.Flags().BoolVar(&enableFlag, "enable", true, "Set enabled state (true/false)")

	rotateCmd := &cobra.Command{
		Use:   "rotate-key <connector-id>",
		Short: "Rotate a webhook connector's HMAC-SHA256 signing key (shown once)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.RotateBotConnectorKey(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					fmt.Printf("Rotated key for %s\n", res.Connector.ID)
					fmt.Printf("Webhook URL:    %s\n", res.Connector.WebhookURL)
					fmt.Printf("Webhook Secret: %s\n", res.WebhookSecret)
				})
				return nil
			})
		},
	}

	removeCmd := &cobra.Command{
		Use:     "remove <connector-id>",
		Aliases: []string{"rm"},
		Short:   "Remove a connector",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.DeleteBotConnector(ctx, args[0]); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"removed": args[0]}, func() { fmt.Printf("Removed connector %s\n", args[0]) })
				return nil
			})
		},
	}

	cmd.AddCommand(lsCmd, addCmd, toggleCmd, rotateCmd, removeCmd)
	return cmd
}

// importFolder is the bot folder to send to the daemon. An empty one stays empty: --reply alone describes a bot too.
func importFolder(arg string) (string, error) {
	if arg == "" {
		return "", nil
	}
	return cmdutil.WorkingDir(arg)
}

func newBotImportCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "import", Short: "Safely import a bot from another tool's folder (skips secrets, pauses schedules)"}

	var scanReply string
	scanCmd := &cobra.Command{
		Use:   "scan <folder>",
		Short: "Inspect a bot folder read-only and preview what comes over vs stays behind",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			folder, err := importFolder(args[0])
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				plan, err := cl.ScanBotImport(ctx, protocol.BotImportScanRequest{
					SourceDir:   folder,
					PastedReply: scanReply,
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(plan, func() {
					fmt.Printf("Suggested bot: %s (@%s)\n", plan.SuggestedName, plan.SuggestedHandle)
					fmt.Printf("Comes over (%d):\n", len(plan.ComesOver))
					for _, e := range plan.ComesOver {
						fmt.Printf("  + [%s] %s (%s)\n", e.Kind, e.Label, e.Source)
					}
					fmt.Printf("Stays behind (%d, skipped secrets=%d, redacted lines=%d):\n", len(plan.StaysBehind), plan.SkippedSecrets, plan.RedactedLines)
					for _, e := range plan.StaysBehind {
						fmt.Printf("  - %s: %s\n", e.Label, e.Detail)
					}
				})
				return nil
			})
		},
	}
	scanCmd.Flags().StringVar(&scanReply, "reply", "", "Optional pasted reply describing the bot")

	var applyName, applyHandle, applyProvider, applyModel, applyReply string
	var exclude []string
	applyCmd := &cobra.Command{
		Use:   "apply <folder>",
		Short: "Create a bot from a scanned folder (all imported schedules start paused)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			folder, err := importFolder(args[0])
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.ApplyBotImport(ctx, protocol.BotImportApplyRequest{
					SourceDir:   folder,
					PastedReply: applyReply,
					Name:        strings.TrimSpace(applyName),
					Handle:      strings.TrimSpace(applyHandle),
					Provider:    strings.TrimSpace(applyProvider),
					Model:       strings.TrimSpace(applyModel),
					Exclude:     exclude,
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					fmt.Printf("Imported bot %s (@%s, id=%s, pausedSchedules=%d)\n", res.Bot.Name, res.Bot.Handle, res.Bot.ID, res.PausedSchedules)
				})
				return nil
			})
		},
	}
	applyCmd.Flags().StringVar(&applyName, "name", "", "Override imported bot name")
	applyCmd.Flags().StringVar(&applyHandle, "handle", "", "Override imported bot @handle")
	applyCmd.Flags().StringVar(&applyProvider, "provider", "", "Agent provider")
	applyCmd.Flags().StringVar(&applyModel, "model", "", "Model override")
	applyCmd.Flags().StringVar(&applyReply, "reply", "", "Optional pasted reply describing the bot")
	applyCmd.Flags().StringSliceVar(&exclude, "exclude", nil, "File or entry label to exclude (repeatable)")

	cmd.AddCommand(scanCmd, applyCmd)
	return cmd
}

func readInlineOrFile(filePath string, inline []string) (string, error) {
	if strings.TrimSpace(filePath) != "" {
		raw, err := os.ReadFile(filePath)
		if err != nil {
			return "", err
		}
		return string(raw), nil
	}
	if len(inline) == 0 {
		return "", errors.New("provide text arguments or --file")
	}
	return strings.Join(inline, " "), nil
}

func readInlineOrFileOptional(filePath string, inline []string) (string, error) {
	if strings.TrimSpace(filePath) != "" {
		raw, err := os.ReadFile(filePath)
		if err != nil {
			return "", err
		}
		return string(raw), nil
	}
	return strings.Join(inline, " "), nil
}
