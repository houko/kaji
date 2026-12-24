//go:build unix && !js && !ios && !android

package daemoncmd

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// newerHostSSH stands in for the ssh client and a host that runs kaji 0.1.0.5; the installer itself always fails there.
const newerHostSSH = `#!/bin/sh
cat >/dev/null
case "$*" in
  *"bash -s"*) echo 'ERROR install_failed stub'; exit 1 ;;
esac
cat <<'OUT'
__KAJI_PROBE_UNAME__
Linux x86_64
__KAJI_PROBE_VERSION__
{"version":"0.1.0.5"}
__KAJI_PROBE_SHA256__
__KAJI_PROBE_STATUS__
{"process":{"running":true,"healthy":true},"rpc":{"version":"0.1.0.5"}}
__KAJI_PROBE_BUSY__
{"busy":false}
__KAJI_PROBE_END__
OUT
`

func TestHostInstallReplacesANewerHostOnlyWhenAsked(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(newerHostSSH), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	home, version := cmdutil.FlagHome, server.Version
	cmdutil.FlagHome, server.Version = t.TempDir(), "0.1.0.4"
	t.Cleanup(func() { cmdutil.FlagHome, server.Version = home, version })
	// With a URL the host downloads kaji itself, so the test needs no release for its platform.
	if err := os.WriteFile(filepath.Join(cmdutil.FlagHome, "config.yaml"), []byte("remote_install:\n  url_template: https://dl.example.com/kaji\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want sshtunnel.BootstrapErrorCode
	}{
		{nil, sshtunnel.ErrDaemonNewer},
		{[]string{"--force"}, sshtunnel.ErrDaemonNewer},
		{[]string{"--downgrade"}, sshtunnel.ErrInstallFailed},
	} {
		cmd := newHostInstallCmd()
		cmd.SetArgs(append(tc.args, "build-box"))
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		err := cmd.Execute()
		var be *sshtunnel.BootstrapError
		if !errors.As(err, &be) || be.Code != tc.want {
			t.Errorf("host install %v: %v, want %s", tc.args, err, tc.want)
		}
	}
}
