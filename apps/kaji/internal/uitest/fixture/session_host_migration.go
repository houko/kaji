//go:build !js

package fixture

import (
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/server"
)

func MoveGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if ok, err := tryFastGitInit(dir, args); err != nil {
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	} else if ok {
		return
	}
	fullArgs := make([]string, 0, len(fastGitConfigArgs)+len(args))
	fullArgs = append(fullArgs, fastGitConfigArgs...)
	fullArgs = append(fullArgs, args...)
	cmd := exec.Command("git", fullArgs...)
	cmd.Dir = dir
	cmd.Env = fastGitEnv(false)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// StartMoveDaemons starts the laptop daemon the app connects to and the build server daemon it links to.
func StartMoveDaemons(t *testing.T) (local, remote *server.Daemon) {
	t.Helper()
	localDir, remoteDir := t.TempDir(), t.TempDir()
	var (
		wg        sync.WaitGroup
		localErr  error
		remoteErr error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		local, localErr = server.Start(server.Options{HomeDir: localDir, ListenAddr: "127.0.0.1:0"})
	}()
	go func() {
		defer wg.Done()
		remote, remoteErr = server.Start(server.Options{HomeDir: remoteDir, ListenAddr: "127.0.0.1:0"})
	}()
	wg.Wait()
	if local != nil {
		t.Cleanup(func() { local.Close() })
	}
	if remote != nil {
		t.Cleanup(func() { remote.Close() })
	}
	if localErr != nil {
		t.Fatal(localErr)
	}
	if remoteErr != nil {
		t.Fatal(remoteErr)
	}
	return local, remote
}
