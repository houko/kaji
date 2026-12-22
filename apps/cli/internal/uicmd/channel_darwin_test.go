//go:build darwin && !ios

package uicmd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBundleChannel(t *testing.T) {
	for output, want := range map[string]string{
		`echo '{"version":"1","channel":"release"}'`: "release",
		`echo '{"version":"1","channel":"dev"}'`:     "dev",
		// A build that predates the channel falls back to its signature, and this bundle has none.
		`echo '{"version":"0.1.0"}'`: "dev",
		`exit 1`:                     "dev",
	} {
		bundle := filepath.Join(t.TempDir(), "Kaji.app")
		dir := filepath.Join(bundle, "Contents", "MacOS")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "kaji-cli"), []byte("#!/bin/sh\n"+output+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := bundleChannel(bundle); got != want {
			t.Errorf("%s: channel %q, want %q", output, got, want)
		}
	}
}

func TestSignatureChannel(t *testing.T) {
	for details, want := range map[string]string{
		"Signature size=9000\nAuthority=Developer ID Application: Example (ABCDE12345)\nAuthority=Apple Root CA\n": "release",
		"Authority=Apple Development: Example (ABCDE12345)\n":                                                      "dev",
		"Signature=adhoc\nTeamIdentifier=not set\n":                                                                "dev",
		"": "dev",
	} {
		if got := signatureChannel(details); got != want {
			t.Errorf("signatureChannel(%q) = %q, want %q", details, got, want)
		}
	}
}

func TestWithChannel(t *testing.T) {
	wins := []window{{PID: 1, Window: 11}, {PID: 2, Window: 21}, {PID: 2, Window: 22}}
	reads := 0
	read := func(w window) string {
		reads++
		return map[int]string{1: "release", 2: "dev"}[w.PID]
	}
	if got := withChannel(wins, "", read); len(got) != 3 || got[0].Channel != "release" || got[2].Channel != "dev" || reads != 2 {
		t.Fatalf("all windows = %+v after %d reads", got, reads)
	}
	if got := withChannel(wins, "dev", read); len(got) != 2 || got[0].Window != 21 || got[1].Window != 22 {
		t.Fatalf("dev windows = %+v", got)
	}
}
