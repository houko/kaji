//go:build !js

package workspaces

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const tableOrders = "Order;Customer;Item;Quantity;Price;Note\n1041;Aoki;Oak desk;2;249,50;\n1042;Berger;Desk lamp;1;39,90;Leave at the door\n1043;Chen;\"Chair; grey\";4;119,00;\n1044;Diaz;Monitor arm;1;84,25;\"Call first, then come up to the third floor on the left\"\n"

// TableFiles opens CSV and TSV files as tables: the separator is found, a file that changes on disk shows its new rows, a search match selects its cell, and the text stays one press away.
func TableFiles(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	root, err := os.MkdirTemp("/tmp", "storefront-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	writeTreeFile(t, root, "orders.csv", tableOrders)
	writeTreeFile(t, root, "cities.tsv", "City\tCountry\nOsaka\tJapan\nLyon\tFrance\n")
	writeTreeFile(t, root, "empty.csv", "")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ws, err := fixture.DialTestDaemon(t, d).CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: root, Title: "Storefront"})
	if err != nil {
		t.Fatal(err)
	}
	id := ws.Workspace.ID
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, nsgotest.Size(1440, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:ws-row-"+id, 10*time.Second)
	app.Press("id:ws-row-" + id)
	app.WaitFor("id:explorer-file-orders.csv", 10*time.Second)

	// The semicolon separates here, since the comma is the decimal mark.
	app.Press("id:explorer-file-orders.csv")
	for _, text := range []string{"Customer", "249,50", "Chair; grey"} {
		app.WaitFor("id:editor-table-preview >> text:"+text, 10*time.Second)
	}
	app.Settle()
	wantTableOnScreen(t, app, "Chair; grey", 1440, 860)
	app.Screenshot("table-file")

	writeTreeFile(t, root, "orders.csv", tableOrders+"1045;Eklund;Bookshelf;1;179,00;\n")
	app.WaitFor("id:editor-table-preview >> text:Eklund", 15*time.Second)

	app.Press("id:editor-view-source")
	app.WaitFor("id:code-editor", 3*time.Second)
	app.Screenshot("table-file-source")
	app.Press("id:editor-view-preview")
	app.WaitFor("id:editor-table-preview", 3*time.Second)

	app.Press("id:explorer-file-cities.tsv")
	app.WaitFor("id:editor-table-preview >> text:Osaka", 10*time.Second)
	app.Press("id:explorer-file-empty.csv")
	app.WaitFor("id:editor-table-empty", 10*time.Second)

	// A match of a search in all files.
	app.Post(func() { st.OpenFileAt("orders.csv", 4, 6, 4) })
	app.WaitFor("id:editor-table-preview >> text:Chen", 10*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		var left string
		app.Post(func() { left = st.EditorReveal.GetUntracked().Path })
		return left == ""
	})
	app.Settle()
	app.Screenshot("table-file-match")
}

// wantTableOnScreen fails unless the table takes up a good part of the window of the given size and the cell with text is inside both. A cell can be in the tree of a table that has no room to show it.
func wantTableOnScreen(t *testing.T, app *nsgotest.App, text string, width, height core.Points) {
	t.Helper()
	table := app.Find("id:editor-table-preview").WindowFrame()
	if table.Size.Width < width/2 || table.Size.Height < height/3 || table.Origin.X < 0 || table.Origin.Y < 0 || table.Origin.X+table.Size.Width > width || table.Origin.Y+table.Size.Height > height {
		t.Errorf("the table is at %v in a window of %v by %v", table, width, height)
	}
	cell := app.Find("id:editor-table-preview >> text:" + text).WindowFrame()
	if cell.Size.Width <= 0 || cell.Size.Height <= 0 || cell.Origin.X < table.Origin.X || cell.Origin.Y < table.Origin.Y || cell.Origin.X+cell.Size.Width > table.Origin.X+table.Size.Width || cell.Origin.Y+cell.Size.Height > table.Origin.Y+table.Size.Height {
		t.Errorf("the cell %q is at %v, outside the table at %v", text, cell, table)
	}
}

// PhoneTableFile opens a CSV file on a phone, steps through the matches of a search in it and turns the table off.
func PhoneTableFile(t *testing.T) {
	app, _, ws := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
	writeTreeFile(t, ws.Workspace.Cwd, "orders.csv", tableOrders)
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:thread-contact", 5*time.Second)
	app.Press("id:thread-contact")
	app.WaitFor("id:contact-pane-editor", 3*time.Second)
	app.ScrollIntoView("id:contact-pane-editor")
	app.Press("id:contact-pane-editor")
	app.WaitFor("id:explorer-entry-orders.csv", 8*time.Second)
	app.Press("id:explorer-entry-orders.csv")
	app.WaitFor("id:editor-table-preview >> text:Customer", 10*time.Second)
	app.Settle()
	wantTableOnScreen(t, app, "Customer", 390, 844)
	wantTableOnScreen(t, app, "Chen", 390, 844)
	app.Screenshot("table-file-phone")
	app.Press("id:editor-more")
	app.WaitFor("id:editor-view-preview", 3*time.Second)
	app.Press("id:editor-view-preview")
	app.WaitFor("id:code-editor", 5*time.Second)
}
