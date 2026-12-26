//go:build !js

package cloud

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestToolchainHasTheLayersOfTheProtocol(t *testing.T) {
	if want := `LAYERS="base ` + strings.Join(protocol.CloudLayers, " ") + `"`; !strings.Contains(toolchain, want) {
		t.Fatalf("toolchain.sh lacks %s", want)
	}
}

func shell(t *testing.T, script string, env ...string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("nodes run Linux")
	}
	cmd := exec.CommandContext(t.Context(), "sh", "-s")
	cmd.Stdin = strings.NewReader(script)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return string(out)
}

// TestOnNode: a command that reads its input must not swallow what follows it, and the file is private and gone afterwards.
func TestOnNode(t *testing.T) {
	content := "it's \"$HOME\"\nKAJI_FILE\n"
	out := shell(t, onNode(content, `cat "$f"; ls -l "$f" | cut -c 1-10; cat </dev/null; echo "$f"`))
	rest, ok := strings.CutPrefix(out, content+"-rw-------\n")
	if !ok {
		t.Fatalf("out = %q", out)
	}
	if _, err := os.Stat(strings.TrimSpace(rest)); !os.IsNotExist(err) {
		t.Fatalf("the file is left behind: %v", err)
	}
}

// TestGitSSH: GitHub knows a deploy key for one repository only, so Git has to use the right one.
func TestGitSSH(t *testing.T) {
	home := t.TempDir()
	keys := filepath.Join(home, ".config", "kaji-node", "keys")
	if err := os.MkdirAll(keys, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"acme+app", "acme+app.pub", "acme+lib"} {
		if err := os.WriteFile(filepath.Join(keys, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bin := t.TempDir()
	for name, body := range map[string]string{"ssh": "#!/bin/sh\necho \"$2\"\n", "git-ssh": gitSSH} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for command, want := range map[string]string{
		`git-ssh git@github.com "git-upload-pack 'acme/lib.git'"`:                "acme+lib",
		`git-ssh -o SendEnv=X git@github.com "git-receive-pack '/Acme/App.git'"`: "acme+app",
		`git-ssh git@github.com "git-upload-pack 'acme/other.git'"`:              "acme+app",
	} {
		if got := strings.TrimSpace(shell(t, command+"\n", "HOME="+home, "PATH="+bin+":"+os.Getenv("PATH"))); got != filepath.Join(keys, want) {
			t.Errorf("%s uses %q, want %s", command, got, want)
		}
	}
}
