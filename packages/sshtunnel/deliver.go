//go:build !js && !ios && !android

package sshtunnel

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
)

//go:embed deliver.sh
var deliverScript string

// Link returns a URL from which a host can download a build.
type Link func(context.Context) (string, error)

// RunDelivered runs the kaji build bin on a host with args and returns its standard output. The build is installed as name in home, a Kaji home on the host or "" for the default one, when it is not there yet: the host downloads it from link, or receives it over SSH when link is nil. Either way it has to have the SHA-256 of bin, so link need not be trusted. Neither the installed kaji nor the running daemon is changed.
func RunDelivered(ctx context.Context, t Target, bin LocalBinary, home, name string, link Link, args ...string) (string, error) {
	out, err := runDelivered(ctx, t, bin, home, name, "installed", nil, args)
	if err == nil && strings.HasSuffix(strings.TrimSpace(out), "MISSING") {
		if link != nil {
			address, lerr := link(ctx)
			if lerr != nil {
				return "", lerr
			}
			// curl reads it from a quoted line of its configuration.
			if strings.ContainsFunc(address, func(r rune) bool { return r <= ' ' || r == '"' || r == '\\' }) {
				return "", errors.New("the download address of the build is not a valid URL")
			}
			return runDelivered(ctx, t, bin, home, name, "url", strings.NewReader(address+"\n"), args)
		}
		f, ferr := os.Open(bin.Path)
		if ferr != nil {
			return "", ferr
		}
		defer f.Close()
		out, err = runDelivered(ctx, t, bin, home, name, "stdin", f, args)
	}
	return out, err
}

// runDelivered runs deliver.sh, followed by input on its standard input.
func runDelivered(ctx context.Context, t Target, bin LocalBinary, home, name, source string, input io.Reader, args []string) (string, error) {
	command, err := installCommand(append([]string{name, strconv.FormatInt(bin.Size, 10), bin.SHA256, source, home}, args...))
	if err != nil {
		return "", err
	}
	sshArgs, err := t.sshArgs(command)
	if err != nil {
		return "", err
	}
	var stdin io.Reader = strings.NewReader(deliverScript)
	if input != nil {
		stdin = io.MultiReader(stdin, input)
	}
	var out strings.Builder
	stderr, err := runSSH(ctx, sshArgs, stdin, &out)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		for line := range strings.Lines(out.String()) {
			if ev := ParseBootstrapLine(strings.TrimSpace(line)); ev.Kind == "error" {
				return "", &BootstrapError{Code: ev.Code, Detail: ev.Message}
			}
		}
		return "", sshError(stderr, err)
	}
	return out.String(), nil
}
