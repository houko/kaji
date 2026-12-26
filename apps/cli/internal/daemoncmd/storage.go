//go:build !js

package daemoncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var storageNames = map[protocol.StorageKind]string{
	protocol.StorageConversations: "conversations",
	protocol.StorageSearch:        "search index",
	protocol.StorageDatabase:      "rest of the database",
	protocol.StorageCopies:        "copies of the database",
	protocol.StorageVersions:      "daemon versions",
	protocol.StorageProjects:      "cloned projects",
	protocol.StorageBots:          "bots",
	protocol.StorageModels:        "local models",
	protocol.StorageLogs:          "logs",
	protocol.StorageOther:         "other",
}

func newDaemonStorageCmd() *cobra.Command {
	var tidy bool
	cmd := &cobra.Command{
		Use:   "storage",
		Short: "Show what the daemon keeps on the disk, and give back what its database no longer uses",
		Long:  "Show how much room the daemon's home takes and for what. Deleted sessions leave unused room in the database, which --tidy gives back to the disk; whatever writes to the database waits meanwhile, a few seconds for each gigabyte. Unused daemon versions and old copies of the database are removed by themselves. For worktrees see kaji workspace cleanup.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			timeout := time.Minute
			if tidy {
				timeout = 12 * time.Minute
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return fmt.Errorf("daemon unreachable (%w)", err)
			}
			defer cl.Close()
			if !cl.ServerInfo().Features.Storage {
				return errors.New("this daemon is older and cannot measure its storage; update it first")
			}
			if !tidy {
				usage, err := cl.StorageUsage(ctx)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(usage, func() { printStorage(usage) })
				return nil
			}
			tidied, err := cl.TidyStorage(ctx)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(tidied, func() {
				fmt.Printf("Gave back %s.\n", protocol.FormatBytes(uint64(tidied.Freed)))
				printStorage(tidied.Usage)
			})
			return nil
		},
	}
	cmd.Flags().BoolVar(&tidy, "tidy", false, "give back the room the database no longer uses")
	return cmd
}

func printStorage(usage protocol.StorageUsage) {
	size := func(n int64) string { return protocol.FormatBytes(uint64(n)) }
	rows := make([][]string, 0, len(usage.Items)+1)
	for _, item := range usage.Items {
		rows = append(rows, []string{cmp.Or(storageNames[item.Kind], string(item.Kind)), size(item.Bytes)})
	}
	total := size(usage.Total)
	if usage.Partial {
		total = "at least " + total
	}
	cmdutil.PrintTable([]string{"WHAT", "SIZE"}, append(rows, []string{"total", total}))
	fmt.Printf("Unused in the database: %s. Free on the disk: %s.\n", size(usage.Unused), protocol.FormatBytes(usage.Free))
}
