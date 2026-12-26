//go:build !js

package cloud

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// fakeCLI answers like the gh CLI, whose keys it holds by ID.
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
