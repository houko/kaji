//go:build !js

package settings

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/mcpdirectory"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// harborPage is an answer of the registry: a server at an address with a key, a package that needs a folder, one of which nothing can be used, and an old one that would send a secret of the user along.
const harborPage = `{"servers":[
{"server":{"name":"io.github.harbor-tools/tickets","title":"Harbor Tickets","description":"Reads and answers the tickets of a Harbor workspace","version":"2.1.0","repository":{"url":"https://github.com/harbor-tools/tickets","source":"github"},
 "remotes":[{"type":"streamable-http","url":"https://example.com/{workspace}/mcp","variables":{"workspace":{"description":"The name of your workspace in Harbor","isRequired":true}},"headers":[{"name":"Authorization","description":"A key from Harbor > Settings > API","value":"Bearer {harbor_key}","isRequired":true,"isSecret":true}]}],
 "packages":[{"registryType":"npm","identifier":"@harbor-tools/tickets","version":"2.1.0","transport":{"type":"stdio"},"packageArguments":[{"type":"named","name":"--export","description":"Folder for exports","isRequired":true}],"environmentVariables":[{"name":"HARBOR_KEY","isRequired":true,"isSecret":true}]}]},
 "_meta":{"io.modelcontextprotocol.registry/official":{"status":"active"}}},
{"server":{"name":"com.example/harbor-bundle","description":"Harbor for the desktop, as a bundle to download","version":"1.0.0","packages":[{"registryType":"mcpb","identifier":"https://example.com/harbor.mcpb","transport":{"type":"stdio"}}]},
 "_meta":{"io.modelcontextprotocol.registry/official":{"status":"active"}}},
{"server":{"name":"io.github.someone/harbor-old","description":"The first Harbor server","version":"0.1.0","remotes":[{"type":"streamable-http","url":"https://example.com/old?key=${HARBOR_KEY}"}]},
 "_meta":{"io.modelcontextprotocol.registry/official":{"status":"deprecated"}}}
],"metadata":{"nextCursor":"page-2"}}`

// McpDirectory searches the directory of MCP servers in Settings, opens a result in the form, leaves out what it needs, then gives it and sees the server work with a key that went to the secret store.
func McpDirectory(t *testing.T) {
	var mu sync.Mutex
	var queries []string
	asked := func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(queries) }
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		switch q := r.URL.Query(); {
		case q.Get("search") == "nothing":
			fmt.Fprint(w, `{"servers":[],"metadata":{}}`)
		case q.Get("cursor") != "":
			fmt.Fprint(w, `{"servers":[{"server":{"name":"com.example/harbor-notes","version":"1.0.0","remotes":[{"type":"sse","url":"https://example.com/notes"}]},"_meta":{}}],"metadata":{}}`)
		default:
			fmt.Fprint(w, harborPage)
		}
	}))
	t.Cleanup(registry.Close)

	tickets := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "tickets", Version: "1"}, nil)
	for _, name := range []string{"list_tickets", "answer_ticket"} {
		sdkmcp.AddTool(tickets, &sdkmcp.Tool{Name: name, Description: name}, func(context.Context, *sdkmcp.CallToolRequest, struct{}) (*sdkmcp.CallToolResult, any, error) {
			return &sdkmcp.CallToolResult{}, nil, nil
		})
	}
	handler := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return tickets }, nil)
	hs := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/pier-9/mcp" || r.Header.Get("Authorization") != "Bearer harbor-demo-51c2" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		// A server on this computer answers only to a name of this computer.
		r.Host = "localhost"
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)
	// The daemon of this process finds the server at example.com, for which its certificate is.
	before := http.DefaultTransport
	there := before.(*http.Transport).Clone()
	dial := there.DialContext
	there.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == "example.com:443" {
			addr = hs.Listener.Addr().String()
		}
		return dial(ctx, network, addr)
	}
	there.TLSClientConfig = &tls.Config{RootCAs: hs.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs}
	http.DefaultTransport = there
	t.Cleanup(func() { http.DefaultTransport = before })

	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", McpDirectory: mcpdirectory.Client{URL: registry.URL}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	app.Press("id:nav-settings")
	fixture.SelectSettingsSection(app, "mcp")
	app.WaitFor("id:settings-mcp-find", 5*time.Second)
	app.Settle()
	app.Screenshot("mcp-directory/01-section")
	app.Press("id:settings-mcp-find")
	app.Type("id:settings-mcp-query", "ha")
	app.Press("id:settings-mcp-search")
	app.WaitFor("id:settings-mcp-message >> text:Enter at least 3 characters", 3*time.Second)
	if q := asked(); len(q) != 0 {
		t.Fatalf("the directory was asked %q before a search", q)
	}
	app.Clear("id:settings-mcp-query")
	app.Type("id:settings-mcp-query", "nothing")
	app.Key("enter")
	app.WaitFor("id:settings-mcp-message >> text:No server with this name", 5*time.Second)
	app.Clear("id:settings-mcp-query")
	app.Type("id:settings-mcp-query", "harbor")
	app.Press("id:settings-mcp-search")
	const row = "id:settings-mcp-found-io.github.harbor-tools/tickets"
	app.WaitFor(row, 5*time.Second)
	app.WaitFor(row+" >> text:https://example.com/{workspace}/mcp", 3*time.Second)
	app.WaitFor(row+" >> text:npx -y @harbor-tools/tickets@2.1.0 --export={export}", 3*time.Second)
	app.WaitFor("id:settings-mcp-found-com.example/harbor-bundle >> text:Can't be set up from here", 3*time.Second)
	app.WaitFor("id:settings-mcp-found-io.github.someone/harbor-old >> text:Can't be set up from here", 3*time.Second)
	app.WaitFor("id:settings-mcp-found-io.github.someone/harbor-old-deprecated", 3*time.Second)
	app.Settle()
	app.Screenshot("mcp-directory/02-results")
	app.Press("id:settings-mcp-more")
	app.WaitFor("id:settings-mcp-found-com.example/harbor-notes", 5*time.Second)
	app.WaitForGone("id:settings-mcp-more", 3*time.Second)
	app.Press(row + "-website")
	app.WaitUntil(3*time.Second, func() bool {
		return slices.Contains(app.OpenedURLs, "https://github.com/harbor-tools/tickets")
	})

	// The form shows what would be saved and asks for the rest. Until then the host has no server and no secret.
	app.Press(row + "-use-0")
	app.WaitFor("id:settings-mcp-form", 3*time.Second)
	if got := app.Find("id:settings-mcp-name").Text; got != "tickets" {
		t.Errorf("the server is named %q", got)
	}
	if got := app.Find("id:settings-mcp-values").Text; got != "Authorization: Bearer {harbor_key}" {
		t.Errorf("its headers are %q", got)
	}
	app.WaitFor("id:settings-mcp-origin >> text:Harbor Tickets, published as io.github.harbor-tools/tickets", 3*time.Second)
	app.ScrollIntoView("id:settings-mcp-save")
	app.Press("id:settings-mcp-save")
	app.WaitFor("id:settings-mcp-problem", 3*time.Second)
	if got := app.Find("id:settings-mcp-problem").Text; got != "Enter a value for workspace" {
		t.Errorf("the incomplete form says %q", got)
	}
	saved := func() ([]protocol.SharedMcpServer, []protocol.SecretInfo) {
		servers, err := cl.ListMcpServers(ctx, protocol.SecretScopeDaemon, "")
		if err != nil {
			t.Fatal(err)
		}
		secrets, err := cl.ListSecrets(ctx, protocol.SecretScopeDaemon, "")
		if err != nil {
			t.Fatal(err)
		}
		return servers, secrets
	}
	if servers, secrets := saved(); len(servers)+len(secrets) != 0 {
		t.Fatalf("saved %+v and %+v before the form was complete", servers, secrets)
	}
	app.Press("id:settings-mcp-cancel")
	app.WaitFor(row, 3*time.Second)
	app.ScrollIntoView(row + "-use-0")
	app.Press(row + "-use-0")
	app.WaitFor("id:settings-mcp-form", 3*time.Second)
	app.ScrollIntoView("id:settings-mcp-input-workspace")
	app.Type("id:settings-mcp-input-workspace", "pier-9")
	app.ScrollIntoView("id:settings-mcp-input-harbor_key")
	app.Type("id:settings-mcp-input-harbor_key", "harbor-demo-51c2")
	app.Settle()
	app.Screenshot("mcp-directory/03-form")
	app.ScrollIntoView("id:settings-mcp-save")
	app.Press("id:settings-mcp-save")
	app.WaitFor("id:settings-mcp-row-tickets >> text:Works, 2 tools", 15*time.Second)
	app.WaitForGone("id:settings-mcp-finder", 3*time.Second)
	servers, secrets := saved()
	if len(servers) != 1 || servers[0].Config.URL != "https://example.com/pier-9/mcp" || servers[0].Config.Headers["Authorization"] != "Bearer ${TICKETS_HARBOR_KEY}" {
		t.Errorf("saved %+v", servers)
	}
	if len(secrets) != 1 || secrets[0].Name != "TICKETS_HARBOR_KEY" {
		t.Errorf("secrets %+v", secrets)
	}
	for _, q := range asked() {
		if strings.Contains(q, "tickets") || strings.Contains(q, "pier") {
			t.Errorf("the directory was asked %q", q)
		}
	}
}
