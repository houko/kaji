//go:build !js

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCLIGC(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("TMP", os.Getenv("TMPDIR"))
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", GCBuildCaches: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	install := func(name string, hours int) string {
		t.Helper()
		dir := filepath.Join(home, "daemon-builds", "versions", name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-time.Duration(hours) * time.Hour)
		bin := filepath.Join(dir, "kaji-cli")
		if err := os.WriteFile(bin, make([]byte, 2048), 0o700); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{bin, dir} {
			if err := os.Chtimes(path, at, at); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	newest, previous, old := install("newest", 48), install("previous", 60), install("old", 72)
	gc := func(args ...string) string {
		t.Helper()
		out, err := runCLI(t, append([]string{"--host", d.Addr()}, args...)...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return out
	}
	if out := gc("gc", "--dry-run"); !strings.Contains(out, old) || !strings.Contains(out, "Would free 2.0 KB") || !strings.Contains(out, "Nothing was removed") {
		t.Fatalf("dry run:\n%s", out)
	}
	for _, dir := range []string{newest, previous, old} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("a dry run removed something: %v", err)
		}
	}
	if out := gc("daemon", "status"); !strings.Contains(out, "nothing freed yet") {
		t.Fatalf("status before:\n%s", out)
	}
	var rep protocol.GCReport
	if err := json.Unmarshal([]byte(gc("-o", "json", "gc")), &rep); err != nil || rep.DryRun || rep.FreedBytes != 2048 || len(rep.Items) != 1 {
		t.Fatalf("report = %+v, %v", rep, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the old build is still there: %v", err)
	}
	for _, dir := range []string{newest, previous} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("one of the two newest builds is gone: %v", err)
		}
	}
	if out := gc("daemon", "status"); !strings.Contains(out, "Cleanup:  freed 2.0 KB") {
		t.Fatalf("status after:\n%s", out)
	}
}
