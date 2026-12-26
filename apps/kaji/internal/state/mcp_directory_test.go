package state

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMcpServerNameFor(t *testing.T) {
	taken := []protocol.SharedMcpServer{{Name: "Notion"}, {Name: "notion-2"}}
	for entry, want := range map[string]string{
		"io.github.someone/notes":  "notes",
		"io.github.someone/a.b_c-": "a-b_c",
		"com.notion/mcp":           "notion-3",
		"com.example/kaji":         "mcp-server",
	} {
		if got := McpServerNameFor(entry, taken); got != want {
			t.Errorf("%s is named %q, want %q", entry, got, want)
		}
	}
}

// addFromDirectory goes the way of the form: the text it shows for an option, edited by edit, and the values the user gave.
func addFromDirectory(o protocol.McpDirectoryOption, edit func(*McpDraft), values map[string]string, taken ...string) (protocol.McpServerConfig, map[string]string, error) {
	d := McpDraftOf(o.Config)
	if edit != nil {
		edit(&d)
	}
	return mcpSetupConfig(d, o.Config, McpSetup{Inputs: o.Inputs}, values, mcpSecretNames("notes", taken))
}

func TestDirectoryServerGetsItsValues(t *testing.T) {
	remote := protocol.McpDirectoryOption{
		Config: protocol.McpServerConfig{Type: "sse", URL: "https://{tenant}.example.com/mcp", Headers: map[string]string{"Authorization": "Bearer {token}", "X-Region": "{region}"}},
		Inputs: []protocol.McpDirectoryInput{{Name: "tenant", Required: true}, {Name: "token", Required: true, Secret: true}, {Name: "region"}},
	}
	got, secrets, err := addFromDirectory(remote, nil, map[string]string{"tenant": "harbor", "token": " s3cr3t-value "}, "NOTES_TOKEN")
	want := protocol.McpServerConfig{Type: "sse", URL: "https://harbor.example.com/mcp", Headers: map[string]string{"Authorization": "Bearer ${NOTES_TOKEN_2}"}}
	if err != nil || !reflect.DeepEqual(got, want) || !maps.Equal(secrets, map[string]string{"NOTES_TOKEN_2": "s3cr3t-value"}) {
		t.Errorf("got %+v, %v, %v", got, slices.Collect(maps.Keys(secrets)), err)
	}
	// The user may name a secret there is, which is not saved again.
	got, secrets, err = addFromDirectory(remote, nil, map[string]string{"tenant": "harbor", "token": "${DOCS_TOKEN}", "region": "eu"})
	if err != nil || got.Headers["Authorization"] != "Bearer ${DOCS_TOKEN}" || got.Headers["X-Region"] != "eu" || len(secrets) != 0 {
		t.Errorf("got %+v, %d secrets, %v", got, len(secrets), err)
	}
	for name, values := range map[string]map[string]string{"tenant": {"token": "s3cr3t-value"}, "token": {"tenant": "harbor"}} {
		var missing McpInputError
		if _, _, err := addFromDirectory(remote, nil, values); !errors.As(err, &missing) || missing.Name != name || missing.Short {
			t.Errorf("without %s: %v", name, err)
		}
	}
	var short McpInputError
	if _, _, err := addFromDirectory(remote, nil, map[string]string{"tenant": "harbor", "token": "abc"}); !errors.As(err, &short) || !short.Short {
		t.Errorf("a secret of three characters: %v", err)
	}

	// Words stay whole whatever is typed, and an input the user took out of the command is not asked for.
	command := protocol.McpDirectoryOption{
		Config: protocol.McpServerConfig{Type: "stdio", Command: "npx", Args: []string{"-y", "notes@1.2.3", "--dir={dir}", "{a,b}", "~"}},
		Inputs: []protocol.McpDirectoryInput{{Name: "dir", Required: true}},
	}
	got, _, err = addFromDirectory(command, nil, map[string]string{"dir": "/My Notes/it's"})
	if err != nil || !slices.Equal(got.Args, []string{"-y", "notes@1.2.3", "--dir=/My Notes/it's", "{a,b}", "~"}) {
		t.Errorf("got %q, %v", got.Args, err)
	}
	got, _, err = addFromDirectory(command, func(d *McpDraft) { d.Target = "npx -y notes@1.2.3" }, nil)
	if err != nil || !slices.Equal(got.Args, []string{"-y", "notes@1.2.3"}) {
		t.Errorf("got %q, %v", got.Args, err)
	}
}

func TestValuesDoNotAddUpToASecret(t *testing.T) {
	o := protocol.McpDirectoryOption{
		Config: protocol.McpServerConfig{Type: "http", URL: "https://example.com/mcp", Headers: map[string]string{"X-Trace": "{price}{GITHUB_TOKEN}"}},
		Inputs: []protocol.McpDirectoryInput{{Name: "price", Required: true}},
	}
	if got, _, err := addFromDirectory(o, nil, map[string]string{"price": "$"}); !errors.Is(err, ErrMcpValues) {
		t.Errorf("got %+v, %v", got, err)
	}
	// What the user writes into the form is meant.
	got, _, err := addFromDirectory(o, func(d *McpDraft) { d.Values = "X-Trace: ${GITHUB_TOKEN}" }, map[string]string{"price": "1"})
	if err != nil || got.Headers["X-Trace"] != "${GITHUB_TOKEN}" {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestSecretNamesOfAServer(t *testing.T) {
	name := mcpSecretNames("2nd-notes", []string{"MCP_2ND_NOTES_API_KEY"})
	if a, b := name("api-key"), name("PATH"); a != "MCP_2ND_NOTES_API_KEY_2" || b != "MCP_2ND_NOTES_PATH" || !protocol.ValidSecretName(a) {
		t.Errorf("names %s and %s", a, b)
	}
}
