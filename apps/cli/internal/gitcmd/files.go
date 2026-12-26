//go:build !js

package gitcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NewFileCmd exposes workspace file name and content search, entry creation/duplication, versions and live change watching.
func NewFileCmd() *cobra.Command {
	var cwd, workspaceID, dir string
	cmd := &cobra.Command{Use: "file", Aliases: []string{"files"}, Short: "Workspace file commands"}
	cmd.PersistentFlags().StringVar(&cwd, "cwd", "", "Workspace root (default: current directory)")
	cmdutil.NamedVar(cmd.PersistentFlags(), &workspaceID, "workspace", "Use this workspace's directory as the root")
	cmd.MarkFlagsMutuallyExclusive("cwd", "workspace")
	cmdutil.AddOnFlag(cmd)
	// findRoot settles the workspace root, which the commands then read through root.
	findRoot := func(ctx context.Context, cl *client.Client) error {
		if workspaceID != "" {
			ws, err := cmdutil.FindWorkspace(ctx, cl, workspaceID)
			dir = ws.Cwd
			return err
		}
		var err error
		dir, err = cmdutil.WorkingDir(cwd)
		return err
	}
	root := func() string { return dir }
	withClient := func(timeout time.Duration, fn func(ctx context.Context, cl *client.Client) error) error {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
		if err != nil {
			return err
		}
		defer cl.Close()
		if err := findRoot(ctx, cl); err != nil {
			return err
		}
		return fn(ctx, cl)
	}

	var limit int
	findCmd := &cobra.Command{
		Use:   "find <query>",
		Short: "Search every file and folder in the workspace",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(20*time.Second, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.SearchFiles(ctx, root(), args[0], limit)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					for _, e := range list {
						if e.IsDir {
							fmt.Println(e.Path + "/")
						} else {
							fmt.Println(e.Path)
						}
					}
				})
				return nil
			})
		},
	}
	findCmd.Flags().IntVar(&limit, "limit", 50, "Maximum results (up to 200)")

	var grepOpts protocol.FileContentSearchRequest
	grepCmd := &cobra.Command{
		Use:   "grep <query>",
		Short: "Search the contents of every workspace file, skipping Git-ignored and binary files",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(40*time.Second, func(ctx context.Context, cl *client.Client) error {
				req := grepOpts
				req.Cwd, req.Query = root(), args[0]
				res, err := cl.SearchFileContents(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(res, func() {
					if res.RegexError != "" {
						fmt.Fprintf(os.Stderr, "invalid regular expression, searched as text: %s\n", res.RegexError)
					}
					for _, m := range res.Matches {
						fmt.Printf("%s:%d:%d: %s\n", m.Path, m.Line, m.Column+1, m.Text)
					}
					if res.Truncated {
						fmt.Fprintf(os.Stderr, "stopped after %d matches; raise --limit to see more\n", len(res.Matches))
					}
				})
				return nil
			})
		},
	}
	grepCmd.Flags().BoolVar(&grepOpts.Regex, "regex", false, "Treat the query as a regular expression (RE2 syntax)")
	grepCmd.Flags().BoolVar(&grepOpts.CaseSensitive, "case", false, "Match case")
	grepCmd.Flags().BoolVar(&grepOpts.WholeWord, "word", false, "Match whole words only")
	grepCmd.Flags().IntVar(&grepOpts.Limit, "limit", 500, "Maximum matching lines (up to 2000)")

	newEntryCmd := func(use, short, kind string) *cobra.Command {
		return &cobra.Command{
			Use:   use,
			Short: short,
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return withClient(10*time.Second, func(ctx context.Context, cl *client.Client) error {
					rel := filepath.ToSlash(filepath.Clean(args[0]))
					parent := filepath.ToSlash(filepath.Dir(rel))
					if parent == "." {
						parent = ""
					}
					p, err := cl.CreateFileEntry(ctx, root(), parent, filepath.Base(rel), kind)
					if err != nil {
						return err
					}
					cmdutil.PrintOutput(protocol.FileEntryMutationResponse{Path: p}, func() { fmt.Println(p) })
					return nil
				})
			},
		}
	}

	duplicateCmd := &cobra.Command{
		Use:   "duplicate <path>",
		Short: "Copy a file or folder next to itself",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(30*time.Second, func(ctx context.Context, cl *client.Client) error {
				p, err := cl.DuplicateFileEntry(ctx, root(), args[0])
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(protocol.FileEntryMutationResponse{Path: p}, func() { fmt.Println(p) })
				return nil
			})
		},
	}

	versionCmd := &cobra.Command{
		Use:   "version <path>",
		Short: "Show a file's on-disk revision, size, kind and modification time",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(10*time.Second, func(ctx context.Context, cl *client.Client) error {
				v, err := cl.FileVersion(ctx, root(), args[0])
				if err != nil {
					return err
				}
				if v.Status == protocol.FileVersionError {
					return errors.New(v.Error)
				}
				cmdutil.PrintOutput(v, func() { printFileVersion(v) })
				return nil
			})
		},
	}

	watchCmd := &cobra.Command{
		Use:   "watch <path>",
		Short: "Print the file's version every time it changes on disk, until interrupted",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.ValidateStreamFormat("file watch"); err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			lost, onDisconnect := cmdutil.ConnectionLost()
			updates := make(chan protocol.FileUpdatePayload, 16)
			dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			cl, err := cmdutil.DialClient(dialCtx, client.EventHandlers{
				OnFileUpdate: func(ev protocol.FileUpdatePayload) {
					select {
					case updates <- ev:
					case <-ctx.Done():
					}
				},
				OnDisconnect: onDisconnect,
			})
			if err != nil {
				cancel()
				return err
			}
			defer cl.Close()
			if err := findRoot(dialCtx, cl); err != nil {
				cancel()
				return err
			}
			sub, err := cl.SubscribeFile(dialCtx, root(), args[0])
			cancel()
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(sub.Initial, func() { printFileVersion(sub.Initial) })
			for {
				select {
				case <-ctx.Done():
					return nil
				case err := <-lost:
					return err
				case ev := <-updates:
					cmdutil.PrintOutput(ev.Version, func() { printFileVersion(ev.Version) })
				}
			}
		},
	}

	cmd.AddCommand(
		findCmd,
		grepCmd,
		newEntryCmd("mkdir <path>", "Create a folder", "directory"),
		newEntryCmd("touch <path>", "Create an empty file (fails if it exists)", "file"),
		duplicateCmd,
		versionCmd,
		watchCmd,
	)
	addFileTransferCommands(cmd, root, withClient)
	return cmd
}

func printFileVersion(v protocol.FileVersion) {
	switch v.Status {
	case protocol.FileVersionReady:
		fmt.Printf("%s  %s  %d bytes  %s  %s\n", v.Path, v.ModifiedAt, v.Size, v.Kind, v.Revision)
	case protocol.FileVersionMissing:
		fmt.Printf("%s  missing\n", v.Path)
	default:
		fmt.Printf("%s  error: %s\n", v.Path, v.Error)
	}
}
