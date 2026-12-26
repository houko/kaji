//go:build !js

package workspaces

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// clip is three seconds of moving colours with a tone.
//
//go:embed testdata/clip.mp4
var clip []byte

// largeClip is clip in a file that is too large to be sent whole: players skip what the box after it holds.
func largeClip() []byte {
	const pad = protocol.MaxFileDownloadBytes + 1<<20
	out := make([]byte, len(clip)+pad)
	copy(out, clip)
	binary.BigEndian.PutUint32(out[len(clip):], pad)
	copy(out[len(clip)+4:], "free")
	return out
}

// lockedPDF needs the password harbor.
//
//go:embed testdata/locked.pdf
var lockedPDF []byte

// guidePDF is a PDF of three pages with an outline.
func guidePDF() []byte {
	pages := [][]string{
		{"Shipping guide", "1. Pack the order and weigh it.", "2. Print the label for the country it goes to.", "3. Hand it over before 17:00."},
		{"Customs", "Orders outside the union need a customs form.", "Put the form in the pouch next to the label."},
		{"Returns", "A return has its own label.", "Check the order before you refund it."},
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R /Outlines 4 0 R >>",
		"",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"",
	}
	var kids, items []string
	for i, lines := range pages {
		text := "BT /F1 26 Tf 72 700 Td (" + lines[0] + ") Tj /F1 13 Tf"
		for _, line := range lines[1:] {
			text += " 0 -32 Td (" + line + ") Tj"
		}
		text += " ET"
		at := len(objects) + 1
		link := ""
		if i > 0 {
			link += fmt.Sprintf(" /Prev %d 0 R", at-1)
		}
		if i < len(pages)-1 {
			link += fmt.Sprintf(" /Next %d 0 R", at+5)
		}
		objects = append(objects,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents %d 0 R /Resources << /Font << /F1 3 0 R >> >> >>", at+1),
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(text), text),
			fmt.Sprintf("<< /Title (%s) /Parent 4 0 R /Dest [%d 0 R /Fit]%s >>", lines[0], at, link),
		)
		kids, items = append(kids, fmt.Sprintf("%d 0 R", at)), append(items, fmt.Sprintf("%d 0 R", at+2))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(pages))
	objects[3] = fmt.Sprintf("<< /Type /Outlines /First %s /Last %s /Count %d >>", items[0], items[len(items)-1], len(pages))
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	var at []int
	for i, o := range objects {
		at = append(at, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range at {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return b.Bytes()
}

// tone is a WAV file of a quiet tone that lasts d.
func tone(d time.Duration) []byte {
	const rate = 8000
	n := int(d.Seconds() * rate)
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+2*n))
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, binary.LittleEndian, struct {
		Size             uint32
		Format, Channels uint16
		Rate, Bytes      uint32
		Block, Bits      uint16
	}{16, 1, 1, rate, 2 * rate, 2, 16})
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(2*n))
	for i := range n {
		_ = binary.Write(&b, binary.LittleEndian, int16(2000*math.Sin(2*math.Pi*440*float64(i)/rate)))
	}
	return b.Bytes()
}

// release is a zip archive as a build leaves it.
func release(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, f := range []struct {
		name string
		size int
	}{{"storefront/", 0}, {"storefront/index.html", 1840}, {"storefront/app.js", 214_300}, {"storefront/style.css", 18_220}, {"storefront/images/", 0}, {"storefront/images/logo.svg", 3_410}, {"README.md", 960}} {
		e, err := w.Create(f.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Write(make([]byte, f.size)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// MediaFiles opens PDFs, a video that is too large to be sent whole, a sound and archives from the file tree. What the players ask for comes from the host in parts, and a file that changes is shown anew.
func MediaFiles(t *testing.T) {
	d := fixture.StartTestDaemon(t)
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "storefront-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	for name, data := range map[string][]byte{"guide.pdf": guidePDF(), "locked.pdf": lockedPDF, "broken.pdf": []byte("%PDF-1.4 cut off"), "clip.mp4": largeClip(), "jingle.wav": tone(5 * time.Second), "release.zip": release(t), "broken.zip": []byte("PK\x03\x04\x00 cut off")} {
		writeTreeFile(t, root, name, string(data))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	ws, err := fixture.DialTestDaemon(t, d).CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: root, Title: "Storefront"})
	if err != nil {
		t.Fatal(err)
	}
	opts := []nsgotest.Option{nsgotest.Size(1440, 860), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil)}
	if fixture.Headless() {
		opts = append(opts, nsgotest.Environment(core.Environment{HasWebView: true, WebViewCapabilities: core.WebViewCapabilities{FilterNavigation: true}, Audio: true}))
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: st}
	}, opts...)
	app.WaitFor("id:ws-row-"+ws.Workspace.ID, 10*time.Second)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	open := func(name, view string) {
		t.Helper()
		app.WaitFor("id:explorer-file-"+name, 10*time.Second)
		app.Press("id:explorer-file-" + name)
		app.WaitFor(view, 10*time.Second)
		app.Settle()
	}
	// shoot takes a picture once the platform has drawn the file, which no view of the app tells.
	shoot := func(name string) {
		t.Helper()
		if !fixture.Headless() {
			time.Sleep(3 * time.Second)
		}
		if app.Exists("id:media-notice") {
			t.Fatalf("%s could not be shown", name)
		}
		app.Screenshot("media-files/" + name)
	}
	// part reads length bytes of what a player is given at uri, from offset on, as players do.
	part := func(uri string, offset, length int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+length-1))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusPartialContent {
			t.Fatalf("%s: %v", resp.Status, err)
		}
		return data
	}

	open("guide.pdf", "text:1 / 3")
	shoot("pdf")
	app.Press("id:document-outline-toggle")
	app.WaitFor("id:document-outline >> text:Customs", 3*time.Second)
	app.Press("id:editor-find-toggle")
	app.WaitFor("id:editor-find-input", 3*time.Second)
	app.Type("id:editor-find-input", "label")
	app.WaitFor("text:1/3", 10*time.Second)
	app.Press("id:editor-find-next")
	app.WaitFor("text:2/3", 3*time.Second)
	app.WaitFor("text:2 / 3", 3*time.Second)
	shoot("pdf-find")
	app.Press("id:editor-find-toggle")
	app.WaitForGone("id:editor-find-bar", 3*time.Second)
	app.Press("id:document-outline >> text:Returns")
	app.WaitFor("text:3 / 3", 3*time.Second)
	app.Press("id:document-zoom-in")
	app.Press("id:document-fit-width")

	open("locked.pdf", "id:document-password")
	shoot("pdf-locked")
	app.Type("id:document-password", "wrong")
	app.Press("id:document-unlock")
	app.WaitFor("text:Wrong password. Try again.", 5*time.Second)
	app.Type("id:document-password", "harbor")
	app.Press("id:document-unlock")
	app.WaitFor("text:1 / 1", 5*time.Second)
	open("broken.pdf", "text:This document is damaged.")
	if app.Exists("id:media-retry") {
		t.Fatal("a damaged document offers another try")
	}

	open("clip.mp4", "id:media-video")
	if fixture.Headless() {
		video := app.FindMounted("id:media-video").Video
		if !video.Paused || !video.Controls {
			t.Fatalf("the video starts by itself or has no controls: %+v", video)
		}
		large := largeClip()
		if got := part(video.Source, len(large)-9, 9); !bytes.Equal(got, large[len(large)-9:]) {
			t.Fatalf("the end of the video is %q", got)
		}
		if got := part(video.Source, 0, len(clip)); !bytes.Equal(got, clip) {
			t.Fatal("the start of the video differs")
		}
		if err := os.WriteFile(filepath.Join(root, "clip.mp4"), clip, 0o644); err != nil {
			t.Fatal(err)
		}
		app.WaitUntil(15*time.Second, func() bool {
			return app.Exists("id:media-video") && app.FindMounted("id:media-video").Video.Source != video.Source
		})
		app.VideoError("id:media-video", "no decoder", core.MediaErrorOther)
		app.WaitFor("id:media-notice", 3*time.Second)
		app.Press("id:media-retry")
		app.WaitFor("id:media-video", 3*time.Second)
	}
	// The player's controls show while the pointer is over the video.
	app.Hover("id:media-video")
	shoot("video")
	app.HoverOut()

	if fixture.Headless() {
		// The test's player knows no length for the sound, which it takes as one it cannot decode.
		open("jingle.wav", "id:media-notice")
	} else {
		open("jingle.wav", "id:media-audio")
		app.WaitFor("id:media-audio >> text:0:05", 15*time.Second)
		shoot("sound")
	}

	open("release.zip", "id:media-archive")
	app.WaitFor("text:5 files, 233 KB unpacked", 10*time.Second)
	app.WaitFor("id:media-archive-row-2 >> text:storefront/app.js", 3*time.Second)
	shoot("archive")
	open("broken.zip", "text:This archive could not be read.")
}

// MediaFilesPhone lists an archive on a phone.
func MediaFilesPhone(t *testing.T) {
	app, _, ws := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
	writeTreeFile(t, ws.Workspace.Cwd, "release.zip", string(release(t)))
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:thread-contact", 5*time.Second)
	app.Press("id:thread-contact")
	app.WaitFor("id:contact-pane-editor", 3*time.Second)
	app.ScrollIntoView("id:contact-pane-editor")
	app.Press("id:contact-pane-editor")
	app.WaitFor("id:explorer-entry-release.zip", 8*time.Second)
	app.Press("id:explorer-entry-release.zip")
	app.WaitFor("text:5 files, 233 KB unpacked", 10*time.Second)
	app.Settle()
	app.Screenshot("media-files/phone")
}

// PDFPhone shows a PDF on a phone and searches it.
func PDFPhone(t *testing.T) {
	app, _, ws := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
	writeTreeFile(t, ws.Workspace.Cwd, "guide.pdf", string(guidePDF()))
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, ws.Workspace.ID)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:thread-contact", 5*time.Second)
	app.Press("id:thread-contact")
	app.WaitFor("id:contact-pane-editor", 3*time.Second)
	app.ScrollIntoView("id:contact-pane-editor")
	app.Press("id:contact-pane-editor")
	app.WaitFor("id:explorer-entry-guide.pdf", 8*time.Second)
	app.Press("id:explorer-entry-guide.pdf")
	app.WaitFor("text:1 / 3", 10*time.Second)
	if app.Exists("id:document-zoom-in") {
		t.Fatal("the phone layout has the controls of the desktop")
	}
	app.Press("id:editor-more")
	app.WaitFor("id:editor-find-toggle", 3*time.Second)
	app.Press("id:editor-find-toggle")
	app.WaitFor("id:editor-find-input", 3*time.Second)
	app.Type("id:editor-find-input", "customs")
	app.WaitFor("text:1/2", 10*time.Second)
	app.Settle()
	app.Screenshot("media-files/pdf-phone")
}
