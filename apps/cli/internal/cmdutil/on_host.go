//go:build !js

package cmdutil

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/coder/websocket"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/relay"
)

// FlagOn names the connected host a command acts on through the daemon it dials; empty means that daemon itself.
var FlagOn string

// AddOnFlag gives a command group --on. Only a group whose every command goes through DialClient may have it: a command that acts on this computer would ignore it.
func AddOnFlag(cmd *cobra.Command) {
	NamedVar(cmd.PersistentFlags(), &FlagOn, "on", "Act on this connected host (ID or name, see kaji host ls) through the daemon")
}

// NamedVar adds a flag that names what a command acts on. It refuses a blank value, as an unset shell variable gives, which would otherwise pass for leaving the flag out and make the command act on something else.
func NamedVar(fs *pflag.FlagSet, p *string, name, usage string) {
	*p = ""
	fs.Var((*namedValue)(p), name, usage)
}

type namedValue string

func (v *namedValue) String() string { return string(*v) }
func (v *namedValue) Type() string   { return "string" }

func (v *namedValue) Set(s string) error {
	if s = strings.TrimSpace(s); s == "" {
		return errors.New("the value is empty")
	}
	*v = namedValue(s)
	return nil
}

// WorkingDir is the directory a command sends to the daemon: explicit, or the current directory. A path for a connected host is sent as written, because this computer's directories mean nothing there. So is an absolute path for the computer of a remote --host, which may run another system than this one.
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
	if absoluteSomewhere(explicit) && targetsRemoteHost() {
		return explicit, nil
	}
	return filepath.Abs(explicit)
}

// absoluteSomewhere reports whether path is absolute on Unix or on Windows, whichever this computer runs.
func absoluteSomewhere(path string) bool {
	if strings.HasPrefix(path, "/") || strings.HasPrefix(path, `\\`) {
		return true
	}
	return len(path) > 2 && path[1] == ':' && (path[2] == '\\' || path[2] == '/') && (path[0]|0x20 >= 'a' && path[0]|0x20 <= 'z')
}

// targetsRemoteHost reports whether --host or $KAJI_HOST names a daemon that another computer runs.
func targetsRemoteHost() bool {
	host, err := effectiveHost(globalFlagChanged("home"), globalFlagChanged("host"))
	if err != nil || host == "" {
		return false
	}
	target, err := targetFromHost(host, "")
	if err != nil {
		return false
	}
	u, err := url.Parse(target.URL)
	if err != nil || u.Hostname() == "" || strings.EqualFold(u.Hostname(), "localhost") {
		return false
	}
	addr, err := netip.ParseAddr(u.Hostname())
	return err != nil || !addr.IsLoopback() && !addr.IsUnspecified()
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
