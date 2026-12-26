//go:build (darwin && !ios) || (linux && !android) || windows

package toolcmd

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/nsgo-dev/nsgo-remote/host"
	"github.com/nsgo-dev/nsgo-remote/server"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/packages/daemon/remotevideo"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// stdioStream is the session's byte stream: the daemon's end of this process's stdin and stdout.
type stdioStream struct{ in, out *os.File }

func (s stdioStream) Read(p []byte) (int, error)  { return s.in.Read(p) }
func (s stdioStream) Write(p []byte) (int, error) { return s.out.Write(p) }
func (s stdioStream) Close() error {
	_ = s.in.Close()
	return s.out.Close()
}

var _ io.ReadWriteCloser = stdioStream{}

// remoteVideoUse is the command's name.
const remoteVideoUse = "_remote-video"

// NewRemoteVideoCmd serves remote desktop video sessions of this computer; the daemon starts it.
func NewRemoteVideoCmd() *cobra.Command {
	var sessions bool
	cmd := &cobra.Command{
		Use:    remoteVideoUse,
		Short:  "Internal remote desktop video sessions on stdin and stdout",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			stream := stdioStream{in: os.Stdin, out: os.Stdout}
			// Anything printed would corrupt the session.
			os.Stdout = os.Stderr
			var err error
			host.RunMain(func() {
				if sessions {
					err = remotevideo.Serve(stream, serveRemoteVideo)
				} else {
					err = serveRemoteVideo(context.Background(), stream)
				}
			})
			return err
		},
	}
	// Without it the process serves one session, as a daemon asks for that is older than the program on the disk.
	cmd.Flags().BoolVar(&sessions, "sessions", false, "serve any number of sessions")
	return cmd
}

// serveRemoteVideo serves one session. Each has a host of its own, so that all of them can control the computer at once. The privacy screen is one for the process.
func serveRemoteVideo(ctx context.Context, stream io.ReadWriteCloser) error {
	// The computer keeps its display mode: someone may sit at it, and sessions may be using its windows.
	h := &host.Host{KeepDisplay: true, PrivacyText: privacyText()}
	defer h.Stop()
	if err := h.Serve(ctx, stream, "kaji"); err != nil && !errors.Is(err, context.Canceled) {
		return errors.New(remoteVideoReason(err))
	}
	return nil
}

// remoteVideoReason says in one line why a session ended: the daemon reports the last line, and Linux gives a line for each kind of desktop it tried.
func remoteVideoReason(err error) string {
	if errors.Is(err, server.ErrScreenSharingUnavailable) {
		return protocol.RemoteDesktopNoScreenSharing
	}
	if errors.Is(err, server.ErrEncoder) {
		return protocol.RemoteDesktopNoEncoder
	}
	return strings.ReplaceAll(err.Error(), "\n", "; ")
}
