//go:build !js

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIDaemonDataFile(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	from, to := t.TempDir(), t.TempDir()
	dir := t.TempDir()
	file, password := filepath.Join(dir, "kaji.age"), filepath.Join(dir, "password")
	if err := os.WriteFile(password, []byte("a long password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// projects starts the daemon of home, adds a project when one is named, and runs while before it stops.
	projects := func(home, add string, while func()) string {
		t.Helper()
		d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
		if err := cl.Connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		defer cl.Close()
		if add != "" {
			if _, err := cl.CreateProject(context.Background(), protocol.CreateProjectRequest{Path: t.TempDir(), Name: add}); err != nil {
				t.Fatal(err)
			}
		}
		if while != nil {
			while()
		}
		list, err := cl.ListProjects(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, p := range list {
			names = append(names, p.Name)
		}
		return strings.Join(names, " ")
	}
	run := func(home string, args ...string) (string, error) {
		return runCLI(t, append([]string{"--home", home, "daemon"}, args...)...)
	}
	projects(from, "one", func() {
		if out, err := run(from, "export", file, "--password-file", password); err != nil {
			t.Fatalf("export: %v\n%s", err, out)
		}
	})
	if out, err := run(from, "export", file, "--password-file", password); err == nil || !strings.Contains(err.Error(), "exists") {
		t.Fatalf("export over a file: %v\n%s", err, out)
	}
	projects(to, "two", func() {
		if out, err := run(to, "import", file, "--password-file", password, "--yes"); err == nil || !strings.Contains(err.Error(), "kaji daemon stop") {
			t.Fatalf("import under a running daemon: %v\n%s", err, out)
		}
	})
	if out, err := run(to, "import", file, "--password-file", password, "--yes"); err != nil || !strings.Contains(out, "Imported") {
		t.Fatalf("import: %v\n%s", err, out)
	}
	if got := projects(to, "", nil); got != "one" {
		t.Fatalf("projects after the import = %q", got)
	}
	if out, err := run(to, "import", "--undo", "--yes"); err != nil {
		t.Fatalf("undo: %v\n%s", err, out)
	}
	if got := projects(to, "", nil); got != "two" {
		t.Fatalf("projects after the undo = %q", got)
	}
}
