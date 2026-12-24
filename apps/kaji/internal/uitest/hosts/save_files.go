//go:build !js

package hosts

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// addFilesWorkspace gives d a workspace holding a text file, a file of several transfer chunks and one over the download limit.
func addFilesWorkspace(t *testing.T, d *server.Daemon, title string, report []byte) protocol.Workspace {
	t.Helper()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", title+"-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Mkdir(filepath.Join(dir, "exports"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"README.md": []byte("# " + title + "\n"), "report.pdf": report, "exports/today.csv": []byte("day,total\n"), "recording.mov": nil} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Truncate(filepath.Join(dir, "recording.mov"), 24<<20); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := fixture.DialTestDaemon(t, d).CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: title})
	if err != nil {
		t.Fatal(err)
	}
	return res.Workspace
}

// SaveRemoteFiles covers what a file's menu offers on this computer and on another one: this computer's files show in the file manager, and a failure to do so is said, while another computer's files are saved here with the same bytes, and one over the limit says why it is not.
func SaveRemoteFiles(t *testing.T) {
	report := make([]byte, 5*protocol.FileTransferChunkSize+17)
	for i := range report {
		report[i] = byte(i * 7 % 251)
	}
	local, remote := fixture.StartTestDaemon(t), fixture.StartTestDaemon(t)
	fixture.SetUpCompany(t, local)
	fixture.SetUpCompany(t, remote)
	here, there := addFilesWorkspace(t, local, "storefront", report), addFilesWorkspace(t, remote, "billing-api", report)
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: local.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	open := func(id string) {
		t.Helper()
		app.WaitFor("id:ws-row-"+id, 10*time.Second)
		app.Press("id:ws-row-" + id)
		app.WaitFor("id:explorer-file-report.pdf", 10*time.Second)
	}
	open(here.ID)
	// A native run would open the system's file manager and save dialog.
	if fixture.Headless() {
		app.RevealFile = func(string) bool { return false }
		app.Press("id:explorer-menu-report.pdf")
		app.WaitFor("id:explorer-reveal-report.pdf", 3*time.Second)
		if app.Exists("id:explorer-save-report.pdf") {
			t.Fatal("a file that is already on this computer can be saved to it")
		}
		app.Press("id:explorer-reveal-report.pdf")
		app.WaitFor("text:/^Could not show report.pdf in the file manager/", 3*time.Second)
		if len(app.RevealedFiles) != 1 || filepath.Base(app.RevealedFiles[0]) != "report.pdf" {
			t.Fatalf("revealed %q", app.RevealedFiles)
		}
	}

	app.Post(func() { st.ConnectHost(state.HostEntry{ID: "studio", Name: "Build machine", URL: remote.WSURL()}) })
	open(there.ID)
	// A file over the limit is not asked for, and the reason is said.
	app.Press("id:explorer-menu-recording.mov")
	app.WaitFor("id:explorer-save-recording.mov", 3*time.Second)
	app.Press("id:explorer-save-recording.mov")
	app.WaitFor("text:/^recording.mov is 24.0 MB. Files larger than 16.0 MB/", 3*time.Second)
	app.Settle()
	app.Screenshot("save-remote-files/after-too-large")
	fixture.ExpireToasts(app)

	if fixture.Headless() {
		app.Press("id:explorer-menu-exports")
		app.WaitFor("id:explorer-duplicate-exports", 3*time.Second)
		if app.Exists("id:explorer-reveal-exports") || app.Exists("id:explorer-save-exports") {
			t.Fatal("a folder of another computer offers to show or save itself here")
		}
		app.Key("escape")
		app.WaitForGone("id:explorer-duplicate-exports", 3*time.Second)
	}
	app.Press("id:explorer-menu-report.pdf")
	app.WaitFor("id:explorer-save-report.pdf", 3*time.Second)
	if app.Exists("id:explorer-reveal-report.pdf") {
		t.Fatal("a file of another computer offers to show itself in this one's file manager")
	}
	app.Settle()
	app.Screenshot("save-remote-files/after-menu")
	if !fixture.Headless() {
		return
	}
	saved := filepath.Join(t.TempDir(), "saved.pdf")
	app.SaveFile = func(nsgotest.FileSave) string { return saved }
	app.Press("id:explorer-save-report.pdf")
	app.WaitFor("text:Saved report.pdf", 10*time.Second)
	if len(app.Saves) != 1 || app.Saves[0].Name != "report.pdf" {
		t.Fatalf("the app asked %d times where to save, or for another name", len(app.Saves))
	}
	if got, err := os.ReadFile(saved); err != nil || !bytes.Equal(got, report) {
		t.Fatalf("the saved file has %d bytes of %d or other contents: %v", len(got), len(report), err)
	}
}

// PhoneSaveFile saves a workspace file to the phone from the menu of its row.
func PhoneSaveFile(t *testing.T) {
	app, _, ws := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:thread-contact", 5*time.Second)
	app.Press("id:thread-contact")
	app.WaitFor("id:contact-pane-editor", 3*time.Second)
	app.ScrollIntoView("id:contact-pane-editor")
	app.Press("id:contact-pane-editor")
	app.WaitFor("id:explorer-menu-README.md", 8*time.Second)
	app.Press("id:explorer-menu-README.md")
	app.WaitFor("id:explorer-save", 3*time.Second)
	app.Settle()
	app.Screenshot("save-remote-files/after-phone")
	if !fixture.Headless() {
		return
	}
	want, err := os.ReadFile(filepath.Join(ws.Workspace.Cwd, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(t.TempDir(), "saved.md")
	app.SaveFile = func(nsgotest.FileSave) string { return saved }
	app.Press("id:explorer-save")
	app.WaitUntil(10*time.Second, func() bool {
		got, err := os.ReadFile(saved)
		return err == nil && bytes.Equal(got, want)
	})
}
