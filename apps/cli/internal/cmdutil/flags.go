//go:build !js

package cmdutil

import "github.com/spf13/cobra"

var (
	FlagHost    string
	FlagHome    string
	FlagChannel string
	FlagToken   string
	FlagJSONOut bool
)

// SessionFlag adds --session to cmd.
func SessionFlag(cmd *cobra.Command, id *string, usage string) {
	cmd.Flags().StringVar(id, "session", "", usage)
}
