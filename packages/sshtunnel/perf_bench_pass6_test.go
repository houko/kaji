//go:build !js && !ios && !android

package sshtunnel

import (
	"strings"
	"testing"

	"mvdan.cc/sh/v3/syntax"
)

func TestInstallCommandPOSIXParity(t *testing.T) {
	samples := [][]string{
		{"rollout-0.2.0.170", "48291042", "abc123", "installed", "--soak", "30s"},
		{"", "~user", "hello world", "a'b\"c", "$HOME", "a;b", "a/b:c@d+e,f%g", "safe_word-1.2"},
	}
	for _, args := range samples {
		got, err := installCommand(args)
		if err != nil {
			t.Fatal(err)
		}
		parts := []string{"bash", "-s", "--"}
		for _, a := range args {
			q, err := syntax.Quote(a, syntax.LangPOSIX)
			if err != nil {
				t.Fatal(err)
			}
			parts = append(parts, q)
		}
		want := strings.Join(parts, " ")
		if got != want {
			t.Fatalf("installCommand(%q) =\n  %q\nwant:\n  %q", args, got, want)
		}
	}
}

func BenchmarkInstallCommand(b *testing.B) {
	args := []string{
		"rollout-0.2.0.170",
		"48291042",
		"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		"installed",
		"rollout",
		"apply",
		"--build-version", "0.2.0.170",
		"--commit", "9bed1164d",
		"--soak", "30s",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cmd, err := installCommand(args)
		if err != nil || cmd == "" {
			b.Fatalf("installCommand failed: %v", err)
		}
	}
}

func BenchmarkParseProbeOutput(b *testing.B) {
	sample := "Welcome to Ubuntu 24.04 LTS\nLast login: Sat Dec 26 09:00:00 2026\n" +
		probeUname + "\nLinux x86_64\n" +
		probeVersion + "\n{\"version\":\"0.2.0.170\"}\n\n" +
		probeSHA + "\n0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n" +
		probeStatus + "\n{\"process\":{\"running\":true,\"healthy\":true,\"serviceManaged\":true},\"rpc\":{\"version\":\"0.2.0.170\",\"runningSessions\":2,\"terminals\":1}}\n\n" +
		probeBusy + "\n{\"busy\":false}\n\n" +
		probeEnd + "\n"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r, err := ParseProbeOutput(sample)
		if err != nil || !r.Installed {
			b.Fatalf("ParseProbeOutput failed: r=%+v err=%v", r, err)
		}
	}
}
