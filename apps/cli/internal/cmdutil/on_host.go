//go:build !js

package cmdutil

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/coder/websocket"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/relay"
	"mvdan.cc/sh/v3/syntax"
)

// FlagOn names the connected host a command acts on through the daemon it dials; empty means that daemon itself.
var FlagOn string

// AddOnFlag gives a command group --on. Only a group whose every command goes through DialClient may have it: a command that acts on this computer would ignore it.
func AddOnFlag(cmd *cobra.Command) {
	NamedVar(cmd.PersistentFlags(), &FlagOn, "on", "Act on this connected host (ID or name, see kaji host ls) through the daemon")
}

// OnArg is the --on of the running command with a leading space, for a command it suggests; empty without --on.
func OnArg() string { return OnHostArg(FlagOn) }

// OnHostArg is the --on that points a suggested command at host, with a leading space; empty for the daemon itself.
func OnHostArg(host string) string {
	if host == "" {
		return ""
	}
	if quoted, err := syntax.Quote(host, syntax.LangPOSIX); err == nil {
		host = quoted
	}
	return " --on " + host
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

var windowsPath = regexp.MustCompile(`^(?:[A-Za-z]:[\\/]|\\\\)`)

// IsWindowsPath reports whether p is an absolute path of a Windows computer, whatever this one runs.
func IsWindowsPath(p string) bool { return windowsPath.MatchString(p) }

// WorkingDir is the directory a command sends to the daemon: explicit, or the current directory. A relative path starts here, not where the daemon runs, whether or not it exists. A path for a connected host or for the computer of a remote --host is sent as written, because that computer may run another system than this one, and has to be absolute, because this computer's directories mean nothing there.
func WorkingDir(explicit string) (string, error) {
	if FlagOn != "" {
		if explicit == "" {
			return "", errors.New("--on needs a directory or workspace of that host, this computer's current directory means nothing there")
		}
		if !absoluteSomewhere(explicit) {
			return "", fmt.Errorf("--on needs an absolute path of that host, not %q", explicit)
		}
		return explicit, nil
	}
	if explicit == "" {
		return os.Getwd()
	}
	if targetsRemoteHost() {
		if !absoluteSomewhere(explicit) {
			return "", fmt.Errorf("the daemon runs on another computer and needs an absolute path there, not %q", explicit)
		}
		return explicit, nil
	}
	return filepath.Abs(explicit)
}

// HomeOrWorkingDir is WorkingDir for a request whose ~ the daemon expands, since only the daemon knows whose home a quoted ~ stands for.
func HomeOrWorkingDir(dir string) (string, error) {
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		return dir, nil
	}
	return WorkingDir(dir)
}

// absoluteSomewhere reports whether path is absolute on Unix or on Windows, whichever this computer runs.
func absoluteSomewhere(path string) bool {
	return strings.HasPrefix(path, "/") || IsWindowsPath(path)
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
	if isSSHURI(target.URL) {
		// Also through localhost, where a forwarded port leads to a virtual machine or a container.
		return true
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
