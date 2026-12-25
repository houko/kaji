//go:build !js

package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pngHeader is enough of a PNG for content sniffing.
var pngHeader = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBuildVisualPageInjectsCSPAndStripsNavigation(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name, src, before string
	}{
		{"head", `<!doctype html><html><head><title>t</title></head><body>x</body></html>`, `<!doctype html><html><head>`},
		{"html only", `<!DOCTYPE html><html lang="en"><body>x</body></html>`, `<!DOCTYPE html><html lang="en">`},
		{"doctype only", `<!DOCTYPE html><p>x</p>`, `<!DOCTYPE html>`},
		{"fragment", `<div>x</div>`, ``},
		{"comment and whitespace", "<!-- c -->\n<html>\n<head>", "<!-- c -->\n<html>\n<head>"},
		{"script before head", `<html><script>fetch("https://evil.example")</script><head></head>`, `<html>`},
		{"content before head", `<img src="https://x.example/a.png" onerror="fetch('https://evil.example')"><head></head>`, ``},
		{"text before doctype", `x<!DOCTYPE html><head></head>`, ``},
	}
	for _, tc := range cases {
		page, err := buildVisualPage(tc.src, root, root)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		got := string(page.HTML)
		if !strings.HasPrefix(got, tc.before+visualCSPMeta) {
			t.Fatalf("%s: CSP not injected after %q:\n%s", tc.name, tc.before, got)
		}
		if strings.Count(got, "Content-Security-Policy") != 1 {
			t.Fatalf("%s: expected one CSP meta:\n%s", tc.name, got)
		}
	}

	page, err := buildVisualPage(`<html><head><base href="https://evil.example/"><meta http-equiv="Refresh" content="0;url=https://evil.example"><meta charset="utf-8"></head><body><script>if (a < b) document.write("<base href=x>")</script></body></html>`, root, root)
	if err != nil {
		t.Fatal(err)
	}
	got := string(page.HTML)
	if strings.Contains(got, `<base href="https`) || strings.Contains(strings.ToLower(got), "refresh") {
		t.Fatalf("base or refresh kept:\n%s", got)
	}
	if !strings.Contains(got, `<meta charset="utf-8">`) || !strings.Contains(got, `if (a < b) document.write("<base href=x>")`) {
		t.Fatalf("unrelated markup or script text changed:\n%s", got)
	}
	if !strings.Contains(visualCSP, "connect-src 'none'") || !strings.Contains(visualCSP, "default-src 'none'") {
		t.Fatalf("CSP lost its network lock: %s", visualCSP)
	}

	if _, err := buildVisualPage("   ", root, root); err == nil {
		t.Fatal("empty html accepted")
	}
}

func TestBuildVisualPageInlinesWorkspaceImages(t *testing.T) {
	root := t.TempDir()
	cwd := filepath.Join(root, "sub")
	writeFile(t, filepath.Join(cwd, "chart.png"), pngHeader)
	writeFile(t, filepath.Join(root, "img", "logo one.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`))
	abs := filepath.Join(cwd, "chart.png")

	src := `<img src="chart.png"><img src="../img/logo%20one.svg?v=1"/><img src="file://` + filepath.ToSlash(abs) + `"><img src="https://example.com/a.png"><img src="data:image/png;base64,AAAA">`
	page, err := buildVisualPage(src, root, cwd)
	if err != nil {
		t.Fatal(err)
	}
	got := string(page.HTML)
	if page.Images != 3 {
		t.Fatalf("inlined %d images, want 3:\n%s", page.Images, got)
	}
	png := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngHeader)
	if strings.Count(got, png) != 2 || !strings.Contains(got, "data:image/svg+xml;base64,") {
		t.Fatalf("local images not inlined:\n%s", got)
	}
	if !strings.Contains(got, `src="https://example.com/a.png"`) || !strings.Contains(got, `src="data:image/png;base64,AAAA"`) {
		t.Fatalf("remote or data images rewritten:\n%s", got)
	}
}

func TestBuildVisualPageRejectsEscapesAndLimits(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "ws")
	writeFile(t, filepath.Join(parent, "secret.png"), pngHeader)
	writeFile(t, filepath.Join(root, "notes.txt"), []byte("plain text"))
	writeFile(t, filepath.Join(root, "ok.png"), pngHeader)
	if err := os.Symlink(filepath.Join(parent, "secret.png"), filepath.Join(root, "link.png")); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{
		`<img src="../secret.png">`,
		`<img src="` + filepath.Join(parent, "secret.png") + `">`,
		`<img src="link.png">`,
		`<img src="notes.txt">`,
		`<img src="missing.png">`,
	} {
		if _, err := buildVisualPage(src, root, root); err == nil {
			t.Fatalf("%s accepted", src)
		}
	}

	if _, err := buildVisualPage(strings.Repeat(`<img src="ok.png">`, visualMaxImages+1), root, root); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Fatalf("image count cap not enforced: %v", err)
	}
	writeFile(t, filepath.Join(root, "big.png"), append(append([]byte(nil), pngHeader...), bytes.Repeat([]byte{0}, visualMaxImageBytes)...))
	if _, err := buildVisualPage(`<img src="big.png">`, root, root); err == nil {
		t.Fatal("image byte cap not enforced")
	}
	if _, err := buildVisualPage("<p>"+strings.Repeat("x", visualMaxBytes)+"</p>", root, root); err == nil {
		t.Fatal("page size cap not enforced")
	}
}

func TestRenderVisualTool(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	dir := t.TempDir()
	if _, err := srv.st.SaveWorkspace(protocol.Workspace{ID: "ws-vis", Cwd: dir, Title: "Visuals"}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "chart.png"), pngHeader)
	lead, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-vis", Cwd: dir, Config: protocol.SessionConfig{Provider: "demo", Title: "Lead"}})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(srv.ToolNames(""), "render_visual") {
		t.Fatal("render_visual offered to an external client")
	}
	cs := connect(t, srv, lead.ID)

	var out renderVisualResult
	call(t, cs, "render_visual", map[string]any{"title": "Latency", "html": `<html><head></head><body><img src="chart.png"></body></html>`, "height": 2000}, &out)
	if out.VisualID == "" || out.Path != protocol.VisualPath(out.VisualID) || out.Images != 1 {
		t.Fatalf("result: %+v", out)
	}
	stored, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(out.Path)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stored), visualCSPMeta) || !strings.Contains(string(stored), "data:image/png;base64,") {
		t.Fatalf("stored page: %s", stored)
	}
	if ignore, err := os.ReadFile(filepath.Join(dir, ".kaji", "visuals", ".gitignore")); err != nil || string(ignore) != "*\n" {
		t.Fatalf("visuals dir not ignored: %q %v", ignore, err)
	}

	rows, _, _, err := srv.st.FetchTimeline(lead.ID, 0, 50, false)
	if err != nil {
		t.Fatal(err)
	}
	var item *protocol.TimelineItem
	for i := range rows {
		if rows[i].Item.Type == protocol.TimelineVisual {
			item = &rows[i].Item
		}
	}
	if item == nil || item.VisualID != out.VisualID || item.Title != "Latency" || item.VisualHeight != protocol.VisualMaxHeight {
		t.Fatalf("visual timeline item: %+v", item)
	}

	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "render_visual", Arguments: map[string]any{"title": "Leak", "html": `<img src="/etc/hosts">`}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("a visual reading outside the workspace was accepted")
	}
	res, err = cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "render_visual", Arguments: map[string]any{"title": " ", "html": "<p>x</p>"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("an untitled visual was accepted")
	}

	if !slices.Contains(srv.ToolNames(lead.ID), "render_visual") {
		t.Fatal("render_visual missing for a session")
	}
	srv.deps.Config = func() protocol.DaemonConfig {
		return protocol.DaemonConfig{DisabledKajiToolGroups: []string{protocol.KajiToolGroupVisuals}}
	}
	if slices.Contains(srv.ToolNames(lead.ID), "render_visual") {
		t.Fatal("render_visual offered with the visuals group disabled")
	}
}
