//go:build !js && !((darwin && !ios) || (linux && !android) || windows)

package toolcmd

import (
	"errors"

	"github.com/spf13/cobra"
)

// NewRemoteVideoCmd reports that this platform cannot share its screen as video.
func NewRemoteVideoCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "_remote-video",
		Hidden: true,
		RunE:   func(*cobra.Command, []string) error { return errors.New("remote desktop video is not supported here") },
	}
}
