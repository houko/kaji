//go:build !js

package secrets

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// The key file appears with its key in it, so whoever reads it at the same time, or after a crash, never finds it empty, and all get the same key.
func TestKeyFileIsNeverSeenWithoutItsKey(t *testing.T) {
	for range 200 {
		dir := t.TempDir()
		path := filepath.Join(dir, KeyFileName)
		keys, errs := make([][]byte, 8), make([]error, 8)
		var wg sync.WaitGroup
		for i := range keys {
			wg.Go(func() { keys[i], errs[i] = loadOrCreateKey(path) })
		}
		wg.Wait()
		for i := range keys {
			if errs[i] != nil {
				t.Fatal(errs[i])
			}
			if !bytes.Equal(keys[i], keys[0]) {
				t.Fatal("two readers got different keys")
			}
		}
		if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
			t.Fatalf("files left: %v, %v", files, err)
		}
	}
}

// A new key would make every stored secret unreadable, so an empty file is reported and stays.
func TestEmptyKeyFileIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), KeyFileName)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrCreateKey(path); err == nil || !strings.Contains(err.Error(), "is empty; put back a copy of it") {
		t.Fatalf("empty key file: %v", err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() != 0 {
		t.Fatalf("the empty key file was replaced: %v, %v", info, err)
	}
}
