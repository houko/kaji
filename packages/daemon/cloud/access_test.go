//go:build !js

package cloud

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeCLI answers like the everyapi and gh CLIs, whose keys it holds by ID.
type fakeCLI struct {
	keys  map[string]string
	calls []string
	err   error
}

func (f *fakeCLI) run(_ context.Context, name string, args ...string) (string, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	if f.err != nil {
		return "", f.err
	}
	switch {
	case strings.HasPrefix(line, "everyapi token list"):
		out := fmt.Sprintf("%d token(s):\n", len(f.keys))
		for id, title := range f.keys {
			out += "  [#" + id + "] " + title + " — enabled, group=auto\n"
		}
		return out + "\nFull keys with 'everyapi token key <id>'.\n", nil
	case strings.HasPrefix(line, "everyapi token create --name "):
		f.keys["900"] = args[3]
		return "Token created.\n", nil
	case strings.HasPrefix(line, "everyapi token key "):
		return "sk-everyapi-" + args[2] + "\n", nil
	case strings.HasPrefix(line, "everyapi token revoke "):
		delete(f.keys, args[2])
	case strings.HasPrefix(line, "gh api --paginate"):
		out := ""
		for id, title := range f.keys {
			out += id + "\t" + title + "\n"
		}
		return out, nil
	case strings.HasPrefix(line, "gh api -X DELETE"):
		delete(f.keys, filepath.Base(args[3]))
	}
	return "", nil
}

func TestEveryAPIKeyOfANode(t *testing.T) {
	file := filepath.Join(t.TempDir(), "credentials.json")
	if err := os.WriteFile(file, []byte(`{"api_base":"https://gateway.example","access_token":"master","relay_key":"sk-everyapi-mine"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeCLI{keys: map[string]string{"1": "mine", "2": "kaji-node-a", "3": "kaji-node-ab"}}
	a := cliAccess{run: f.run, credentials: file}
	got, err := a.EveryAPIKey(t.Context(), "kaji-node-a", time.Unix(1800000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if got != `{"api_base":"https://gateway.example","relay_key":"sk-everyapi-900"}` {
		t.Fatalf("credentials = %s", got)
	}
	if !slices.Contains(f.calls, "everyapi token create --name kaji-node-a --unlimited --expires 1800000000") {
		t.Fatalf("calls = %q", f.calls)
	}
	if err := a.RevokeEveryAPIKey(t.Context(), "kaji-node-a"); err != nil {
		t.Fatal(err)
	}
	if len(f.keys) != 2 || f.keys["1"] == "" || f.keys["3"] == "" {
		t.Fatalf("left keys = %v", f.keys)
	}
	f.err = errors.New("not signed in")
	if err := a.EveryAPIReady(t.Context()); err == nil || !strings.Contains(err.Error(), "everyapi auth login") {
		t.Fatalf("err = %v", err)
	}
}

func TestDeployKeysOfANode(t *testing.T) {
	f := &fakeCLI{keys: map[string]string{"1": "ci", "2": "kaji-node-a", "3": "kaji-node-a"}}
	a := cliAccess{run: f.run}
	if err := a.RemoveDeployKeys(t.Context(), "acme/app", "kaji-node-a"); err != nil || len(f.keys) != 1 {
		t.Fatalf("left keys = %v, %v", f.keys, err)
	}
	f.err = errors.New("gh: Not Found (HTTP 404)")
	if err := a.RemoveDeployKeys(t.Context(), "acme/app", "kaji-node-a"); err != nil {
		t.Fatalf("a deleted repository keeps the node: %v", err)
	}
}

func TestGitHubRepo(t *testing.T) {
	for address, want := range map[string]string{
		"https://github.com/Acme/App.git":      "acme/app",
		"git@github.com:acme/app":              "acme/app",
		"acme/app":                             "acme/app",
		"https://gitlab.com/acme/app":          "",
		"https://example.com/acme/app.git":     "",
		"acme":                                 "",
		"/srv/git/app":                         "",
		"https://github.com/acme/$(id).git":    "",
		"acme/app; rm -rf ~":                   "",
		"ssh://git@github.com/acme/app.v2.git": "acme/app.v2",
	} {
		if got := gitHubRepo(address); got != want {
			t.Errorf("%s = %q, want %q", address, got, want)
		}
	}
}
