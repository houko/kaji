//go:build !js && !ios && !android

package sshtunnel

import (
	"context"
	_ "embed"
	"io"
	"os"
	"strconv"
	"strings"
)

//go:embed deliver.sh
var deliverScript string

// RunDelivered runs the kaji build bin on a host with args and returns its standard output. The build is installed as name in the host's Kaji home, and sent only when it is not there yet. Neither the installed kaji nor the running daemon is changed.
func RunDelivered(ctx context.Context, t Target, bin LocalBinary, name string, args ...string) (string, error) {
	out, err := runDelivered(ctx, t, bin, name, "installed", args)
	if err == nil && strings.HasSuffix(strings.TrimSpace(out), "MISSING") {
		out, err = runDelivered(ctx, t, bin, name, "stdin", args)
	}
	return out, err
}

func runDelivered(ctx context.Context, t Target, bin LocalBinary, name, source string, args []string) (string, error) {
	command, err := installCommand(append([]string{name, strconv.FormatInt(bin.Size, 10), bin.SHA256, source}, args...))
	if err != nil {
		return "", err
	}
	sshArgs, err := t.sshArgs(command)
	if err != nil {
		return "", err
	}
	var stdin io.Reader = strings.NewReader(deliverScript)
	if source == "stdin" {
		f, err := os.Open(bin.Path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		stdin = io.MultiReader(stdin, f)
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
