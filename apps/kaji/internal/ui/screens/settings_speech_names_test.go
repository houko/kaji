//go:build !js

package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSpeechEngineNames: an engine is shown by its name and a new one of a newer daemon as the daemon calls it.
func TestSpeechEngineNames(t *testing.T) {
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		for engine, want := range map[string]string{"openai": "OpenAI", "macos-say": "macOS", "parakeet": "parakeet", "": ""} {
			if got := speechEngineName(cx, engine); got != want {
				t.Errorf("%q is shown as %q, want %q", engine, got, want)
			}
		}
		if got := speechEngineName(cx, "native"); got == "native" || got == "" {
			t.Errorf("the system's own recognition is shown as %q", got)
		}
		local := protocol.SpeechStatus{Dictation: &protocol.SpeechSiteStatus{STTProvider: "whisper-cli", STTModel: "base", Language: "ja"}}
		if got := speechSiteSummary(cx, local); got != "whisper.cpp · base · ja" {
			t.Errorf("summary %q", got)
		}
		return core.View{}
	})
}
