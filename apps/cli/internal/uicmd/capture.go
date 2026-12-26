//go:build !js

package uicmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// appCaptureTimeout is longer than the daemon waits for the app, so its reason arrives.
const appCaptureTimeout = 50 * time.Second

func screenshotCommand(o *options) *cobra.Command {
	var view, region string
	var wait time.Duration
	cmd := &cobra.Command{
		Use: "screenshot FILE.png", Short: "Save an image of the Kaji window, which the app takes itself", Args: cobra.ExactArgs(1),
		Long: "Save an image of the Kaji window at the full resolution of its display. The daemon asks the desktop app on its computer, which draws its own window: that needs no Screen Recording access and no desktop session, so it works over SSH, and also while the window is covered.\n\n" +
			"--view turns the app to a view for the image and then back to where the user was: " + strings.Join(protocol.UIViews, ", ") + ". swarm is the fleet with the lanes of the workers, status is the state of every computer. A view gets 1.5 seconds to load; --wait gives it more, such as the studio, which starts with a loading screen.\n\n" +
			"--region zooms in: it saves only that part of the window, with every pixel of it. Its numbers are points from the top left of the window, as kaji ui tree prints them.\n\n" +
			"--window takes another window or panel from kaji ui windows instead, with macOS's own capture. That needs Screen Recording access and a desktop session.",
		Example: "  kaji ui screenshot kaji.png\n  kaji ui screenshot --view swarm swarm.png\n  kaji ui screenshot --region 0,0,320,400 sidebar.png\n  kaji ui screenshot --host build-mac:6767 kaji.png --json",
	}
	cmd.Flags().StringVar(&view, "view", "", "View to show for the image: "+strings.Join(protocol.UIViews, ", "))
	cmd.Flags().StringVar(&region, "region", "", "Part of the window as X,Y,WIDTH,HEIGHT in points")
	cmd.Flags().DurationVar(&wait, "wait", 0, "Time the window gets to load before the image, up to 10s (default: 1.5s after a change of view)")
	cmd.RunE = func(c *cobra.Command, args []string) error {
		c.SilenceUsage = true
		c.SilenceErrors = true
		if o.pid < 0 || o.window < 0 {
			return errors.New("invalid PID or window number")
		}
		if o.window != 0 {
			if view != "" || region != "" || wait != 0 {
				return errors.New("--view, --region and --wait work on the main window, remove --window")
			}
			if cmdutil.FlagHost != "" {
				return errors.New("--window captures a window of this computer, remove --host")
			}
			return run(c.Name(), args, *o)
		}
		req := protocol.UICaptureRequest{PID: o.pid, View: view, WaitMs: int(wait.Milliseconds())}
		if region != "" {
			r, err := parseRegion(region)
			if err != nil {
				return err
			}
			req.Region = &r
		}
		if err := req.Validate(); err != nil {
			return err
		}
		if err := checkImageFile(args[0]); err != nil {
			return err
		}
		pid, err := aimAtApp(c.Root(), o.pid)
		if err != nil {
			return err
		}
		req.PID = pid
		return captureApp(req, args[0])
	}
	return cmd
}

func parseRegion(s string) (protocol.UIRegion, error) {
	parts := strings.Split(s, ",")
	var n [4]float64
	if len(parts) != len(n) {
		return protocol.UIRegion{}, errors.New("--region expects X,Y,WIDTH,HEIGHT")
	}
	for i, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return protocol.UIRegion{}, fmt.Errorf("--region expects X,Y,WIDTH,HEIGHT, not %q", s)
		}
		n[i] = v
	}
	return protocol.UIRegion{X: n[0], Y: n[1], Width: n[2], Height: n[3]}, nil
}

// checkImageFile refuses a file that cannot be written before the app takes its picture.
func checkImageFile(path string) error {
	if !strings.EqualFold(filepath.Ext(path), ".png") {
		return errors.New("choose a .png output file")
	}
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s exists already, choose a new file", path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if info, err := os.Stat(filepath.Dir(path)); err != nil {
		return err
	} else if !info.IsDir() {
		return fmt.Errorf("%s is not a folder", filepath.Dir(path))
	}
	return nil
}

// daemonChosen reports whether the user names the daemon, with a flag or in the environment.
func daemonChosen(root *cobra.Command) bool {
	return root.PersistentFlags().Changed("home") || root.PersistentFlags().Changed("host") || strings.TrimSpace(os.Getenv("KAJI_HOME")) != "" || strings.TrimSpace(os.Getenv("KAJI_HOST")) != ""
}

// aimAtApp points the command at the daemon of the running app that --pid and --channel choose, or of the only one, and returns the process ID to ask that daemon for, 0 for its only app. Without a desktop session macOS may list no apps; the daemon then still knows the ones connected to it.
func aimAtApp(root *cobra.Command, pid int) (int, error) {
	chosen, channel := daemonChosen(root), cmdutil.FlagChannel
	if chosen && channel == "" {
		return pid, nil
	}
	apps, err := Apps()
	if err != nil {
		if channel != "" {
			return 0, err
		}
		return pid, nil
	}
	app, err := pickApp(apps, pid, channel)
	if err != nil {
		return 0, err
	}
	if app == nil {
		return pid, nil
	}
	if !chosen {
		home, err := app.home()
		if err != nil {
			return 0, err
		}
		name, value := "home", home
		if app.Daemon != "" {
			// The credential of that daemon is still found in the app's home, but --home and --host exclude each other as flags.
			cmdutil.FlagHome = home
			name, value = "host", app.Daemon
		}
		if err := root.PersistentFlags().Set(name, value); err != nil {
			return 0, err
		}
	}
	return app.PID, nil
}

// pickApp is the app that pid and channel choose, 0 and "" for any. It is nil when the daemon has to tell: none is known, or several are and nothing chooses among them.
func pickApp(apps []App, pid int, channel string) (*App, error) {
	var found []App
	for _, a := range apps {
		if (pid == 0 || a.PID == pid) && (channel == "" || a.Channel == channel) {
			found = append(found, a)
		}
	}
	switch {
	case len(found) == 1:
		return &found[0], nil
	case channel == "":
		return nil, nil
	case len(found) == 0:
		return nil, fmt.Errorf("no %s build of the Kaji desktop app is running", channel)
	}
	return nil, fmt.Errorf("several %s builds of the Kaji desktop app are running, choose one with --pid", channel)
}

func captureApp(req protocol.UICaptureRequest, path string) error {
	return cmdutil.WithClient(appCaptureTimeout, func(ctx context.Context, cl *client.Client) error {
		if !cl.ServerInfo().Features.UICapture {
			return errors.New("the daemon is too old to ask the desktop app for an image, update Kaji there and restart it")
		}
		shot, err := cl.CaptureUI(ctx, req)
		if err != nil {
			return err
		}
		if err := writeNewFile(path, shot.PNG); err != nil {
			return err
		}
		out := map[string]any{
			"file": path, "width": shot.Width, "height": shot.Height, "scale": shot.Scale, "reduced": shot.Reduced,
			"windowWidth": shot.WindowWidth, "windowHeight": shot.WindowHeight, "app": shot.App, "pid": shot.PID,
		}
		if shot.View != "" {
			out["view"] = shot.View
		}
		if req.Region != nil {
			out["region"] = req.Region
		}
		cmdutil.PrintOutput(out, func() {
			fmt.Printf("%s (%d x %d pixels, %.2fx, window %.0f x %.0f points)\n", path, shot.Width, shot.Height, shot.Scale, shot.WindowWidth, shot.WindowHeight)
			if shot.Reduced {
				fmt.Println("The image was made smaller to fit the size limit. --region keeps every pixel of a part.")
			}
		})
		return nil
	})
}

// writeNewFile saves an image only its user can read, since it shows whatever was open. An existing file is never replaced.
func writeNewFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("save screenshot to a new file: %w", err)
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}
