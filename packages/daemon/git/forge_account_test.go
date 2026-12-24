//go:build !js

package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeGH puts a gh on PATH, whose calls the fake CLI answers.
func fakeGH(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"gh", "gh.exe"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestForgeInfoSaysWhetherGitHubIsSignedIn(t *testing.T) {
	noToken := errors.New("gh auth token --hostname github.com: no oauth token found for github.com")
	for _, c := range []struct {
		name string
		resp map[string]string
		fail map[string]error
		want string
	}{
		{"signed in", map[string]string{"gh auth token": "gho_secret\n"}, nil, "true"},
		{"signed out", nil, map[string]error{"gh auth token": noToken}, "false"},
		{"an old gh", nil, map[string]error{"gh auth token": errors.New(`gh auth token: unknown command "token" for "gh auth"`)}, "unknown"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fakeGH(t)
			repo, _ := newForgeRepo(t, "https://github.com/acme/rocket.git", "feature/boost")
			f := installFakeForgeCLI(t, c.resp, c.fail)
			svc := NewService()
			for range 2 {
				info := svc.ForgeInfo(context.Background(), repo)
				if info == nil || !info.CLIInstalled {
					t.Fatalf("forge = %+v", info)
				}
				got := "unknown"
				if info.SignedIn != nil {
					got = map[bool]string{true: "true", false: "false"}[*info.SignedIn]
				}
				if got != c.want {
					t.Fatalf("signed in = %s, want %s", got, c.want)
				}
			}
			if n := len(slices.DeleteFunc(slices.Clone(f.calls), func(s string) bool { return !strings.HasPrefix(s, "gh auth token") })); n != 1 {
				t.Fatalf("gh was asked %d times for two readings in a row", n)
			}
		})
	}
}

func TestGitHubAccounts(t *testing.T) {
	fakeGH(t)
	dir := t.TempDir()
	t.Setenv("GH_CONFIG_DIR", dir)
	installFakeForgeCLI(t, map[string]string{"gh auth token --hostname ghe.example.com": "token"}, map[string]error{"gh auth token --hostname github.com": errors.New("no oauth token found for github.com")})
	accounts := func() string {
		t.Helper()
		got, err := NewService().GitHubAccounts(context.Background())
		if err != nil || !got.CLIInstalled {
			t.Fatalf("accounts = %+v, %v", got, err)
		}
		var out []string
		for _, a := range got.Accounts {
			state := "out"
			if a.SignedIn != nil && *a.SignedIn {
				state = "in"
			}
			out = append(out, a.Host+" "+state)
		}
		return strings.Join(out, ", ")
	}
	if got := accounts(); got != "github.com out" {
		t.Fatalf("without a hosts file: %s", got)
	}
	hosts := filepath.Join(dir, "hosts.yml")
	if err := os.WriteFile(hosts, []byte("ghe.example.com:\n    user: mira\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := accounts(); got != "ghe.example.com in, github.com out" {
		t.Fatalf("with an enterprise host: %s", got)
	}
	if err := os.WriteFile(hosts, []byte("oauth_token: [gho_secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewService().GitHubAccounts(context.Background()); err == nil || strings.Contains(err.Error(), "gho_secret") {
		t.Fatalf("err = %v, want one without the file's content", err)
	}
}

func TestSignInCommandNamesOtherHosts(t *testing.T) {
	for host, want := range map[string]string{"github.com": "gh auth login", "ghe.example.com": "gh auth login --hostname ghe.example.com"} {
		if got := protocol.LookupForgeDefinition("github").SignInCommandFor(host); got != want {
			t.Errorf("%s: %q, want %q", host, got, want)
		}
	}
}
