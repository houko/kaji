//go:build darwin && !ios

package uicmd

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/client/uilink"
)

// linkTimeout bounds a question that the app answers from memory.
const linkTimeout = 3 * time.Second

var (
	errOldApp    = errors.New("the running Kaji app is older than this command and cannot do this for it: update the app and start it again")
	errUntrusted = errors.New("macOS does not let the Kaji app control the computer: turn on Kaji under Accessibility in System Settings > Privacy & Security")
)

// linkDir is uilink.Dir; tests replace it.
var linkDir = uilink.Dir

// link reaches the app pid, or fails in a command that the app itself runs.
func link(pid int) (*uilink.Client, error) {
	if os.Getenv(uilink.DirectEnv) != "" {
		return nil, uilink.ErrNoLink
	}
	dir, err := linkDir()
	if err != nil {
		return nil, err
	}
	return uilink.Dial(dir, pid), nil
}

// appWindows asks the apps for their windows and leaves out those that do not answer.
func appWindows(pids []int) map[int][]int {
	ctx, cancel := context.WithTimeout(context.Background(), linkTimeout)
	defer cancel()
	out := map[int][]int{}
	for _, pid := range pids {
		if cl, err := link(pid); err == nil {
			if numbers, err := cl.Windows(ctx); err == nil {
				out[pid] = numbers
			}
		}
	}
	return out
}

// appPicture has the app take a picture of its own window, for which macOS asks no permission.
func appPicture(ctx context.Context, w window) ([]byte, error) {
	cl, err := link(w.PID)
	if err != nil {
		return nil, err
	}
	return cl.Screenshot(ctx, w.Window)
}

// handOver has the app run a command that this program has no Accessibility permission for.
func handOver(w window, op string, args []string, o options) error {
	if os.Getenv(uilink.DirectEnv) != "" {
		return errUntrusted
	}
	cl, err := link(w.PID)
	if err != nil {
		return err
	}
	c := uilink.Command{Window: w.Window, Op: op, Args: args, Flags: o.flags}
	if op == "type" || op == "set" {
		// Other users can read arguments.
		c.Args, c.Stdin, c.Flags = nil, args[0], append(c.Flags, "--stdin")
	}
	res, err := cl.Run(context.Background(), c)
	if errors.Is(err, uilink.ErrNoLink) {
		return errOldApp
	}
	if err != nil {
		return err
	}
	_, _ = os.Stdout.WriteString(res.Stdout)
	if res.Code == 0 {
		_, _ = os.Stderr.WriteString(res.Stderr)
		return nil
	}
	if msg := strings.TrimSpace(res.Stderr); msg != "" {
		return errors.New(msg)
	}
	return errors.New("the Kaji app could not run the command")
}
