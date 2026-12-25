//go:build !js

package toolcmd

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func NewTerminalCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "terminal", Short: "PTY terminal commands"}
	var lsWorkspace string
	lsCmd := &cobra.Command{
		Use:   "ls",
		Short: "List active terminals",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if lsWorkspace != "" {
				if _, err := cmdutil.FindWorkspace(ctx, cl, lsWorkspace); err != nil {
					return err
				}
			}
			list, err := cl.ListTerminals(ctx, lsWorkspace)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(list, func() {
				for _, t := range list {
					fmt.Printf("%-12s %-16s %-14s %-9s %s\n", t.ID, t.Title, terminalState(t), fmt.Sprintf("%dx%d", t.Cols, t.Rows), t.Cwd)
				}
			})
			return nil
		},
	}
	cmdutil.NamedVar(lsCmd.Flags(), &lsWorkspace, "workspace", "Only this workspace's terminals")
	cmd.AddCommand(lsCmd)
	addTerminalSubcommands(cmd)
	cmdutil.AddOnFlag(cmd)
	return cmd
}

// addTerminalSubcommands adds Paseo's terminal create, kill, capture and send-keys, and rename.
func addTerminalSubcommands(cmd *cobra.Command) {
	cmd.AddCommand(newTerminalCreateCmd(), newTerminalKillCmd(), newTerminalCaptureCmd(), newTerminalSendKeysCmd(), newTerminalRenameCmd(), newTerminalResizeCmd())
}

// withTerminalClient dials the daemon for one terminal command.
func withTerminalClient(fn func(ctx context.Context, cl *client.Client) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
	if err != nil {
		return err
	}
	defer cl.Close()
	return fn(ctx, cl)
}

// resolveTerminalID finds the terminal an argument names: its ID, a unique ID prefix, or its title.
func resolveTerminalID(ctx context.Context, cl *client.Client, arg string) (string, error) {
	list, err := cl.ListTerminals(ctx, "")
	if err != nil {
		return "", err
	}
	var prefixed, titled []string
	for _, t := range list {
		if t.ID == arg {
			return t.ID, nil
		}
		if strings.HasPrefix(t.ID, arg) {
			prefixed = append(prefixed, t.ID)
		}
		if t.Title == arg {
			titled = append(titled, t.ID)
		}
	}
	for _, matches := range [][]string{prefixed, titled} {
		switch len(matches) {
		case 0:
		case 1:
			return matches[0], nil
		default:
			return "", fmt.Errorf("%q matches %d terminals: %s", arg, len(matches), strings.Join(matches, ", "))
		}
	}
	return "", fmt.Errorf("no terminal found matching %q (see `kaji terminal ls%s`)", arg, cmdutil.OnArg())
}

func newTerminalCreateCmd() *cobra.Command {
	var workspaceID, cwd, name, profileID string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a terminal",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cwd != "" || workspaceID == "" {
				abs, err := cmdutil.WorkingDir(cwd)
				if err != nil {
					return err
				}
				cwd = abs
			}
			return withTerminalClient(func(ctx context.Context, cl *client.Client) error {
				if workspaceID != "" {
					if _, err := cmdutil.FindWorkspace(ctx, cl, workspaceID); err != nil {
						return err
					}
				}
				info, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{
					WorkspaceID: workspaceID,
					Cwd:         cwd,
					Title:       name,
					ProfileID:   profileID,
				})
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(info, func() { fmt.Printf("%s %s %s\n", info.ID, info.Title, info.Cwd) })
				return nil
			})
		},
	}
	cmdutil.NamedVar(cmd.Flags(), &workspaceID, "workspace", "Workspace ID")
	cmd.Flags().StringVar(&cwd, "cwd", "", "Working directory (default: the current directory when no workspace is given)")
	cmd.Flags().StringVar(&name, "name", "", "Terminal name")
	cmd.Flags().StringVar(&profileID, "profile", "", "Terminal profile ID")
	return cmd
}

func newTerminalKillCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "kill <terminal-id>",
		Short: "Kill a terminal",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withTerminalClient(func(ctx context.Context, cl *client.Client) error {
				id, err := resolveTerminalID(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if err := cl.KillTerminal(ctx, id); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"terminalId": id, "killed": true}, func() { fmt.Println("Killed " + id) })
				return nil
			})
		},
	}
}

func newTerminalCaptureCmd() *cobra.Command {
	var start, end string
	var scrollback, ansi bool
	cmd := &cobra.Command{
		Use:   "capture <terminal-id>",
		Short: "Capture terminal output",
		Long:  "Capture lines of a terminal's scrollback and screen. --start and --end are 0-based line numbers, negative counting from the end; both default to the whole buffer.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := protocol.TerminalCaptureRequest{Ansi: ansi}
			if scrollback {
				zero := 0
				req.Start = &zero
			} else if start != "" {
				n, err := parseLineNumber("--start", start)
				if err != nil {
					return err
				}
				req.Start = &n
			}
			if end != "" {
				n, err := parseLineNumber("--end", end)
				if err != nil {
					return err
				}
				req.End = &n
			}
			return withTerminalClient(func(ctx context.Context, cl *client.Client) error {
				id, err := resolveTerminalID(ctx, cl, args[0])
				if err != nil {
					return err
				}
				req.TerminalID = id
				res, err := cl.CaptureTerminalLines(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"terminalId": id, "lines": res.Lines, "totalLines": res.TotalLines}, func() {
					if len(res.Lines) > 0 {
						fmt.Println(strings.Join(res.Lines, "\n"))
					}
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&start, "start", "", "Capture start line")
	cmd.Flags().StringVar(&end, "end", "", "Capture end line")
	cmd.Flags().BoolVarP(&scrollback, "scrollback", "S", false, "Capture from the beginning of scrollback")
	cmd.Flags().BoolVar(&ansi, "ansi", false, "Preserve ANSI escape codes")
	return cmd
}

func parseLineNumber(flag, value string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("invalid %s value %q: use an integer line number", flag, value)
	}
	return n, nil
}

// terminalKeyTokens are the tmux-style key names send-keys interprets, as Paseo's resolveKeyToken.
var terminalKeyTokens = map[string]string{
	"Enter":  "\r",
	"Tab":    "\t",
	"Escape": "\x1b",
	"Space":  " ",
	"BSpace": "\x7f",
	"C-c":    "\x03",
	"C-d":    "\x04",
	"C-z":    "\x1a",
	"C-l":    "\x0c",
	"C-a":    "\x01",
	"C-e":    "\x05",
}

// encodeSendKeys joins keys into the input send-keys writes: tokens become their bytes unless literal.
func encodeSendKeys(keys []string, literal bool) string {
	if literal {
		return strings.Join(keys, "")
	}
	var b strings.Builder
	for _, k := range keys {
		if seq, ok := terminalKeyTokens[k]; ok {
			b.WriteString(seq)
		} else {
			b.WriteString(k)
		}
	}
	return b.String()
}

func newTerminalSendKeysCmd() *cobra.Command {
	var literal bool
	cmd := &cobra.Command{
		Use:   "send-keys <terminal-id> <keys...>",
		Short: "Send keys to a terminal",
		Long:  "Send keys to a terminal. Enter, Tab, Escape, Space, BSpace, C-c, C-d, C-z, C-l, C-a and C-e are sent as those keys unless --literal is given; other arguments are sent as text.",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			data := encodeSendKeys(args[1:], literal)
			return withTerminalClient(func(ctx context.Context, cl *client.Client) error {
				id, err := resolveTerminalID(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if err := cl.SendTerminalInput(ctx, id, data); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"terminalId": id, "keysSent": len(data)}, func() {})
				return nil
			})
		},
	}
	cmd.Flags().BoolVarP(&literal, "literal", "l", false, "Send raw keys without interpreting special tokens")
	return cmd
}

func newTerminalRenameCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rename <terminal-id> <title>",
		Short: "Rename a terminal",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withTerminalClient(func(ctx context.Context, cl *client.Client) error {
				id, err := resolveTerminalID(ctx, cl, args[0])
				if err != nil {
					return err
				}
				info, err := cl.RenameTerminal(ctx, id, args[1])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(info, func() { fmt.Printf("%s %s\n", info.ID, info.Title) })
				return nil
			})
		},
	}
}
