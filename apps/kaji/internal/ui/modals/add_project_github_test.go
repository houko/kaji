//go:build !js && !windows

package modals

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/daemon/githubauth/githubtest"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startGitHubImport opens the GitHub tab on a host that asks gh instead of GitHub.
func startGitHubImport(t *testing.T, gh *githubtest.Server, size core.Size, idiom core.Idiom) (*nsgotest.App, *state.AppState, string) {
	t.Helper()
	// The host has no GitHub sign-in of its own.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", GitHub: &server.GitHubOptions{WebURL: gh.URL, APIURL: gh.APIURL()}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		if idiom == core.IdiomPhone {
			phoneSheets.Provide(cx, PhoneSheets())
		}
		return addProjectDialog(cx, st)
	}, nsgotest.Size(size.Width, size.Height), nsgotest.Idiom(idiom), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitUntil(30*time.Second, func() bool { return st.ServerInfo.GetUntracked().Features.ProjectImport })
	app.Post(func() {
		st.Shell.AddProjectTab.Set(state.AddProjectGitHub)
		st.Shell.AddProjectOpen.Set(true)
	})
	return app, st, home
}

func TestImportFromGitHub(t *testing.T) {
	for name, on := range map[string]struct {
		size  core.Size
		idiom core.Idiom
	}{
		"desktop": {core.Size{Width: 1100, Height: 760}, core.IdiomDesktop},
		"phone":   {core.Size{Width: 390, Height: 844}, core.IdiomPhone},
	} {
		t.Run(name, func(t *testing.T) {
			gh := githubtest.New(t)
			gh.AddGitRepo(t, "mona/rocket", "To the moon")
			gh.AddRepo("mona/ledger", "Accounts")
			app, st, home := startGitHubImport(t, gh, on.size, on.idiom)

			app.WaitFor("id:add-project-github-client-id", 10*time.Second)
			app.Screenshot("add-project-github/" + name + "-signed-out")
			app.Type("id:add-project-github-client-id", githubtest.ClientID)
			app.Press("id:add-project-github-sign-in")
			app.WaitFor("id:add-project-github-code", 10*time.Second)
			if code := app.Find("id:add-project-github-code").Text; code != githubtest.UserCode {
				t.Fatalf("the dialog shows the code %q", code)
			}
			app.Settle()
			app.Screenshot("add-project-github/" + name + "-code")

			// A cancelled sign-in can be started again, now without the client ID.
			app.Press("id:add-project-github-cancel")
			app.WaitForGone("id:add-project-github-code", 10*time.Second)
			if app.Exists("id:add-project-github-client-id") {
				t.Fatal("the host did not keep the client ID")
			}
			app.Press("id:add-project-github-sign-in")
			app.WaitFor("id:add-project-github-code", 10*time.Second)
			gh.Approve()

			app.WaitFor("id:add-project-github-repo-mona/ledger", 30*time.Second)
			app.Type("id:add-project-github-search", "moon")
			app.WaitForGone("id:add-project-github-repo-mona/ledger", 10*time.Second)
			app.Press("id:add-project-github-repo-mona/rocket")
			app.Settle()
			app.Screenshot("add-project-github/" + name + "-repositories")
			app.Press("id:add-project-submit")
			app.WaitForGone("id:add-project-submit", 30*time.Second)
			p := st.Home.Project()
			if p == nil || filepath.Base(p.Path) != "rocket" || !strings.HasPrefix(p.Path, filepath.Join(home, "projects")) {
				t.Fatalf("imported %+v, want a folder below %s", p, home)
			}
			if nav := st.ActiveNav.GetUntracked(); nav != state.NavHome {
				t.Fatalf("the import led to %s", nav)
			}

			// Once GitHub refuses the token, the tab offers the sign-in again and says why.
			gh.Revoke()
			if _, err := st.Client().GitHubRepos(t.Context(), protocol.GitHubRepoListRequest{Refresh: true}); err == nil {
				t.Fatal("the revoked token still lists repositories")
			}
			app.Post(func() { st.Shell.AddProjectOpen.Set(true) })
			app.WaitFor("id:add-project-github-sign-in", 10*time.Second)
			app.WaitFor("id:add-project-dialog >> text:/sign in again/", 5*time.Second)
		})
	}
}

func TestSignOutOfGitHub(t *testing.T) {
	gh := githubtest.New(t)
	app, _, _ := startGitHubImport(t, gh, core.Size{Width: 1100, Height: 760}, core.IdiomDesktop)
	app.WaitFor("id:add-project-github-client-id", 10*time.Second)
	app.Type("id:add-project-github-client-id", githubtest.ClientID)
	app.Press("id:add-project-github-sign-in")
	app.WaitFor("id:add-project-github-code", 10*time.Second)
	gh.Approve()
	app.WaitFor("id:add-project-github-sign-out", 30*time.Second)
	app.WaitFor("text:No repository matches", 10*time.Second)
	app.Press("id:add-project-github-sign-out")
	app.WaitFor("id:add-project-github-sign-in", 10*time.Second)
	if app.Exists("id:add-project-github-search") {
		t.Fatal("the repositories still show after signing out")
	}
}
