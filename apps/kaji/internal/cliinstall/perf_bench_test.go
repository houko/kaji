//go:build !js && !ios && !android

package cliinstall

import (
	"os"
	"strings"
	"testing"
)

func BenchmarkPathHasLocalBin(b *testing.B) {
	sep := string(os.PathListSeparator)
	entries := []string{
		"/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin",
		"/usr/bin", "/bin", "/usr/sbin", "/sbin",
		"/Users/tester/.cargo/bin", "/Users/tester/go/bin",
		"/Users/tester/.nvm/versions/node/v22/bin",
		"/Users/tester/.bun/bin", "/Users/tester/.deno/bin",
		"/Users/tester/.pyenv/shims", "/Users/tester/.rbenv/shims",
		"/Users/tester/.local/share/mise/shims",
		"/Users/tester/.local/bin",
	}
	env := Env{Home: "/Users/tester", GOOS: "darwin", PathEnv: strings.Join(entries, sep)}
	b.ReportAllocs()
	b.ResetTimer()
	var sink bool
	for range b.N {
		sink = pathHasLocalBin(env)
	}
	if !sink {
		b.Fatal("expected path to contain local bin")
	}
}
