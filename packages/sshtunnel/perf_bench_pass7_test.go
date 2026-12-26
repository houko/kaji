//go:build !js && !ios && !android

package sshtunnel

import "testing"

func BenchmarkParseURI(b *testing.B) {
	raw := "ssh://devops@build-box.internal:2222?daemonPort=7878&identityFile=/var/lib/kaji/id_ed25519&knownHostsFile=/var/lib/kaji/known_hosts"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t, err := ParseURI(raw)
		if err != nil || t.SSHPort != 2222 || t.DaemonPort != 7878 {
			b.Fatalf("ParseURI failed: t=%+v err=%v", t, err)
		}
	}
}

func BenchmarkClassifySSHFailure(b *testing.B) {
	stderr := "Warning: Permanently added '[10.0.0.5]:2222' (ED25519) to the list of known hosts.\n" +
		"Failed to add the host to the list of known hosts (/home/user/.ssh/known_hosts).\n" +
		"channel 0: open failed: connect failed: Connection refused\n"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		code, ok := ClassifySSHFailure(stderr)
		if !ok || code != ErrDaemonNotRunning {
			b.Fatalf("ClassifySSHFailure = (%q, %v)", code, ok)
		}
	}
}
