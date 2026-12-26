//go:build !js

package gitcmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fileTransferTimeout leaves a 16 MiB file, the largest the daemon moves, time to cross a slow link.
const fileTransferTimeout = 10 * time.Minute

type fileClientRunner func(timeout time.Duration, fn func(ctx context.Context, cl *client.Client) error) error

func addFileTransferCommands(cmd *cobra.Command, root func() string, withClient fileClientRunner) {
	cmd.AddCommand(
		newFileListCmd(root, withClient),
		newFileCatCmd(root, withClient),
		newFileRenameCmd(root, withClient),
		newFileDeleteCmd(root, withClient),
		newFileDownloadCmd(root, withClient),
		newFileUploadCmd(root, withClient),
	)
}

func newFileListCmd(root func() string, withClient fileClientRunner) *cobra.Command {
	return &cobra.Command{
		Use:   "ls [path]",
		Short: "List a workspace folder with each entry's Git state",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rel := ""
			if len(args) == 1 {
				rel = args[0]
			}
			return withClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.ListFiles(ctx, root(), rel)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					rows := make([][]string, len(list))
					for i, e := range list {
						name, size := e.Path, protocol.FormatBytes(uint64(max(e.Size, 0)))
						if e.IsDir {
							name, size = name+"/", "-"
						}
						rows[i] = []string{cmdutil.OrDash(e.GitState), size, name}
					}
					cmdutil.PrintTable([]string{"GIT", "SIZE", "PATH"}, rows)
				})
				return nil
			})
		},
	}
}

func newFileCatCmd(root func() string, withClient fileClientRunner) *cobra.Command {
	return &cobra.Command{
		Use:   "cat <path>",
		Short: "Print a text file",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				f, err := cl.ReadFile(ctx, root(), args[0])
				if err != nil {
					return err
				}
				if f.Binary {
					return fmt.Errorf("%s is binary or too large to print (%s); save it with kaji file download%s", args[0], protocol.FormatBytes(uint64(max(f.Size, 0))), cmdutil.OnArg())
				}
				cmdutil.PrintOutput(f, func() { fmt.Print(f.Content) })
				return nil
			})
		},
	}
}

func newFileRenameCmd(root func() string, withClient fileClientRunner) *cobra.Command {
	return &cobra.Command{
		Use:   "rename <path> <new-path>",
		Short: "Rename or move a file or folder; an existing one is never replaced",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.RenameFile(ctx, root(), args[0], args[1]); err != nil {
					return err
				}
				cmdutil.PrintOutput(protocol.FileEntryMutationResponse{Path: args[1]}, func() { fmt.Println(args[1]) })
				return nil
			})
		},
	}
}

func newFileDeleteCmd(root func() string, withClient fileClientRunner) *cobra.Command {
	var recursive, permanent bool
	cmd := &cobra.Command{
		Use:   "delete <path>",
		Short: "Move a file to the trash of its computer, or with --recursive a folder and everything in it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(time.Minute, func(ctx context.Context, cl *client.Client) error {
				if !recursive {
					// Listing follows links, but deleting a link to a folder only removes the link.
					if _, err := cl.ListFiles(ctx, root(), args[0]); err == nil && !isLink(ctx, cl, root(), args[0]) {
						return fmt.Errorf("%s is a folder; pass --recursive to delete it and everything in it", args[0])
					}
				}
				if permanent {
					if err := cl.DeleteFile(ctx, root(), args[0]); err != nil {
						return err
					}
					cmdutil.PrintDone("deleted", args[0], "Deleted "+args[0])
					return nil
				}
				res, err := cl.TrashFile(ctx, root(), args[0])
				if err != nil || !res.Deleted {
					if err != nil && !errors.Is(err, client.ErrTrashUnsupported) {
						return err
					}
					if err == nil {
						err = errors.New(res.NoTrash)
					}
					return fmt.Errorf("%s was not deleted: %w; pass --permanent to delete it for good", args[0], err)
				}
				cmdutil.PrintDone("trashed", args[0], "Moved "+args[0]+" to the trash")
				return nil
			})
		},
	}
	cmd.Flags().BoolVarP(&recursive, "recursive", "r", false, "Delete a folder and everything in it")
	cmd.Flags().BoolVar(&permanent, "permanent", false, "Delete it for good instead of moving it to the trash")
	return cmd
}

// isLink reports whether the entry at rel is something other than a folder, although it lists like one.
func isLink(ctx context.Context, cl *client.Client, root, rel string) bool {
	clean := path.Clean(strings.ReplaceAll(rel, `\`, "/"))
	if clean == "." {
		return false
	}
	parent := path.Dir(clean)
	if parent == "." {
		parent = ""
	}
	siblings, err := cl.ListFiles(ctx, root, parent)
	return err == nil && slices.ContainsFunc(siblings, func(e protocol.FileEntry) bool { return e.Name == path.Base(clean) && !e.IsDir })
}

type fileTransferResult struct {
	Path      string `json:"path"`
	LocalPath string `json:"localPath,omitempty"`
	Size      int    `json:"size"`
}

func newFileDownloadCmd(root func() string, withClient fileClientRunner) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "download <path> [local-path]",
		Short: "Save a workspace file, of up to 16 MiB, to this computer",
		Long:  "Save a workspace file to this computer: to a file, into a folder, or to standard output with -. Without a local path it goes to the current directory under its own name. Use --on or --host to save a file from another computer.",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			rel := strings.ReplaceAll(args[0], `\`, "/")
			local := path.Base(rel)
			if len(args) == 2 {
				local = args[1]
				if info, err := os.Stat(local); err == nil && info.IsDir() {
					local = filepath.Join(local, path.Base(rel))
				}
			}
			if local != "-" && !force {
				if _, err := os.Lstat(local); err == nil {
					return fmt.Errorf("%s already exists; pass --force to replace it", local)
				}
			}
			return withClient(fileTransferTimeout, func(ctx context.Context, cl *client.Client) error {
				data, err := cl.DownloadFile(ctx, root(), args[0])
				if err != nil {
					return err
				}
				if local == "-" {
					_, err := os.Stdout.Write(data)
					return err
				}
				flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
				if !force {
					flags |= os.O_EXCL
				}
				f, err := os.OpenFile(local, flags, 0o644)
				if errors.Is(err, fs.ErrExist) {
					return fmt.Errorf("%s already exists; pass --force to replace it", local)
				}
				if err != nil {
					return err
				}
				_, err = f.Write(data)
				if err = errors.Join(err, f.Close()); err != nil {
					return err
				}
				abs, err := filepath.Abs(local)
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(fileTransferResult{Path: args[0], LocalPath: abs, Size: len(data)}, []string{abs}, func() {
					fmt.Printf("Saved %s (%s)\n", abs, protocol.FormatBytes(uint64(len(data))))
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "Replace the local file if it exists")
	return cmd
}

func newFileUploadCmd(root func() string, withClient fileClientRunner) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "upload <local-path|-> [path]",
		Short: "Copy a file of this computer, of up to 16 MiB, into the workspace",
		Long:  "Copy a file of this computer into the workspace, creating the folders of its path. Without a path, or with one that ends in /, the file keeps its name. Use - to read standard input, which needs a path.",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			rel := ""
			if len(args) == 2 {
				rel = args[1]
			}
			if args[0] == "-" {
				if rel == "" || strings.HasSuffix(rel, "/") {
					return errors.New("standard input has no name; give the path of the file to write")
				}
			} else if rel == "" || strings.HasSuffix(rel, "/") {
				rel += filepath.Base(args[0])
			}
			data, err := readUpload(args[0])
			if err != nil {
				return err
			}
			return withClient(fileTransferTimeout, func(ctx context.Context, cl *client.Client) error {
				if !force {
					v, err := cl.FileVersion(ctx, root(), rel)
					if err != nil {
						return err
					}
					switch v.Status {
					case protocol.FileVersionReady:
						return fmt.Errorf("%s already exists in the workspace; pass --force to replace it", rel)
					case protocol.FileVersionError:
						return fmt.Errorf("%s: %s", rel, v.Error)
					}
				}
				if err := cl.UploadFile(ctx, root(), rel, mime.TypeByExtension(path.Ext(rel)), data); err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(fileTransferResult{Path: rel, Size: len(data)}, []string{rel}, func() {
					fmt.Printf("Uploaded %s (%s)\n", rel, protocol.FormatBytes(uint64(len(data))))
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "Replace the workspace file if it exists")
	return cmd
}

// readUpload reads a local file, or standard input for "-", and refuses what the daemon would refuse after the transfer.
func readUpload(name string) ([]byte, error) {
	in := os.Stdin
	if name != "-" {
		f, err := os.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		in = f
	}
	data, err := io.ReadAll(io.LimitReader(in, protocol.MaxFileDownloadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > protocol.MaxFileDownloadBytes {
		return nil, fmt.Errorf("%s is larger than the %s a transfer may have", name, protocol.FormatBytes(protocol.MaxFileDownloadBytes))
	}
	return data, nil
}
