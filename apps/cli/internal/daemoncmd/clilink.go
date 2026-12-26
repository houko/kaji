//go:build !js

package daemoncmd

import (
	"debug/buildinfo"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// cliPackage is the main package of every kaji CLI. The Go linker records it in the binary, so a file is recognized without running it.
const cliPackage = "github.com/yldm-ai/kaji/apps/cli"

// linkCommand is what a user runs to make the kaji command the daemon's build.
const linkCommand = "kaji daemon link-cli"

// errNotKaji means that the kaji command is a program that Kaji must not replace.
var errNotKaji = errors.New("it is not a kaji CLI")

// followDaemon makes the kaji command of this user the build of the daemon that just took over home, this process.
//
// Note: which daemon may do this and what it replaces: see .agents/notes/implemented/bug-fix/2026-12-26-the-kaji-command-is-a-link-to-the-daemons-build.md.
func followDaemon(home, exe string, serviceManaged bool) {
	// A test binary that stands in for the daemon must not become the user's kaji.
	if info, ok := debug.ReadBuildInfo(); !ok || info.Path != cliPackage || runtime.GOOS == "windows" {
		return
	}
	link, err := devrelease.CLILink()
	if err != nil || !ownsCLI(home, link, serviceManaged) {
		return
	}
	switch changed, err := linkCLI(link, exe, false); {
	case err != nil:
		slog.Warn("make the kaji command the build of this daemon", "file", link, "err", err)
	case changed:
		slog.Info("the kaji command is now the build of this daemon", "file", link, "binary", exe)
	}
}

// ownsCLI reports whether the daemon of home decides about the kaji command: the user service, of which there is one, the daemon of the default home, or the one whose build the command already is. Trial daemons and those of other homes leave it alone.
func ownsCLI(home, link string, serviceManaged bool) bool {
	if serviceManaged {
		return true
	}
	if user, err := os.UserHomeDir(); err == nil && filepath.Clean(home) == filepath.Join(user, ".kaji") {
		return true
	}
	target, err := os.Readlink(link)
	if err != nil {
		return false
	}
	store, err := devrelease.DaemonStore(home)
	return err == nil && strings.HasPrefix(target, store.Root+string(filepath.Separator))
}

// linkCLI points link at binary and reports whether that changed anything. It replaces a kaji CLI and a dangling link to one, and nothing else. Without create, a command that is not there stays away.
func linkCLI(link, binary string, create bool) (changed bool, err error) {
	info, err := os.Lstat(link)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if !create {
			return false, nil
		}
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			return false, err
		}
	case err != nil:
		return false, err
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(link)
		if err != nil {
			return false, err
		}
		if target == binary {
			return false, nil
		}
		if _, err := os.Stat(link); errors.Is(err, fs.ErrNotExist) {
			if name := filepath.Base(target); name != "kaji" && name != "kaji-cli" {
				return false, errNotKaji
			}
		} else if !isKajiCLI(link) {
			return false, errNotKaji
		}
	case !isKajiCLI(link):
		return false, errNotKaji
	}
	// Renamed into place, so that the command is there at every moment.
	tmp := fmt.Sprintf("%s.new-%d", link, os.Getpid())
	_ = os.Remove(tmp)
	if err := os.Symlink(binary, tmp); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, link); err != nil {
		_ = os.Remove(tmp)
		return false, err
	}
	return true, nil
}

func isKajiCLI(path string) bool {
	info, err := buildinfo.ReadFile(path)
	return err == nil && info.Path == cliPackage
}

func newDaemonLinkCLICmd() *cobra.Command {
	return &cobra.Command{
		Use:   "link-cli",
		Short: "Make the kaji command in ~/.local/bin the build of the running daemon",
		Long:  "Link ~/.local/bin/kaji to the build that the daemon runs. The daemon that runs as a service does this each time it starts or is updated, when there is a kaji command already.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseRemoteHost("daemon link-cli"); err != nil {
				return err
			}
			if runtime.GOOS == "windows" {
				return errors.New("kaji daemon link-cli works on macOS and Linux only")
			}
			inst, ok, err := control.Find(cmdutil.FlagHome)
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("no daemon runs for this home; start it with `kaji daemon start` or choose another home with --home")
			}
			if inst.Executable == "" || !isKajiCLI(inst.Executable) {
				return fmt.Errorf("the daemon runs from %q, which is not a kaji CLI", inst.Executable)
			}
			link, err := devrelease.CLILink()
			if err != nil {
				return err
			}
			changed, err := linkCLI(link, inst.Executable, true)
			if err != nil {
				return fmt.Errorf("replace %s: %w", link, err)
			}
			cmdutil.PrintOutput(map[string]any{"path": link, "binary": inst.Executable, "version": inst.Version, "changed": changed}, func() {
				fmt.Printf("%s is kaji %s\n", link, inst.Version)
				if first, err := exec.LookPath("kaji"); err != nil {
					fmt.Printf("Add %s to your PATH to use it.\n", filepath.Dir(link))
				} else if first != link {
					fmt.Printf("Your PATH finds %s first; remove that one.\n", first)
				}
			})
			return nil
		},
	}
}

// VersionLine is what `kaji --version` prints. A daemon of another version is named on standard error, so that scripts still read one version.
func VersionLine() string {
	if note := versionNote(cmdutil.FlagHome); note != "" {
		fmt.Fprintln(os.Stderr, note)
	}
	return fmt.Sprintf("kaji %s %s/%s", cliBuild(), runtime.GOOS, runtime.GOARCH)
}

// versionNote says in one line that the running daemon of home has another version and how to change that, or is empty.
func versionNote(home string) string {
	dir, err := config.ResolveHomeDir(home)
	if err != nil {
		return ""
	}
	rec, ok := config.RunningDaemon(dir)
	if !ok || rec.Version == "" || rec.Version == server.Version {
		return ""
	}
	return fmt.Sprintf("The daemon is version %s; `%s` makes this command the same.", rec.Version, linkCommand)
}
