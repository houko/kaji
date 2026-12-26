//go:build !js && !ios && !android

package service

import (
	"fmt"
	"testing"
)

func BenchmarkRenderJob(b *testing.B) {
	env := make([]string, 0, 80)
	for i := range 80 {
		env = append(env, fmt.Sprintf("ENV_VAR_%02d=/usr/local/bin:/opt/homebrew/bin/value-%d&mode=1", i, i))
	}
	argv := []string{"/usr/local/bin/kaji", "daemon", "start", "--home", "/Users/dev/.kaji"}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := renderJob(Label+".bench", "/Users/dev/workspace", argv, env)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkDesktopEnv(b *testing.B) {
	env := make([]string, 0, 80)
	for i := range 80 {
		switch i % 8 {
		case 0:
			env = append(env, fmt.Sprintf("SSH_AUTH_SOCK=/tmp/ssh-%d", i))
		case 1:
			env = append(env, fmt.Sprintf("XPC_SERVICE_NAME=com.apple.%d", i))
		default:
			env = append(env, fmt.Sprintf("APP_VAR_%02d=value-%d", i, i))
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := desktopEnv(env)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func TestRenderJobAndDesktopEnvParity(t *testing.T) {
	env := []string{"SSH_AUTH_SOCK=/tmp/s", "XPC_FLAGS=0x0", "PATH=/usr/bin:/bin", "SPECIAL=a&b<c>"}
	filtered := desktopEnv(env)
	if len(filtered) != 2 || filtered[0] != "PATH=/usr/bin:/bin" || filtered[1] != "SPECIAL=a&b<c>" {
		t.Fatalf("desktopEnv = %+v", filtered)
	}
	plist := renderJob("dev.yldm.kaji.test", "/tmp/dir", []string{"/bin/echo", "hi"}, filtered)
	want := "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" +
		"<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n" +
		"<plist version=\"1.0\">\n" +
		"<dict>\n" +
		"<key>Label</key>\n<string>dev.yldm.kaji.test</string>\n" +
		"<key>RunAtLoad</key>\n<true/>\n" +
		"<key>AbandonProcessGroup</key>\n<true/>\n" +
		"<key>WorkingDirectory</key>\n<string>/tmp/dir</string>\n" +
		"<key>ProgramArguments</key>\n<array>\n<string>/bin/echo</string>\n<string>hi</string>\n</array>\n" +
		"<key>EnvironmentVariables</key>\n<dict>\n<key>PATH</key>\n<string>/usr/bin:/bin</string>\n<key>SPECIAL</key>\n<string>a&amp;b&lt;c&gt;</string>\n</dict>\n" +
		"</dict>\n</plist>\n"
	if plist != want {
		t.Fatalf("renderJob mismatch:\ngot:\n%s\nwant:\n%s", plist, want)
	}
}
