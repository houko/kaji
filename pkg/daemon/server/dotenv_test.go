//go:build !js

package server

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestParseDotEnvFileDotenvRules(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	body := "# comment\nexport API_URL=https://api.example.com # trailing comment\nGREETING=\"hello\\nworld\"\nCERT=\"-----BEGIN-----\nabc\n-----END-----\"\nLITERAL='keep \\n and $API_URL'\nHASH=a#b\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"API_URL":  "https://api.example.com",
		"GREETING": "hello\nworld",
		"CERT":     "-----BEGIN-----\nabc\n-----END-----",
		"LITERAL":  `keep \n and $API_URL`,
		"HASH":     "a#b",
	}
	if got := parseDotEnvFile(path); !maps.Equal(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
	if got := parseDotEnvFile(filepath.Join(t.TempDir(), "missing")); got != nil {
		t.Fatalf("missing file = %#v", got)
	}
}

func TestWriteDotEnvFileRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	env := map[string]string{
		"PORT":    "8080",
		"PIN":     "007",
		"SIGNED":  "+1",
		"SPACED":  "two words",
		"QUOTES":  `say "hi" it's`,
		"DOLLAR":  "$HOME/x",
		"NEWLINE": "a\nb",
		"BACKSL":  `C:\new\path`,
		"EMPTY":   "",
	}
	if err := writeDotEnvFile(path, env); err != nil {
		t.Fatal(err)
	}
	if got := parseDotEnvFile(path); !maps.Equal(got, env) {
		t.Fatalf("got %#v\nwant %#v", got, env)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", info.Mode(), err)
	}
}
