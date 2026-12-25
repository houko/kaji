//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newBotGroupFileCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "file", Aliases: []string{"files"}, Short: "Read and write the files a bot group shares"}
	cmd.AddCommand(newBotGroupFileLsCmd(), newBotGroupFileShowCmd(), newBotGroupFileWriteCmd(), newBotGroupFileDeleteCmd())
	return cmd
}

// botGroupFile finds a shared file the way the daemon does: by its exact name, else by the trimmed one, to which it adds .md when there is no extension.
func botGroupFile(ctx context.Context, cl *client.Client, groupID, name string) (protocol.BotGroupFile, protocol.BotGroupMemorySnapshot, error) {
	snap, err := cl.GetBotGroupMemory(ctx, groupID)
	if err != nil {
		return protocol.BotGroupFile{}, snap, err
	}
	names := []string{name, strings.TrimSpace(name)}
	if !strings.Contains(name, ".") {
		names = append(names, names[1]+".md")
	}
	for _, want := range names {
		for _, f := range snap.Files {
			if f.Name == want {
				return f, snap, nil
			}
		}
	}
	return protocol.BotGroupFile{}, snap, fmt.Errorf("group %s has no shared file %q", groupID, name)
}

func newBotGroupFileLsCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "ls <group-id>",
		Aliases: []string{"list"},
		Short:   "List a group's shared files",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				snap, err := cl.GetBotGroupMemory(ctx, args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(snap.Files, func() {
					rows := make([][]string, len(snap.Files))
					for i, f := range snap.Files {
						rows[i] = []string{f.Name, strconv.FormatInt(f.SizeBytes, 10), formatOptTime(&f.UpdatedAt)}
					}
					cmdutil.PrintTable([]string{"NAME", "BYTES", "UPDATED"}, rows)
				})
				return nil
			})
		},
	}
}

func newBotGroupFileShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <group-id> <name>",
		Short: "Print a shared file",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				f, snap, err := botGroupFile(ctx, cl, args[0], args[1])
				if err != nil {
					return err
				}
				if f.Content == "" && f.SizeBytes > 0 {
					return fmt.Errorf("%s is too large to show (%d bytes); it is in %s on the daemon's host", f.Name, f.SizeBytes, snap.Dir)
				}
				cmdutil.PrintOutput(f, func() {
					fmt.Print(f.Content)
					if f.Content != "" && !strings.HasSuffix(f.Content, "\n") {
						fmt.Println()
					}
				})
				return nil
			})
		},
	}
}

func newBotGroupFileWriteCmd() *cobra.Command {
	var from string
	cmd := &cobra.Command{
		Use:   "write <group-id> <name> [text]",
		Short: "Create or replace a shared text file from text, or from a file with --from",
		Args:  cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			if (len(args) == 3) == (from != "") {
				return errors.New("pass the text or --from, one of them")
			}
			var content string
			if len(args) == 3 {
				content = args[2]
			} else {
				b, err := readFileOrStdin(cmd.InOrStdin(), from)
				if err != nil {
					return err
				}
				content = string(b)
			}
			// JSON would replace the bytes that are not UTF-8.
			if !utf8.ValidString(content) {
				return fmt.Errorf("the content of %s is not UTF-8 text, and a shared file holds only text", args[1])
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if _, err := cl.WriteBotGroupFile(ctx, protocol.BotGroupFileWriteRequest{GroupID: args[0], Name: args[1], Content: content}); err != nil {
					return err
				}
				f, _, err := botGroupFile(ctx, cl, args[0], args[1])
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(f, []string{f.Name}, func() { fmt.Printf("Wrote %s (%d bytes)\n", f.Name, f.SizeBytes) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "Read the content from this file, or - for standard input")
	return cmd
}

func readFileOrStdin(stdin io.Reader, path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(stdin)
	}
	return os.ReadFile(path)
}

func newBotGroupFileDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "delete <group-id> <name>",
		Aliases: []string{"rm"},
		Short:   "Delete a shared file",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				// The daemon answers a missing file as if it had been deleted.
				f, _, err := botGroupFile(ctx, cl, args[0], args[1])
				if err != nil {
					return err
				}
				snap, err := cl.DeleteBotGroupFile(ctx, protocol.BotGroupFileDeleteRequest{GroupID: args[0], Name: f.Name})
				if err != nil {
					return err
				}
				if slices.ContainsFunc(snap.Files, func(left protocol.BotGroupFile) bool { return left.Name == f.Name }) {
					return fmt.Errorf("the daemon could not delete %s; it is in %s on its host", f.Name, snap.Dir)
				}
				cmdutil.PrintDone("deleted", f.Name, "Deleted "+f.Name)
				return nil
			})
		},
	}
}
