//go:build !js

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIDaemonBackup(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	home := t.TempDir()
	runJSON := func(out any, args ...string) {
		t.Helper()
		text, err := runCLI(t, append([]string{"--home", home, "-o", "json", "daemon", "backup"}, args...)...)
		if err != nil {
			t.Fatalf("backup %v: %v\n%s", args, err, text)
		}
		if err := json.Unmarshal([]byte(text), out); err != nil {
			t.Fatalf("backup %v: %v\n%s", args, err, text)
		}
	}
	projects := func(add string) []string {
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
			// A running daemon keeps its database: copies can be made, but not restored.
			var made store.Copy
			runJSON(&made, "create")
			if out, err := runCLI(t, "--home", home, "daemon", "backup", "restore", made.Name, "--yes"); err == nil || !strings.Contains(err.Error(), "kaji daemon stop") {
				t.Fatalf("restore under a running daemon: %v\n%s", err, out)
			}
		}
		list, err := cl.ListProjects(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, p := range list {
			names = append(names, p.Name)
		}
		return names
	}
	var copies []store.Copy
	runJSON(&copies, "list")
	if len(copies) != 0 {
		t.Fatalf("copies of a new home: %+v", copies)
	}
	projects("one")
	if got := projects("two"); len(got) != 2 {
		t.Fatalf("projects = %v", got)
	}
	runJSON(&copies, "list")
	if len(copies) != 2 || copies[0].Reason != "manual" {
		t.Fatalf("copies = %+v", copies)
	}
	var restored struct{ Replaced string }
	runJSON(&restored, "restore", copies[0].Name, "--yes")
	if got := projects(""); len(got) != 1 || got[0] != "one" {
		t.Fatalf("projects after the restore = %v", got)
	}
	runJSON(&restored, "restore", restored.Replaced, "--yes")
	if got := projects(""); len(got) != 2 {
		t.Fatalf("projects after undoing it = %v", got)
	}
}

func TestCLISessionExport(t *testing.T) {
	f := newConversationFixture(t)
	id := f.run("--cwd", t.TempDir(), "first prompt")
	f.ok(nil, "send", id, "second prompt")
	md, err := runCLI(t, "--host", f.d.Addr(), "session", "export", id)
	if err != nil || !strings.HasPrefix(md, "# ") || strings.Count(md, "## User") != 2 || !strings.Contains(md, "second prompt") || !strings.Contains(md, "## Assistant") {
		t.Fatalf("markdown: %v\n%s", err, md)
	}
	var got struct {
		Session protocol.SessionSnapshot
		Rows    []protocol.TimelineRow
	}
	f.ok(&got, "session", "export", id)
	if got.Session.ID != id || len(got.Rows) < 4 {
		t.Fatalf("json: session %q, %d rows", got.Session.ID, len(got.Rows))
	}
}
