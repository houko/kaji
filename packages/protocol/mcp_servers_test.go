package protocol

import (
	"reflect"
	"testing"
)

func TestNormalizeMcpServer(t *testing.T) {
	for name, c := range map[string]struct {
		in   McpServerConfig
		want string // the type, empty when refused
	}{
		"command":            {McpServerConfig{Command: " npx ", Args: []string{"-y", "docs"}}, "stdio"},
		"url":                {McpServerConfig{URL: "https://example.com/mcp"}, "http"},
		"sse":                {McpServerConfig{Type: "sse", URL: "http://127.0.0.1:1/sse"}, "sse"},
		"secret in the host": {McpServerConfig{URL: "https://${DOCS_HOST}/mcp"}, "http"},
		"nothing":            {McpServerConfig{}, ""},
		"both":               {McpServerConfig{Command: "x", URL: "https://example.com"}, ""},
		"command as http":    {McpServerConfig{Type: "http", Command: "x"}, ""},
		"url as stdio":       {McpServerConfig{Type: "stdio", URL: "https://example.com"}, ""},
		"no scheme":          {McpServerConfig{URL: "example.com/mcp"}, ""},
	} {
		got, err := NormalizeMcpServer(c.in)
		if (err == nil) != (c.want != "") || err == nil && got.Type != c.want {
			t.Errorf("%s: type %q, err %v; want type %q", name, got.Type, err, c.want)
		}
	}
}

func TestValidMcpServerName(t *testing.T) {
	for name, want := range map[string]bool{"docs": true, "my_docs-2": true, "": false, "a.b": false, "two words": false, "kaji": false, "Kaji": false} {
		if got := ValidMcpServerName(name); got != want {
			t.Errorf("ValidMcpServerName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestExpandMcpSecrets(t *testing.T) {
	in := McpServerConfig{Command: "docs", Args: []string{"--key=${KEY}", "$KEY", "${lower}"}, Env: map[string]string{"TOKEN": "${KEY}"}, URL: "https://${HOST}/", Headers: map[string]string{"Authorization": "Bearer ${KEY}"}}
	got, missing := ExpandMcpSecrets(in, map[string]string{"KEY": "k-1"})
	want := McpServerConfig{Command: "docs", Args: []string{"--key=k-1", "$KEY", "${lower}"}, Env: map[string]string{"TOKEN": "k-1"}, URL: "https://${HOST}/", Headers: map[string]string{"Authorization": "Bearer k-1"}}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(missing, []string{"HOST"}) {
		t.Fatalf("expanded to %+v, missing %v", got, missing)
	}
	if in.Env["TOKEN"] != "${KEY}" || in.Args[0] != "--key=${KEY}" {
		t.Error("the stored configuration was changed")
	}
}
