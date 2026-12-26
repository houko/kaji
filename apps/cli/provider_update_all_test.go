//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// writeFakeOMP puts an agent into dir that is at 1.0.0 and knows of 2.0.0. Its updater fails when broken is set.
func writeFakeOMP(t *testing.T, dir string, broken bool) string {
	t.Helper()
	update := `echo 2.0.0 > "$here/version"`
	if broken {
		update = `echo "no space left"; exit 3`
	}
	script := "#!/bin/sh\nhere=$(dirname \"$0\")\nv=$(cat \"$here/version\")\ncase \"$*\" in\n\"--version\") echo \"omp $v\" ;;\n\"update --check\") if [ \"$v\" = 2.0.0 ]; then echo \"Already up to date\"; else echo \"New version available: 2.0.0\"; fi ;;\n\"update\") " + update + " ;;\n*) exit 1 ;;\nesac\n"
	path := filepath.Join(dir, "omp")
	for name, text := range map[string]string{path: script, filepath.Join(dir, "version"): "1.0.0\n"} {
		if err := os.WriteFile(name, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestCLIProviderUpdateAll(t *testing.T) {
	good, bad := writeFakeOMP(t, t.TempDir(), false), writeFakeOMP(t, t.TempDir(), true)
	// Only the fakes are installed.
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	d := startCLIDaemon(t)
	cfg, err := d.cl.GetDaemonConfig(d.ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Providers = map[string]protocol.ProviderUserConf{
		"omp":     {BinaryPath: good},
		"omp-lab": {Extends: "omp", Label: "Lab", BinaryPath: bad},
	}
	if _, err := d.cl.SetDaemonConfig(d.ctx, cfg); err != nil {
		t.Fatal(err)
	}
	out, err := runCLI(t, "--host", d.Addr(), "provider", "update", "--all")
	if err == nil || !strings.Contains(err.Error(), "omp-lab") {
		t.Errorf("the failed update is not told: %v", err)
	}
	if !strings.Contains(out, "omp is now") || !strings.Contains(out, "2.0.0") {
		t.Errorf("output = %s", out)
	}
	cfg.Providers = map[string]protocol.ProviderUserConf{"omp": {BinaryPath: good}}
	if _, err := d.cl.SetDaemonConfig(d.ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if out, err := runCLI(t, "--host", d.Addr(), "provider", "update", "--all"); err != nil || !strings.Contains(out, "up to date") {
		t.Errorf("a second run: %s, %v", out, err)
	}
}
