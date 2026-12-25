//go:build !js && !ios && !android

package sshtunnel

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkParseSSHG(b *testing.B) {
	// Realistic ~120-line output from `ssh -G`
	var sb strings.Builder
	for i := 0; i < 50; i++ {
		sb.WriteString("sendenv LANG LC_*\n")
		sb.WriteString("identityfile ~/.ssh/id_ed25519\n")
	}
	sb.WriteString("user devops\n")
	sb.WriteString("hostname 10.20.30.40\n")
	sb.WriteString("port 2222\n")
	sb.WriteString("forwardagent no\n")
	sb.WriteString("serveraliveinterval 30\n")
	out := []byte(sb.String())

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = parseSSHG(out)
	}
}

func BenchmarkSplitConfigLine(b *testing.B) {
	lines := []string{
		"Host build-box devbox prod-1",
		"  HostName = 10.0.0.5 # internal IP",
		`  IdentityFile "~/my keys/id_ed25519"`,
		"  ServerAliveInterval 30",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = splitConfigLine(lines[i&3])
	}
}

func BenchmarkReadConfigHosts_Repeated(b *testing.B) {
	if _, err := exec.LookPath("ssh"); err != nil {
		b.Skip("ssh not installed")
	}
	dir := b.TempDir()
	cfg := filepath.Join(dir, "config")
	content := `Host build-box devbox
  HostName 10.0.0.5
  User dev
  Port 2222
Host staging
  HostName staging.example.com
  User ops
Host prod-1 prod-2
  HostName 10.0.1.10
  User deploy
Host *
  ServerAliveInterval 30
`
	if err := os.WriteFile(cfg, []byte(content), 0o644); err != nil {
		b.Fatal(err)
	}
	// Warm once so OS file cache is hot
	if _, err := ReadConfigHosts(cfg, dir); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ReadConfigHosts(cfg, dir); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLimitedBufferWrite(b *testing.B) {
	chunk := bytes.Repeat([]byte("debug1: ssh stderr line\n"), 20) // 480 bytes
	var lb limitedBuffer
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = lb.Write(chunk)
	}
}

type plainReader struct{ r io.Reader }

func (p plainReader) Read(b []byte) (int, error) { return p.r.Read(b) }

type plainWriter struct{ w io.Writer }

func (p plainWriter) Write(b []byte) (int, error) { return p.w.Write(b) }

func BenchmarkProxyCopyThroughput(b *testing.B) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 64*1024) // 1 MiB
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = copyProxyStream(plainWriter{io.Discard}, plainReader{bytes.NewReader(payload)})
	}
}

func BenchmarkTargetURI(b *testing.B) {
	t := Target{Host: "devops@build-box.internal", SSHPort: 2222, DaemonPort: 7878}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = t.URI()
	}
}

func TestParseSSHGIndentedAndSubstringTraps(t *testing.T) {
	out := "  user indented-user\r\nproxycommand ssh -W %h:%p user fake\nhostname 10.0.0.9\r\n  port 2202\r\n"
	got := parseSSHG([]byte(out))
	want := ConfigHost{HostName: "10.0.0.9", User: "indented-user", Port: 2202}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
