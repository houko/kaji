//go:build !js

package speech

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The client disconnects as soon as it has the reply, while the program still speaks.
func TestLocalSpeechOutlivesTheRequest(t *testing.T) {
	name := "espeak"
	switch runtime.GOOS {
	case "windows":
		t.Skip("the stand-in is a shell script")
	case "darwin":
		name = "say"
	}
	dir := t.TempDir()
	spoken := filepath.Join(dir, "spoken")
	// Like the real programs, the stand-in takes a text that begins with a dash for an option unless "--" comes first.
	script := "#!/bin/sh\n/bin/sleep 0.3\ncase \"$1\" in --) ;; -*) exit 1;; esac\n[ \"$1\" = -- ] && shift\necho \"$1\" > '" + spoken + "'\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// Only the silent stand-in can be found.
	t.Setenv("PATH", dir)
	for _, env := range []string{"OPENAI_API_KEY", "KAJI_VOICE_TTS_PROVIDER"} {
		t.Setenv(env, "")
	}
	svc := NewService(func() protocol.SpeechConfig { return protocol.SpeechConfig{Enabled: true} })
	ctx, cancel := context.WithCancel(t.Context())
	res, err := svc.Synthesize(ctx, protocol.SpeechSynthesizeRequest{Text: "- hello"})
	cancel()
	if err != nil || !res.SpokenLocal {
		t.Fatalf("synthesize = %+v, %v", res, err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if b, _ := os.ReadFile(spoken); string(b) == "- hello\n" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the speech program was stopped with the request or did not get the text")
		}
	}
}
