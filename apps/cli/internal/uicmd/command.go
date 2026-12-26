//go:build !js

package uicmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// App is a running Kaji desktop app. Home is the Kaji home whose daemon it shows, or "" for the default one.
type App struct {
	Name, Home, Channel string
	// Daemon is the URL of the daemon the app was started with, or "" when it uses the one of its home.
	Daemon string
	Bundle string
	// CLI is the kaji-cli in the app bundle.
	CLI string
	PID int
}

func (a App) home() (string, error) {
	if a.Home != "" {
		return a.Home, nil
	}
	// The app never sees this shell's KAJI_HOME.
	dir, err := os.UserHomeDir()
	return filepath.Join(dir, ".kaji"), err
}

// serverID identifies the daemon the app uses. It is empty when that daemon does not answer.
func (a App) serverID(ctx context.Context) string {
	home, err := a.home()
	if err != nil {
		return ""
	}
	if a.Daemon == "" {
		if inst, ok, err := control.Find(home); err == nil && ok && inst.Healthy {
			return inst.ServerID
		}
		return ""
	}
	cl := client.New(client.Options{URL: a.Daemon, ClientType: protocol.ClientCLI, AuthToken: config.ReadLocalCredentialForTarget(home, a.Daemon)}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		return ""
	}
	defer cl.Close()
	return cl.ServerInfo().ServerID
}

// BundleFor returns the bundle of the running desktop app that uses the daemon serverID, or "" when none does.
func BundleFor(ctx context.Context, serverID string) string {
	apps, err := Apps()
	if err != nil || serverID == "" {
		return ""
	}
	return bundleFor(apps, func(a App) bool { return a.serverID(ctx) == serverID })
}

func bundleFor(apps []App, uses func(App) bool) string {
	var found string
	var others []string
	for _, a := range apps {
		if !uses(a) {
			others = append(others, a.Bundle)
		} else if strings.HasSuffix(a.Bundle, ".app") {
			found = a.Bundle
		}
	}
	// macOS opens a folder in a bundle, not in a process, so it may pick the other app started from the same one.
	if slices.Contains(others, found) {
		return ""
	}
	return found
}

type options struct {
	pid, window               int
	id, name, role, path      string
	menu, values, stdin, gone bool
	hold                      time.Duration
	button, modifiers         string
	count, dx, dy             int
	timeout, duration         time.Duration
	frame                     point
	// flags are those of the command line that the app has to pass on when it runs the command.
	flags []string
}

func (o options) targeted() bool {
	return o.id != "" || o.name != "" || o.role != "" || o.path != ""
}

func Command() *cobra.Command {
	var o options
	root := &cobra.Command{
		Use: "ui", Short: "Inspect and operate local Kaji desktop windows (macOS)",
		Long:    "Control the local Kaji desktop directly. Run windows, then tree or screenshot. Coordinates are points from the top left of the window, independent of display scale. Use --pid, --window and --channel to disambiguate targets. The app takes screenshots of itself, which needs no permission. Actions need Accessibility, which macOS asks for the Kaji app once and not for this command.",
		Example: "  kaji ui windows --json\n  kaji ui tree --role AXButton\n  kaji ui click --name Settings\n  kaji ui click 120 80\n  kaji ui key cmd+k\n  kaji ui type 'Hello'\n  kaji ui scroll 300 400 --dy=-320\n  kaji ui screenshot view.png",
	}
	root.PersistentFlags().IntVar(&o.pid, "pid", 0, "Kaji process ID")
	root.PersistentFlags().IntVar(&o.window, "window", 0, "Window number from ui windows")
	add := func(use, short string, args cobra.PositionalArgs, selector bool) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: short, Args: args}
		if selector {
			f := cmd.Flags()
			f.StringVar(&o.name, "name", "", "Exact accessible label or title")
			f.StringVar(&o.id, "id", "", "Exact accessibility identifier")
			f.StringVar(&o.role, "role", "", "Accessibility role, for example AXButton")
			f.StringVar(&o.path, "path", "", "Element path from the current tree")
			f.BoolVar(&o.menu, "menu", false, "Search the application menu bar instead of the window")
		}
		cmd.RunE = func(c *cobra.Command, args []string) error {
			c.SilenceUsage = true
			c.SilenceErrors = true
			if cmdutil.FlagHost != "" {
				return errors.New("ui operates on the local desktop only, remove --host")
			}
			if o.pid < 0 || o.window < 0 {
				return errors.New("invalid PID or window number")
			}
			if c.Name() == "window" {
				frame, err := windowArgs(args)
				if err != nil {
					return err
				}
				o.frame = frame
			}
			if o.hold < 0 || o.hold > 30*time.Second || o.timeout < 0 {
				return errors.New("hold must be between 0 and 30s and timeout must be non-negative")
			}
			if c.Name() == "type" || c.Name() == "set" {
				text, err := readText(c.InOrStdin(), args, o.stdin)
				if err != nil {
					return err
				}
				args = []string{text}
			}
			o.flags = passedFlags(c)
			return run(c.Name(), args, o)
		}
		root.AddCommand(cmd)
		return cmd
	}
	add("windows", "List visible Kaji windows in front-to-back order, with the daemon each app uses; panels such as the desktop pet need --window", cobra.NoArgs, false)
	tree := add("tree", "List accessible controls, their bounds and supported actions", cobra.NoArgs, true)
	tree.Flags().BoolVar(&o.values, "values", false, "Include non-password control values")
	wait := add("wait", "Wait for a matching control to appear", cobra.NoArgs, true)
	wait.Flags().DurationVar(&o.timeout, "timeout", 10*time.Second, "Maximum wait")
	wait.Flags().BoolVar(&o.gone, "gone", false, "Wait until the control disappears")
	add("screenshot FILE.png", "Save an image of only the selected window", cobra.ExactArgs(1), false)
	add("focus", "Activate a window or focus a matching control", cobra.NoArgs, true)
	add("window ACTION [X Y]", "Move X Y (screen points), resize W H, minimize, restore, zoom, fullscreen, exit-fullscreen or close", cobra.RangeArgs(1, 3), false)
	add("action ACTION", "Perform an accessibility action such as AXPress or AXShowMenu", cobra.ExactArgs(1), true)
	for _, op := range []string{"type", "set"} {
		help := "Type Unicode text at the caret of the focused control, or at the end of a matching one"
		if op == "set" {
			help = "Replace the value of a matching editable control"
		}
		cmd := add(op+" [TEXT]", help, cobra.MaximumNArgs(1), true)
		cmd.Flags().BoolVar(&o.stdin, "stdin", false, "Read text from standard input")
	}
	key := add("key CHORD...", "Send key combinations in order, e.g. cmd+a backspace shift+tab", cobra.MinimumNArgs(1), true)
	key.Flags().DurationVar(&o.hold, "hold", 0, "Time to hold each key before releasing it")
	click := add("click [X Y]", "Click a control or window point", cobra.MaximumNArgs(2), true)
	click.Flags().StringVar(&o.button, "button", "left", "left, right or middle")
	click.Flags().IntVar(&o.count, "count", 1, "Number of clicks (1 to 3)")
	click.Flags().DurationVar(&o.hold, "hold", 0, "Hold the mouse button for a long press")
	move := add("move [X Y]", "Hover over a control or window point", cobra.MaximumNArgs(2), true)
	drag := add("drag X1 Y1 X2 Y2", "Drag between window points", cobra.ExactArgs(4), false)
	drag.Flags().DurationVar(&o.duration, "duration", 350*time.Millisecond, "Drag duration")
	scroll := add("scroll [X Y]", "Scroll at a control or window point (positive is up or left)", cobra.MaximumNArgs(2), true)
	scroll.Flags().IntVar(&o.dx, "dx", 0, "Horizontal pixel delta")
	scroll.Flags().IntVar(&o.dy, "dy", 0, "Vertical pixel delta")
	for _, cmd := range []*cobra.Command{click, move, drag, scroll} {
		cmd.Flags().StringVar(&o.modifiers, "modifiers", "", "Modifiers held during the gesture, e.g. cmd+shift")
	}
	return root
}

// passedFlags returns the flags that were set, without those that choose the app and window or say where the text comes from.
func passedFlags(c *cobra.Command) []string {
	var out []string
	c.Flags().Visit(func(f *pflag.Flag) {
		switch f.Name {
		case "pid", "window", "app", "channel", "home", "host", "token", "stdin":
		default:
			out = append(out, "--"+f.Name+"="+f.Value.String())
		}
	})
	return out
}

func readText(r io.Reader, args []string, stdin bool) (string, error) {
	if stdin == (len(args) > 0) {
		return "", errors.New("supply either TEXT or --stdin")
	}
	const limit = 65536
	var s string
	if stdin {
		b, err := io.ReadAll(io.LimitReader(r, limit+1))
		if err != nil {
			return "", err
		}
		s = string(b)
	} else {
		s = args[0]
	}
	if len(s) > limit || !utf8.ValidString(s) || strings.IndexByte(s, 0) >= 0 {
		return "", errors.New("expected up to 64 KiB of UTF-8 text without NUL")
	}
	return s, nil
}

type point struct{ X, Y float64 }

func windowArgs(args []string) (point, error) {
	switch args[0] {
	case "move", "resize":
		if len(args) != 3 {
			return point{}, errors.New("window move or resize requires two integers")
		}
		x, errX := strconv.ParseInt(args[1], 10, 32)
		y, errY := strconv.ParseInt(args[2], 10, 32)
		if errX != nil || errY != nil || args[0] == "resize" && (x <= 0 || y <= 0) {
			return point{}, errors.New("expected integer coordinates or positive window dimensions")
		}
		return point{float64(x), float64(y)}, nil
	case "minimize", "restore", "zoom", "fullscreen", "exit-fullscreen", "close":
		if len(args) == 1 {
			return point{}, nil
		}
	}
	return point{}, errors.New("invalid window action or arguments, see kaji ui window --help")
}

type bounds struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

func (b bounds) at(args []string) (point, error) {
	if len(args) != 2 {
		return point{}, errors.New("supply X Y or a control selector")
	}
	x, errX := strconv.ParseFloat(args[0], 64)
	y, errY := strconv.ParseFloat(args[1], 64)
	if errX != nil || errY != nil || math.IsNaN(x) || math.IsNaN(y) || x < 0 || y < 0 || x >= b.Width || y >= b.Height {
		return point{}, fmt.Errorf("point outside %.0f x %.0f window", b.Width, b.Height)
	}
	return point{b.X + x, b.Y + y}, nil
}
