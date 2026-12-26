//go:build !js

package server_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStorageUsageAndTidy(t *testing.T) {
	home := t.TempDir()
	for path, size := range map[string]int{
		"projects/host/repo/file":         3 << 20,
		"daemon-builds/versions/1/kaji":   2 << 20,
		"backups/kaji-old-manual.db":      1 << 20,
		"backups/before-import/config":    1 << 10,
		"models/local-speech/small/model": 1 << 19,
		"something-new":                   1 << 18,
	} {
		path = filepath.Join(home, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if !cl.ServerInfo().Features.Storage {
		t.Fatal("the daemon does not say that it can measure its storage")
	}
	check := func(usage protocol.StorageUsage) {
		t.Helper()
		sizes := map[protocol.StorageKind]int64{}
		var total int64
		for i, item := range usage.Items {
			sizes[item.Kind] = item.Bytes
			total += item.Bytes
			if i > 0 && item.Bytes > usage.Items[i-1].Bytes {
				t.Errorf("not the largest first: %+v", usage.Items)
			}
		}
		for kind, least := range map[protocol.StorageKind]int64{
			protocol.StorageProjects: 3 << 20,
			protocol.StorageVersions: 2 << 20,
			protocol.StorageCopies:   1<<20 + 1<<10,
			protocol.StorageModels:   1 << 19,
			protocol.StorageOther:    1 << 18,
			protocol.StorageDatabase: 1,
		} {
			if sizes[kind] < least {
				t.Errorf("%s takes %d, want at least %d", kind, sizes[kind], least)
			}
		}
		if total != usage.Total || usage.Free == 0 || usage.Partial {
			t.Errorf("usage: %+v", usage)
		}
	}
	usage, err := cl.StorageUsage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	check(usage)
	tidied, err := cl.TidyStorage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	check(tidied.Usage)
	if tidied.Usage.Unused > 64<<10 || tidied.Freed <= 0 {
		t.Fatalf("tidied: %+v", tidied)
	}
}
