//go:build !js

package toolcmd

import (
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
)

func NewEveryAPIShimCmd() *cobra.Command {
	return &cobra.Command{
		Use:                providers.EveryAPIShimCommand,
		Short:              "Internal launch shim for agents that run through EveryAPI",
		Hidden:             true,
		Args:               cobra.ArbitraryArgs,
		DisableFlagParsing: true,
		SilenceUsage:       true,
		RunE: func(_ *cobra.Command, args []string) error {
			return providers.RunEveryAPIShim(args)
		},
	}
}
