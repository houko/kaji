//go:build !js && !ios && !android

package service

import (
	"encoding/json"
	"encoding/xml"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/control"
)

// HostHome returns the Kaji home whose daemon stands for this computer, and whether that daemon runs. The desktop app shows it unless the user chose the app's own home, and the CLI uses it when nobody named a home, so that both show the same sessions: the home of the installed user service, else the default one. A daemon that runs in the default home wins over a service that is down.
func HostHome() (home string, running bool) {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	def := filepath.Join(userHome, ".kaji")
	home = InstalledHome()
	if home == "" {
		home = def
	}
	if control.Alive(home) {
		return home, true
	}
	if home != def && control.Alive(def) {
		return def, true
	}
	return home, false
}

// InstalledHome returns the Kaji home that the installed user service runs its daemon with, or "" when no service is installed or its definition names none.
func InstalledHome() string {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	path := FilePath(runtime.GOOS, userHome)
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return definedHome(runtime.GOOS, b)
}

// definedHome reads the --home argument of a service definition that RenderPlist or RenderUnit wrote.
func definedHome(goos string, definition []byte) string {
	var args []string
	if goos == "darwin" {
		var job struct {
			Args []string `xml:"dict>array>string"`
		}
		if xml.Unmarshal(definition, &job) != nil {
			return ""
		}
		args = job.Args
	} else {
		for line := range strings.Lines(string(definition)) {
			if cmd, ok := strings.CutPrefix(strings.TrimSpace(line), "ExecStart="); ok {
				args = splitSystemd(cmd)
			}
		}
	}
	for i, a := range args {
		if a == "--home" && i+1 < len(args) && filepath.IsAbs(args[i+1]) {
			return filepath.Clean(args[i+1])
		}
	}
	return ""
}

// splitSystemd splits an ExecStart command into its arguments, undoing systemdQuote.
func splitSystemd(cmd string) []string {
	var args []string
	var b strings.Builder
	quoted, inWord := false, false
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case c == '"':
			quoted, inWord = !quoted, true
			continue
		case (c == ' ' || c == '\t') && !quoted:
			if inWord {
				args = append(args, b.String())
				b.Reset()
				inWord = false
			}
			continue
		case i+1 < len(cmd) && (c == '\\' || (c == '$' || c == '%') && cmd[i+1] == c):
			i++
			c = cmd[i]
		}
		b.WriteByte(c)
		inWord = true
	}
	if inWord {
		args = append(args, b.String())
	}
	return args
}

// shownHomeFile, in an app's own home, names the home whose daemon the app shows instead.
const shownHomeFile = "shown-home.json"

type shownHome struct {
	PID  int    `json:"pid"`
	Home string `json:"home"`
}

// PublishShownHome records that the desktop app pid, whose own home is own, shows the daemon of home; "" that it shows its own.
func PublishShownHome(own string, pid int, home string) error {
	path := filepath.Join(own, shownHomeFile)
	if home == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(shownHome{PID: pid, Home: home})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(own, 0o700); err != nil {
		return err
	}
	return config.WriteFileAtomic(path, b, 0o600)
}

// ShownHome returns the home whose daemon the desktop app pid shows: own, unless the app published another one.
func ShownHome(own string, pid int) string {
	b, err := os.ReadFile(filepath.Join(own, shownHomeFile))
	if err != nil {
		return own
	}
	var rec shownHome
	if json.Unmarshal(b, &rec) != nil || rec.PID != pid || rec.Home == "" {
		return own
	}
	return rec.Home
}
