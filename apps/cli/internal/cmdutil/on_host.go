//go:build !js

package cmdutil

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/coder/websocket"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/relay"
)

// FlagOn names the connected host a command acts on through the daemon it dials; empty means that daemon itself.
var FlagOn string

// AddOnFlag gives a command group --on. Only a group whose every command goes through DialClient may have it: a command that acts on this computer would ignore it.
func AddOnFlag(cmd *cobra.Command) {
	cmd.PersistentFlags().StringVar(&FlagOn, "on", "", "Act on this connected host (ID or name, see kaji host ls) through the daemon")
}

// WorkingDir is the directory a command sends to the daemon: explicit, or the current directory. A path for a connected host is sent as written, because this computer's directories mean nothing there.
func WorkingDir(explicit string) (string, error) {
	if FlagOn != "" {
		if explicit == "" {
			return "", errors.New("--on needs a directory or workspace of that host, this computer's current directory means nothing there")
		}
		return explicit, nil
	}
	if explicit == "" {
		return os.Getwd()
	}
	return filepath.Abs(explicit)
}

// hostRoute closes the connection it travels through along with itself.
type hostRoute struct {
	relay.Transport
	via *client.Client
}

func (r hostRoute) Close(code websocket.StatusCode, reason string) error {
	err := r.Transport.Close(code, reason)
	_ = r.via.Close()
	return err
}

// dialOnHost opens a session on the connected host --on names, through the daemon at t.
func dialOnHost(ctx context.Context, t client.Options, handlers client.EventHandlers) (*client.Client, error) {
	via, err := dialTarget(ctx, client.Options{URL: t.URL, AuthToken: t.AuthToken, ClientType: t.ClientType}, client.EventHandlers{})
	if err != nil {
		return nil, err
	}
	dial := client.RouteDialer(via, FlagOn)
	t.URL, t.AuthToken = "", ""
	t.Dialer = func(ctx context.Context) (relay.Transport, error) {
		tr, err := dial(ctx)
		if err != nil {
			return nil, err
		}
		return hostRoute{Transport: tr, via: via}, nil
	}
	cl, err := dialTarget(ctx, t, handlers)
	if err != nil {
		_ = via.Close()
		return nil, err
	}
	return cl, nil
}
