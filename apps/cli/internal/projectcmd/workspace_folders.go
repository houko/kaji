//go:build !js

package projectcmd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newWorkspaceFolderCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "folder",
		Short: "Show and change the further folders a workspace spans beside its own",
		Long:  "Sessions of the workspace may work in its further folders as in its own, and its files, searches and file links reach into them. A folder is a full path on the daemon's computer.",
	}
	cmd.AddCommand(
		&cobra.Command{
			Use:   "ls <workspace-id>",
			Short: "Show the further folders of a workspace",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					ws, err := cmdutil.FindWorkspace(ctx, cl, args[0])
					if err != nil {
						return err
					}
					printWorkspaceFolders(ws)
					return nil
				})
			},
		},
		newWorkspaceFolderEditCmd("add <workspace-id> <folder...>", "Add folders to a workspace", func(dirs, given []string) ([]string, error) {
			return append(dirs, given...), nil
		}),
		newWorkspaceFolderEditCmd("rm <workspace-id> <folder...>", "Take folders out of a workspace; the folders themselves stay", func(dirs, given []string) ([]string, error) {
			for _, dir := range given {
				at := slices.Index(dirs, dir)
				if at < 0 {
					at = slices.Index(dirs, filepath.Clean(dir))
				}
				if at < 0 {
					return nil, fmt.Errorf("%s is no further folder of this workspace", dir)
				}
				dirs = slices.Delete(dirs, at, at+1)
			}
			return dirs, nil
		}),
	)
	return cmd
}

func newWorkspaceFolderEditCmd(use, short string, edit func(dirs, given []string) ([]string, error)) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if !cl.ServerInfo().Features.WorkspaceFolders {
					return errors.New("this daemon is too old for workspaces with further folders; update it first")
				}
				ws, err := cmdutil.FindWorkspace(ctx, cl, args[0])
				if err != nil {
					return err
				}
				dirs, err := edit(slices.Clone(ws.ExtraDirs), args[1:])
				if err != nil {
					return err
				}
				if ws, err = cl.SetWorkspaceFolders(ctx, protocol.WorkspaceFoldersRequest{WorkspaceID: ws.ID, Folders: dirs}); err != nil {
					return err
				}
				printWorkspaceFolders(ws)
				return nil
			})
		},
	}
}

func printWorkspaceFolders(ws protocol.Workspace) {
	dirs := ws.ExtraDirs
	if dirs == nil {
		dirs = []string{}
	}
	cmdutil.PrintOutput(dirs, func() {
		if len(dirs) == 0 {
			fmt.Println("no further folders")
			return
		}
		fmt.Println(strings.Join(dirs, "\n"))
	})
}
