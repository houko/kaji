//go:build !js && !ios && !android && !windows

package sshtunnel

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A host connected to for the first time leaves ssh's notice about its key in the output, which is not why a connection ended.
func TestProxyFailureLeavesOutTheRecordedKey(t *testing.T) {
	const notice = "Warning: Permanently added 'box' (ED25519) to the list of known hosts."
	for name, tt := range map[string]struct{ stderr, want string }{
		"only the notice":     {notice, "ssh exited"},
		"a reason follows it": {notice + "\r\nchannel 0: open failed: connect failed: Connection refused", "channel 0: open failed: connect failed: Connection refused"},
		"not writable":        {"Failed to add the host to the list of known hosts (/home/dev/.ssh/known_hosts).", "ssh exited"},
	} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			out := filepath.Join(bin, "stderr")
			if err := os.WriteFile(out, []byte(tt.stderr+"\r\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\ncat '"+out+"' >&2\nexit 255\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			p, err := Start(Target{Host: "box"})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			conn, err := net.Dial("tcp", p.ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_, _ = io.Copy(io.Discard, conn)
			for deadline := time.Now().Add(5 * time.Second); p.FailureDetail() == "" && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
			if got := p.FailureDetail(); !strings.HasPrefix(got, tt.want) {
				t.Fatalf("failure = %q, want %q", got, tt.want)
			}
		})
	}
}
