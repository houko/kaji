//go:build !js

package workspaces

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/office"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// officeWorkspace gives d a workspace with a document of each kind and a damaged one, and returns the workspace's ID and folder.
func officeWorkspace(t *testing.T, d *server.Daemon) (id, root string) {
	t.Helper()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "storefront-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	for _, name := range []string{"budget.xlsx", "report.docx", "deck.pptx"} {
		data, err := os.ReadFile(filepath.Join("internal", "office", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		writeTreeFile(t, root, name, string(data))
	}
	writeTreeFile(t, root, "broken.docx", "PK\x03\x04\x00 not a document")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ws, err := fixture.DialTestDaemon(t, d).CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: root, Title: "Storefront"})
	if err != nil {
		t.Fatal(err)
	}
	return ws.Workspace.ID, root
}

// readOffice loads the document at name as it is on disk.
func readOffice(t *testing.T, root, name string) *office.Document {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := office.Load(name, data, nil)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// OfficeDocuments opens a workbook, a Word document and a presentation from the file tree, looks at its pages, edits it and saves it, and covers what is particular to them: results of formulas follow an edit, a clean document reloads when its file changes, an edited one says so instead, and Revert takes the edits back.
func OfficeDocuments(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	id, root := officeWorkspace(t, d)
	onDisk := func(name string) *office.Document { t.Helper(); return readOffice(t, root, name) }
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1440, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:ws-row-"+id, 10*time.Second)
	app.Press("id:ws-row-" + id)
	app.WaitFor("id:explorer-file-budget.xlsx", 10*time.Second)
	fill := func(selector, text string) {
		t.Helper()
		app.Clear(selector)
		app.Type(selector, text)
	}
	save := func() {
		t.Helper()
		app.Press("id:editor-save")
		// With several files open the button saves them all and counts them.
		app.WaitFor("text:/^Saved /", 10*time.Second)
		fixture.ExpireToasts(app)
	}

	// 1. A workbook written without results shows them, and they follow an edit before it is saved.
	app.Press("id:explorer-file-budget.xlsx")
	app.WaitFor("id:office-grid >> text:2,314.00", 10*time.Second)
	app.Settle()
	app.Screenshot("office/workbook")
	app.Press("id:office-grid >> text:Desks")
	app.WaitFor("label:Cell A2", 3*time.Second)
	app.Press("id:office-grid >> text:250.00")
	app.WaitFor("label:Cell C2", 3*time.Second)
	fill("id:office-cell-input", "300")
	// In a real window the clock stands still, and with it the pause after which formulas are worked out.
	app.Advance(time.Second)
	app.WaitFor("id:office-grid >> text:2,514.00", 10*time.Second)
	if got := onDisk("budget.xlsx").Text("Budget!C2"); got != "250" {
		t.Fatalf("an edit that is not saved is on disk: %s", got)
	}
	app.Settle()
	app.Screenshot("office/workbook-edited")
	save()
	if doc := onDisk("budget.xlsx"); doc.Text("Budget!C2") != "300" || doc.Text("Budget!D5") != "=SUM(D2:D4)" || doc.Text("Budget!E2") != "2026-12-02" {
		t.Fatal("the saved workbook does not hold the edit and what was there")
	}
	app.Press("id:office-sheet-Notes")
	app.WaitFor("id:office-grid >> text:1257", 5*time.Second)

	// 2. Someone else's change shows in a clean document. An edited one keeps its edits and asks.
	write := func(name string, edits office.Edits) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		doc, err := office.Load(name, data, edits)
		if err != nil {
			t.Fatal(err)
		}
		out, err := doc.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), out, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("budget.xlsx", office.Edits{"Budget!A2": "Tables"})
	app.WaitFor("id:office-grid >> text:Tables", 15*time.Second)
	app.Press("id:office-grid >> text:Tables")
	app.WaitFor("label:Cell A2", 3*time.Second)
	fill("id:office-cell-input", "Benches")
	write("budget.xlsx", office.Edits{"Budget!A3": "Stools"})
	app.WaitFor("id:editor-conflict-banner", 15*time.Second)
	app.Press("id:editor-conflict-reload")
	app.WaitFor("id:office-grid >> text:Stools", 10*time.Second)
	app.WaitFor("id:office-grid >> text:Tables", 3*time.Second)

	// The pages of a workbook show the results that its file lacks since the edits, and searching finds them.
	app.Press("id:editor-view-preview")
	find := func(text, count string) {
		t.Helper()
		if !app.Exists("id:editor-find-input") {
			app.Press("id:editor-find-toggle")
			app.WaitFor("id:editor-find-input", 10*time.Second)
		}
		fill("id:editor-find-input", text)
		app.WaitFor("text:"+count, 10*time.Second)
	}
	app.WaitFor("id:document-sheets", 10*time.Second)
	find("2,514.00", "1/1")
	app.Settle()
	app.Screenshot("office/workbook-pages")

	// 3. A Word document opens as its pages. A paragraph is edited in place in its editor, and the pages show the edit before it is saved.
	app.Press("id:explorer-file-report.docx")
	app.WaitFor("text:/^1 \\/ /", 10*time.Second)
	find("quarterly report", "1/1")
	app.Press("id:editor-find-toggle")
	app.WaitForGone("id:editor-find-bar", 3*time.Second)
	app.Settle()
	app.Screenshot("office/document-pages")
	app.Press("id:editor-view-source")
	app.WaitFor("text:Quarterly report", 10*time.Second)
	app.WaitFor("id:office-table >> text:North", 3*time.Second)
	app.Settle()
	app.Screenshot("office/document")
	const revenue = "word/document.xml#2"
	app.Press("id:office-text-" + revenue)
	app.WaitFor("id:office-text-input", 3*time.Second)
	fill("id:office-text-input", "Revenue grew by 15 percent over the last quarter.")
	app.Press("id:editor-revert")
	fixture.WaitState(t, app, 5*time.Second, func() bool { tab, ok := st.ActiveOpenFileTab(); return ok && !tab.Dirty() })
	fill("id:office-text-input", "Revenue grew by 15 percent over the last quarter.")
	app.Press("id:editor-view-preview")
	app.WaitFor("id:document-page", 10*time.Second)
	find("15 percent", "1/1")
	app.Press("id:editor-find-toggle")
	app.WaitForGone("id:editor-find-bar", 3*time.Second)
	save()
	doc := onDisk("report.docx")
	if runs := doc.Runs(revenue); len(runs) != 3 || runs[1].Text != "15 percent" || !runs[1].Bold {
		t.Fatalf("the edited paragraph is %+v", runs)
	}

	// 4. So is one of a slide.
	app.Press("id:explorer-file-deck.pptx")
	app.WaitFor("text:1 / 2", 10*time.Second)
	app.Settle()
	app.Screenshot("office/presentation-pages")
	app.Press("id:editor-view-source")
	app.WaitFor("id:office-slide-2", 10*time.Second)
	app.WaitFor("text:Show the demo here.", 3*time.Second)
	app.Press("id:office-text-ppt/slides/slide1.xml#0")
	app.WaitFor("id:office-text-input", 3*time.Second)
	fill("id:office-text-input", "Kaji roadmap 2027")
	app.Settle()
	app.Screenshot("office/presentation")
	save()
	if got := onDisk("deck.pptx").Text("ppt/slides/slide1.xml#0"); got != "Kaji roadmap 2027" {
		t.Fatalf("the saved title is %q", got)
	}

	// 5. A damaged file says so.
	app.Press("id:explorer-file-broken.docx")
	app.WaitFor("text:This document is damaged.", 10*time.Second)
	app.Press("id:editor-view-source")
	app.WaitFor("id:office-error", 10*time.Second)
}

// OfficeDocumentAfterRestart covers a document the app opens again with the workspace: it is read as a document, so Save leaves its file alone until there is an edit, and writes the edit then.
func OfficeDocumentAfterRestart(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	id, root := officeWorkspace(t, d)
	before, err := os.ReadFile(filepath.Join(root, "report.docx"))
	if err != nil {
		t.Fatal(err)
	}
	layout, err := json.Marshal(map[string]any{"version": 0, "value": map[string]state.WorkspaceLayout{"local:" + id: {ActivePane: state.PaneEditor, OpenFiles: []string{"report.docx"}, ActiveFile: "report.docx"}}})
	if err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1440, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(map[string]string{"kaji.workspaceLayouts": string(layout), "kaji.fileViewers": `{"version":0,"value":{"ext:docx":"source"}}`}))
	app.WaitFor("id:ws-row-"+id, 10*time.Second)
	app.Press("id:ws-row-" + id)
	const title = "id:office-text-word/document.xml#0"
	app.WaitFor(title, 10*time.Second)
	app.Post(st.SaveOpenFile)
	app.Settle()
	app.Press(title)
	app.WaitFor("id:office-text-input", 3*time.Second)
	if now, err := os.ReadFile(filepath.Join(root, "report.docx")); err != nil || !bytes.Equal(now, before) {
		t.Fatalf("saving an unchanged document wrote it: %v", err)
	}
	app.Type("id:office-text-input", " 2026")
	app.Post(st.SaveOpenFile)
	app.WaitFor("text:Saved report.docx", 10*time.Second)
	if got := readOffice(t, root, "report.docx").Text("word/document.xml#0"); got != "Quarterly report 2026" {
		t.Fatalf("the saved title is %q", got)
	}
}

// PhoneOfficeDocument reads and edits a workbook on a phone.
func PhoneOfficeDocument(t *testing.T) {
	app, _, ws := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
	data, err := os.ReadFile(filepath.Join("internal", "office", "testdata", "budget.xlsx"))
	if err != nil {
		t.Fatal(err)
	}
	writeTreeFile(t, ws.Workspace.Cwd, "budget.xlsx", string(data))
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:thread-contact", 5*time.Second)
	app.Press("id:thread-contact")
	app.WaitFor("id:contact-pane-editor", 3*time.Second)
	app.ScrollIntoView("id:contact-pane-editor")
	app.Press("id:contact-pane-editor")
	app.WaitFor("id:explorer-entry-budget.xlsx", 8*time.Second)
	app.Press("id:explorer-entry-budget.xlsx")
	app.WaitFor("id:office-grid >> text:Desks", 10*time.Second)
	app.Settle()
	app.Screenshot("office/phone")
	app.Press("id:office-grid >> text:Desks")
	app.WaitFor("label:Cell A2", 3*time.Second)
	app.Type("id:office-cell-input", " and more")
	app.WaitFor("id:editor-save", 3*time.Second)
	app.Press("id:editor-save")
	app.WaitUntil(10*time.Second, func() bool {
		return readOffice(t, ws.Workspace.Cwd, "budget.xlsx").Text("Budget!A2") == "Desks and more"
	})
}
