//go:build !js

package server

import (
	"net/http"
	"testing"
)

// A password set only through KAJI_PASSWORD, as container deployments do, protects the MCP endpoint too.
func TestEnvPasswordProtectsMCP(t *testing.T) {
	t.Setenv("KAJI_PASSWORD", "change-me")
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	resp, err := http.Post("http://"+d.Addr()+"/mcp/sessions", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("MCP without the password: want 401, got %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://"+d.Addr()+"/health", nil)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("health stays open: %v %v", resp, err)
	}
}
