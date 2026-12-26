//go:build !js && !ios && !android

package state

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/localdaemon"
)

// DaemonServiceStatus describes the user service that can run the local daemon (Cindy apps/host plist and systemd unit).
type DaemonServiceStatus struct {
	// Supported is false without launchd/systemd or without a bundled CLI for the service to run.
	Supported bool   `json:"supported"`
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Manager   string `json:"manager,omitempty"` // "launchd" | "systemd"
	// Elsewhere marks a service that runs the daemon of another home than the app's own. A user has one service, so the app must neither replace nor remove that one.
	Elsewhere bool `json:"-"`
}

func runBundledServiceCLI(ctx context.Context, args ...string) (DaemonServiceStatus, error) {
	cli := localdaemon.BundledCLI()
	if cli == "" {
		return DaemonServiceStatus{}, errors.New("bundled CLI not available")
	}
	cmd := exec.CommandContext(ctx, cli, args...)
	// Strip KAJI_HOST so --home and local daemon discovery never conflict with a user's remote host env var.
	env := make([]string, 0, len(os.Environ()))
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "KAJI_HOST=") {
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return DaemonServiceStatus{}, errors.New(msg)
	}
	var st DaemonServiceStatus
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &st); err != nil {
		return DaemonServiceStatus{}, err
	}
	return st, nil
}

func readDaemonServiceStatus() DaemonServiceStatus {
	if localdaemon.BundledCLI() == "" {
		return DaemonServiceStatus{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := runBundledServiceCLI(ctx, "daemon", "service", "status", "--json")
	if err != nil {
		return DaemonServiceStatus{}
	}
	return st
}

// RefreshDaemonService reads whether the local daemon runs as a user service.
func (s *AppState) RefreshDaemonService() {
	go func() {
		st := readDaemonServiceStatus()
		st.Elsewhere = localdaemon.ServiceElsewhere(s.opts.LocalHomeDir)
		s.Scope.Post(func() { s.Lifecycle.Service.Set(st) })
	}()
}

// SetDaemonService hands the local daemon to a launchd/systemd user service, or back to the app: the running daemon stops with its terminals kept, the other side starts it and adopts them, and the app reconnects.
func (s *AppState) SetDaemonService(on bool) {
	lc := s.Lifecycle
	if lc.Busy.GetUntracked() != "" || localdaemon.ServiceElsewhere(s.opts.LocalHomeDir) {
		return
	}
	lc.Busy.Set("service")
	local := s.ActiveHostID.GetUntracked() == "local"
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		var args []string
		if on {
			args = []string{"daemon", "service", "install", "--json", "--takeover"}
			if s.opts.LocalHomeDir != "" {
				args = append(args, "--home", s.opts.LocalHomeDir)
			}
			if s.opts.LocalListenAddr != "" {
				args = append(args, "--listen", s.opts.LocalListenAddr)
			}
		} else {
			args = []string{"daemon", "service", "uninstall", "--json", "--wait"}
			if s.opts.LocalHomeDir != "" {
				args = append(args, "--home", s.opts.LocalHomeDir)
			}
		}
		st, err := runBundledServiceCLI(ctx, args...)
		if err != nil {
			st = readDaemonServiceStatus()
		}
		if err == nil {
			s.mu.Lock()
			s.localDaemon = nil
			s.mu.Unlock()
		}
		s.Scope.Post(func() {
			lc.Service.Set(st)
			lc.Busy.Set("")
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			if local {
				s.StartLocalDaemon()
			}
		})
	}()
}
