//go:build !js

package settings

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func DarkModeVisualAcceptance(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{
			DaemonURL:         d.WSURL(),
			AutoStartLocal:    false,
			InitialAppearance: "dark",
			SkipFirstRun:      true,
		})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language": `{"version":0,"value":"en"}`,
	}))
	fixture.OpenJournal(app)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Screenshot("15-desktop-dark-welcome")
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	fixture.ToggleReviewSplit(app)
	app.WaitFor("id:split-pane-host", 3*time.Second)
	app.WaitFor("id:diff-file-main.go >> id:diff-viewer", 5*time.Second)
	app.Screenshot("16-desktop-dark-chat-diff-split")

	// Also verify live interactive Ghostty terminal in dark mode with real shell command output.
	fixture.ToggleReviewSplit(app)
	fixture.ShowToolPane(app, "terminal")
	app.WaitFor("id:btn-kill-terminal", 5*time.Second)
	app.WaitFor("id:terminal-active", 5*time.Second)
	app.Type("id:terminal-active", "git status -s && echo KAJI_TERM_OK")
	app.Key("enter")
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if !fixture.Poll(10*time.Second, func() bool {
		ws, err := cl.ListWorkspaces(ctx, false)
		if err != nil || len(ws) == 0 {
			return false
		}
		terms, err := cl.ListTerminals(ctx, ws[0].ID)
		if err != nil || len(terms) == 0 {
			return false
		}
		res, err := cl.CaptureTerminalLines(ctx, protocol.TerminalCaptureRequest{TerminalID: terms[0].ID})
		return err == nil && strings.Contains(res.Output, "KAJI_TERM_OK")
	}) {
		t.Fatal("terminal did not print KAJI_TERM_OK")
	}
	app.Settle()
	app.Screenshot("17-desktop-dark-terminal")
}

func ProviderCatalogVisualAcceptance(t *testing.T) {
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	// Keep the host's own skills and provider settings out of the screenshots.
	t.Setenv("HOME", t.TempDir())
	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// The session configuration's mode and thinking submenus come from the provider snapshot.
	app.Press("id:composer-config")
	app.Press("id:composer-mode")
	app.WaitFor("id:composer-mode-plan", 3*time.Second)
	app.Settle()
	app.Screenshot("provider-catalog/composer-mode")
	app.Press("id:composer-mode-plan")
	app.WaitForGone("id:composer-mode-plan", 2*time.Second)
	app.WaitFor("id:composer-config-face >> text:/Plan/", 3*time.Second)
	app.Press("id:composer-config")
	app.Press("id:composer-thinking")
	app.WaitFor("id:composer-thinking-high", 3*time.Second)
	app.Press("id:composer-thinking-high")
	app.WaitForGone("id:composer-thinking-high", 2*time.Second)

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "providers")
	app.WaitFor("id:provider-row-claude", 3*time.Second)
	app.Settle()
	app.Screenshot("provider-catalog/settings-providers")

	// Provider detail: diagnostics, model curation and enablement.
	app.Press("id:provider-detail-demo")
	app.WaitFor("id:provider-detail-dialog", 3*time.Second)
	app.Press("id:provider-diagnostic-btn")
	app.WaitFor("id:provider-diagnostic-output", 5*time.Second)
	app.WaitFor("id:provider-model-kaji-fast", 3*time.Second)
	app.Settle()
	app.Screenshot("provider-catalog/provider-detail")
	app.Press("id:provider-enabled-switch")
	app.WaitFor("id:provider-disabled-demo", 5*time.Second)
	app.Press("id:provider-enabled-switch")
	app.WaitForGone("id:provider-disabled-demo", 5*time.Second)
	app.Press("id:provider-detail-close")
	app.WaitForGone("id:provider-detail-dialog", 3*time.Second)

	// ACP preset catalog: add Qwen Code as an `extends: acp` provider.
	app.Press("id:acp-catalog-open")
	app.WaitFor("id:acp-catalog-dialog", 3*time.Second)
	app.WaitFor("id:acp-catalog-add-qwen-code", 5*time.Second)
	app.Type("id:acp-catalog-filter", "qwen")
	app.Settle()
	app.Screenshot("provider-catalog/acp-catalog")
	app.Press("id:acp-catalog-add-qwen-code")
	app.WaitFor("id:provider-row-qwen-code", 5*time.Second)
	app.Press("id:acp-catalog-close")
	app.WaitForGone("id:acp-catalog-dialog", 3*time.Second)

	// Profile editor: edit an existing profile with every field.
	fixture.SelectSettingsSection(app, "profiles")
	app.WaitFor("text:Architect", 3*time.Second)
	app.Settle()
	app.Screenshot("provider-catalog/settings-profiles")
	app.Press("id:profile-save")
	app.WaitFor("id:profile-form-error", 3*time.Second)
	app.Type("id:profile-name-input", "Reviewer")
	app.Type("id:profile-description-input", "Reviews diffs")
	app.Type("id:profile-mcp-input", `{"docs": {"type": "http", "url": "https://example.com/mcp"}}`)
	app.Settle()
	app.Screenshot("provider-catalog/profile-editor")
	app.Press("id:profile-save")
	app.WaitFor("text:Reviews diffs", 5*time.Second)
}

func VoiceDictationVisualAcceptance(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// 1. Realtime voice overlay, a long press on the composer's microphone.
	app.LongPress("id:composer-mic")
	app.WaitFor("id:realtime-voice-overlay", 3*time.Second)
	app.WaitFor("id:voice-volume-meter", 3*time.Second)
	app.Press("id:voice-overlay-mute")
	app.Settle()
	app.Screenshot("voice-overlay")
	app.Press("id:voice-overlay-mute")
	app.Settle()
	app.Press("id:voice-overlay-end")
	app.WaitForGone("id:realtime-voice-overlay", 2*time.Second)

	// 2. Settings > Voice.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	app.Press("id:settings-nav-voice")
	app.WaitFor("id:settings-voice-mode-switch", 3*time.Second)
	app.WaitFor("id:settings-voice-session-switch", 3*time.Second)
	app.WaitFor("id:settings-voice-language", 3*time.Second)
	app.WaitFor("id:local-model-row-whisper-base-en", 5*time.Second)
	app.WaitFor("id:local-model-download-whisper-base-en", 3*time.Second)
	app.Press("id:settings-voice-session-switch")
	if state.LocalVoiceSupported {
		app.Press("id:settings-dictation-engine")
		app.Press("id:dictation-x-asr")
		app.WaitFor("text:X-ASR · zh / en", 3*time.Second)
	}
	app.Settle()
	app.Screenshot("settings-voice")
}

func ShortcutOverridesRebind(t *testing.T) {
	// A stored override moves the command center from mod+k to mod+alt+j (Paseo shortcut-override-store).
	app := fixture.StartShellTestApp(t, state.BootOptions{SkipFirstRun: true}, fixture.EnglishStorage(map[string]string{
		"kaji.shortcutOverrides": `{"version":0,"value":{"command-center.toggle":"mod+alt+j","theme.cycle":""}}`,
	}))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Key("mod+k")
	app.Settle()
	if app.Exists("id:command-center-palette") {
		t.Fatal("the default key still opens the command center after a rebind")
	}
	app.Key("mod+alt+j")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:command-center-palette", 2*time.Second)

	app.Press("id:nav-settings")
	app.Press("id:settings-nav-shortcuts")
	app.WaitFor("id:shortcut-key-theme.cycle >> text:Unassigned", 3*time.Second)
	app.Press("id:shortcut-reset-command-center.toggle")
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
}

// walkOnboarding presses Next on every page of a fresh client's wizard once that page shows, so the company step's save finishes before the wizard moves on, and waits for the wizard to close.
func walkOnboarding(app *nsgotest.App) {
	for _, page := range []string{"onboarding-languages", "onboarding-company", "theme-picker", "onboarding-providers", "onboarding-add-project", "onboarding-pair"} {
		app.WaitFor("id:onboarding-dialog >> id:"+page, 5*time.Second)
		switch page {
		case "onboarding-providers", "onboarding-add-project", "onboarding-pair":
			app.Settle()
			app.Screenshot("onboarding/" + page)
		}
		app.Press("id:onboarding-next")
	}
	app.WaitForGone("id:onboarding-dialog", 3*time.Second)
}

func FirstRunOnboarding(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	// A fresh client opens onboarding once the host connects and walks every step on its defaults: Next on the company saves the default company, and Finish marks the release notes as seen.
	d := fixture.StartTestDaemon(t)
	app := fixture.StartShellTestAppOn(t, d, state.BootOptions{}, nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:onboarding-dialog", 10*time.Second)
	walkOnboarding(app)
	app.WaitFor("id:home-surface", 5*time.Second)
	if p, _ := fixture.StudioCompany(t, d); p.Revision != 1 || p.Kind != protocol.StudioKindGame || p.Floors != protocol.StudioFloors || p.Hires != protocol.MaxStudioHires || p.Language != "en" {
		t.Fatalf("finishing on the defaults saved %+v", p)
	}
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
}
