//go:build !js

package server

import (
	"errors"
	"net"
	"os"
	"path/filepath"

	"github.com/yldm-ai/kaji/packages/daemon/agentworker"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const practiceMarker = ".studio-practice"

func (opts Options) providerRegistry(cfg protocol.DaemonConfig, home string, workers *agentworker.Host) *providers.Registry {
	if opts.StudioPractice {
		return providers.NewPracticeRegistry()
	}
	if workers == nil {
		return providers.NewRegistryWithSessions(cfg, home, nil)
	}
	return providers.NewRegistryWithSessions(cfg, home, workers)
}

// Require a fresh home on first launch. Never enroll a pre-existing daemon by enabling a flag.
func preparePracticeHome(opts Options) error {
	host, _, err := net.SplitHostPort(opts.ListenAddr)
	ip := net.ParseIP(host)
	if err != nil || !ip.IsLoopback() && !(opts.PracticeLAN && ip.IsPrivate()) || !filepath.IsAbs(opts.HomeDir) || len(opts.Providers) != 0 {
		return errors.New("Studio practice requires an absolute, dedicated home, a loopback address (or a private one with PracticeLAN) and no provider overrides")
	}
	if err := os.MkdirAll(opts.HomeDir, 0700); err != nil {
		return err
	}
	marker := filepath.Join(opts.HomeDir, practiceMarker)
	const stamp = "kaji-studio-practice-v1\n"
	if data, err := os.ReadFile(marker); err == nil && string(data) == stamp {
		return nil
	}
	entries, err := os.ReadDir(opts.HomeDir)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return errors.New("Studio practice requires an empty directory or an existing practice home")
	}
	f, err := os.OpenFile(marker, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	if _, err = f.WriteString(stamp); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
