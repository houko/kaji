//go:build !js

package toolcmd

import (
	"os"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/packages/daemon/devices/iossim"
)

// NewIOSSimulatorCmd operates the screen of one iOS simulator; the daemon starts it.
func NewIOSSimulatorCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "_ios-simulator <developer-directory> <udid>",
		Short:  "Internal screen of an iOS simulator on stdin and stdout",
		Hidden: true,
		Args:   cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			out := os.Stdout
			// Anything printed would corrupt the pictures.
			os.Stdout = os.Stderr
			return iossim.Serve(os.Stdin, out, args[0], args[1])
		},
	}
}
