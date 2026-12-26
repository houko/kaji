//go:build !js

package scripts

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkScriptLogWriterWithSecretsAndOnUpdate(b *testing.B) {
	var lastLen int
	m := NewManager(func(st protocol.ScriptStatus) {
		lastLen = len(st.OutputTail)
	})
	red := secrets.NewRedactor(map[string]string{
		"API_KEY":  "sk-live-secret-token-value-1234567890",
		"DB_PASS":  "super-secret-database-password-987654",
		"JWT_SIGN": "jwt-signing-key-material-abcdef123456",
	})
	m.SetOutputRedactor(func(string) *secrets.Redactor { return red })
	rs := &runningScript{
		status: protocol.ScriptStatus{WorkspaceID: "ws", ScriptID: "dev", Running: true},
	}
	w := &scriptLogWriter{m: m, rs: rs}
	seed := []byte(strings.Repeat("INFO [server] handled GET /api/v1/workspaces 200 OK in 1.2ms\n", 600))
	_, _ = w.Write(seed)
	chunk := []byte("INFO [server] handled GET /api/v1/workspaces 200 OK in 1.2ms\n")

	b.SetBytes(int64(len(chunk)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := w.Write(chunk); err != nil {
			b.Fatal(err)
		}
	}
	if lastLen == 0 {
		b.Fatal("expected non-empty tail")
	}
}
