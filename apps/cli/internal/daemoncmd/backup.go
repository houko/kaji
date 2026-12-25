//go:build !js

package daemoncmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newDaemonBackupCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "backup",
		Short: "List, make and restore copies of the daemon's database",
		Long:  "The database holds projects, workspaces, sessions and their conversations. The daemon copies it into the backups folder of its home once a day while it changes, keeping the last three copies, and before the first start of another version. Settings in config.yaml and the files of your projects are not part of it.",
	}
	cmd.AddCommand(newBackupListCmd(), newBackupCreateCmd(), newBackupRestoreCmd())
	return cmd
}

func newBackupListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List the copies, oldest first",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := OpenLocalConfig("daemon backup")
			if err != nil {
				return err
			}
			copies := store.Copies(mgr.HomeDir())
			if copies == nil {
				copies = []store.Copy{}
			}
			cmdutil.PrintOutput(copies, func() {
				if len(copies) == 0 {
					fmt.Println("No copies yet.")
					return
				}
				rows := make([][]string, len(copies))
				for i, c := range copies {
					rows[i] = []string{c.Name, c.At.Local().Format("2006-01-02 15:04:05"), c.Reason, protocol.FormatBytes(uint64(c.Size))}
				}
				cmdutil.PrintTable([]string{"NAME", "MADE", "REASON", "SIZE"}, rows)
			})
			return nil
		},
	}
}

func newBackupCreateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "create",
		Short: "Make a copy now, which is kept until you delete it",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := OpenLocalConfig("daemon backup create")
			if err != nil {
				return err
			}
			c, err := store.CopyNow(mgr.HomeDir())
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(c, func() { fmt.Printf("Copied the database to %s (%s)\n", c.Path, protocol.FormatBytes(uint64(c.Size))) })
			return nil
		},
	}
}

func newBackupRestoreCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "restore <name>",
		Short: "Replace the database with a copy; the daemon has to be stopped",
		Long:  "Replace the database with a copy listed by kaji daemon backup list. What was added since the copy was made is gone from Kaji, but the replaced database is kept as another copy, so restoring that one undoes it. Access of devices and tokens go back too: a device you removed since then is let in again until you remove it once more. Stop the daemon first with kaji daemon stop.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			mgr, err := OpenLocalConfig("daemon backup restore")
			if err != nil {
				return err
			}
			// Held until the end, so no daemon starts on a half replaced database.
			lock, err := mgr.AcquireLock()
			if errors.Is(err, config.ErrDaemonRunning) {
				return fmt.Errorf("%w; stop it first with kaji daemon stop", err)
			}
			if err != nil {
				return err
			}
			defer lock.Release()
			if !yes && !cmdutil.Confirm(fmt.Sprintf("Replace the database in %s with %s?", mgr.HomeDir(), args[0])) {
				return errors.New("restore canceled (pass --yes to skip the question)")
			}
			replaced, err := store.Restore(mgr.HomeDir(), args[0])
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(map[string]any{"status": "restored", "restored": args[0], "replaced": replaced.Name}, func() {
				fmt.Printf("Restored %s.\n", args[0])
				if replaced.Name != "" {
					fmt.Printf("The replaced database is kept as %s.\n", replaced.Name)
				}
			})
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Restore without asking for confirmation")
	return cmd
}
