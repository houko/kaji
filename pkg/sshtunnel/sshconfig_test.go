package sshtunnel

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadConfigHostsFollowsIncludeAndSkipsWildcards(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".ssh", "config")
	writeFile(t, cfg, `# personal machines
Include config.d/*.conf
Host build-box devbox
  HostName 10.0.0.5
  User dev
  Port 2222
Host *.internal !secret
  User ops
Host build-box
  User ignored
Host = quoted "with-space-free"
Match host gpu-* exec "true"
  User gpu
Host *
  ServerAliveInterval 30
  Include ~/.ssh/late.conf
`)
	writeFile(t, filepath.Join(home, ".ssh", "config.d", "b.conf"), "Host staging\n  HostName staging.example.com\n")
	writeFile(t, filepath.Join(home, ".ssh", "config.d", "a.conf"), "Host api\n  HostName api.example.com\n  Include nested.conf\n")
	writeFile(t, filepath.Join(home, ".ssh", "late.conf"), "Host late-box\n")

	got, err := ReadConfigHosts(cfg, home)
	if err != nil {
		t.Fatal(err)
	}
	want := []ConfigHost{
		{Alias: "api", HostName: "api.example.com"},
		{Alias: "staging", HostName: "staging.example.com"},
		{Alias: "build-box", HostName: "10.0.0.5", User: "dev", Port: 2222},
		{Alias: "devbox", HostName: "10.0.0.5", User: "dev", Port: 2222},
		{Alias: "quoted"},
		{Alias: "with-space-free"},
		{Alias: "late-box"},
	}
	if !reflect.DeepEqual(got.Hosts, want) {
		t.Fatalf("hosts\n got %+v\nwant %+v", got.Hosts, want)
	}
	var msgs []string
	for _, d := range got.Diagnostics {
		msgs = append(msgs, d.String())
	}
	joined := strings.Join(msgs, "\n")
	for _, want := range []string{
		"~/.ssh/config.d/a.conf:3: Include inside a Host or Match block was not expanded",
		"~/.ssh/config:12: Match blocks are not evaluated",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("diagnostics %q lack %q", joined, want)
		}
	}
	if strings.Contains(joined, home) {
		t.Fatalf("diagnostics leak the home path: %q", joined)
	}
}

func TestReadConfigHostsMissingConfigIsEmpty(t *testing.T) {
	home := t.TempDir()
	got, err := ReadConfigHosts(filepath.Join(home, ".ssh", "config"), home)
	if err != nil || len(got.Hosts) != 0 {
		t.Fatalf("missing config: %+v, %v", got, err)
	}
}

func TestReadConfigHostsStopsIncludeCycles(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".ssh", "config")
	writeFile(t, cfg, "Include config\nHost loop\n")
	got, err := ReadConfigHosts(cfg, home)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Hosts) != 1 || got.Hosts[0].Alias != "loop" {
		t.Fatalf("hosts %+v", got.Hosts)
	}
}

func TestSplitConfigLine(t *testing.T) {
	cases := map[string][]string{
		"Host a b":                 {"host", "a", "b"},
		"  HostName=example.com":   {"hostname", "example.com"},
		`IdentityFile "~/my key"`:  {"identityfile", "~/my key"},
		"User dev # trailing note": {"user", "dev"},
	}
	for in, want := range cases {
		k, args := splitConfigLine(in)
		if got := append([]string{k}, args...); !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: got %q want %q", in, got, want)
		}
	}
	if k, _ := splitConfigLine("# comment"); k != "" {
		t.Fatalf("comment parsed as %q", k)
	}
}
