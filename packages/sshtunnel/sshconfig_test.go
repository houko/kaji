package sshtunnel

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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
	// Without an ssh client the aliases are still listed, unresolved.
	t.Setenv("PATH", t.TempDir())
	home := t.TempDir()
	cfg := filepath.Join(home, ".ssh", "config")
	writeFile(t, cfg, `# personal machines
Include config.d/*.conf
Host build-box devbox
  HostName 10.0.0.5
Host *.internal !secret
  User ops
Host build-box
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
	want := []ConfigHost{{Alias: "api"}, {Alias: "staging"}, {Alias: "build-box"}, {Alias: "devbox"}, {Alias: "quoted"}, {Alias: "with-space-free"}, {Alias: "late-box"}}
	if !reflect.DeepEqual(got.Hosts, want) {
		t.Fatalf("hosts\n got %+v\nwant %+v", got.Hosts, want)
	}
	if len(got.Diagnostics) != 1 || got.Diagnostics[0].String() != "~/.ssh/config.d/a.conf:3: Include inside a Host or Match block was not expanded" {
		t.Fatalf("diagnostics %v", got.Diagnostics)
	}
}

func TestReadConfigHostsResolvesThroughSSH(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("ssh not installed")
	}
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	extra := filepath.Join(dir, "extra.conf")
	writeFile(t, extra, "Host extra\n  HostName extra.example.com\n")
	writeFile(t, cfg, `Include `+extra+`
Host build-box devbox
  HostName 10.0.0.5
  User dev
  Port 2222
Host *.internal
  User ops
  Port 2200
Host db.internal
Host plain
Match host gpu-box
  HostName gpu.example.com
Host gpu-box
Host *
  User fallback
`)
	got, err := ReadConfigHosts(cfg, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []ConfigHost{
		{Alias: "extra", HostName: "extra.example.com", User: "fallback"},
		{Alias: "build-box", HostName: "10.0.0.5", User: "dev", Port: 2222},
		{Alias: "devbox", HostName: "10.0.0.5", User: "dev", Port: 2222},
		{Alias: "db.internal", User: "ops", Port: 2200},
		{Alias: "plain", User: "fallback"},
		{Alias: "gpu-box", HostName: "gpu.example.com", User: "fallback"},
	}
	if !reflect.DeepEqual(got.Hosts, want) {
		t.Fatalf("hosts\n got %+v\nwant %+v", got.Hosts, want)
	}
}

func TestParseSSHG(t *testing.T) {
	out := "host build-box\nuser dev\nhostname 10.0.0.5\nport 2222\naddressfamily any\nidentityfile ~/.ssh/id_ed25519\nport not-a-number\n"
	if got, want := parseSSHG([]byte(out)), (ConfigHost{HostName: "10.0.0.5", User: "dev", Port: 2222}); got != want {
		t.Fatalf("parseSSHG = %+v, want %+v", got, want)
	}
	if got := parseSSHG(nil); got != (ConfigHost{}) {
		t.Fatalf("empty output = %+v", got)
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
	t.Setenv("PATH", t.TempDir())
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

func TestReadConfigHostsCacheInvalidatesOnEdit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	home := t.TempDir()
	cfg := filepath.Join(home, ".ssh", "config")
	inc := filepath.Join(home, ".ssh", "config.d", "a.conf")
	writeFile(t, cfg, "Include config.d/*.conf\nHost box1\n")
	writeFile(t, inc, "Host inc1\n")

	first, err := ReadConfigHosts(cfg, home)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Hosts) != 2 {
		t.Fatalf("expected 2 hosts, got %+v", first.Hosts)
	}
	// Mutating returned slice must not corrupt cached entry.
	first.Hosts[0].Alias = "mutated"
	cached, err := ReadConfigHosts(cfg, home)
	if err != nil {
		t.Fatal(err)
	}
	if cached.Hosts[0].Alias == "mutated" {
		t.Fatal("cache leaked mutable slice")
	}
	// Adding a host to the included file must invalidate the cache.
	writeFile(t, inc, "Host inc1 inc2\n")
	updated, err := ReadConfigHosts(cfg, home)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Hosts) != 3 {
		t.Fatalf("expected 3 hosts after edit, got %+v", updated.Hosts)
	}
}
