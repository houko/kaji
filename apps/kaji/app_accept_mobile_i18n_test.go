//go:build !js

package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/server"
	"github.com/yldm/kaji/packages/protocol"
)

// acceptI18nApp starts a daemon with a git project, a demo bot and a finished demo workspace whose checkout has uncommitted changes, then the app at w×h in idiom with its language set to lang.
func acceptI18nApp(t *testing.T, lang string, w, h core.Points, idiom core.Idiom) (*nsgotest.App, *client.Client, protocol.CreateWorkspaceResponse) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	repo := filepath.Join(t.TempDir(), "i18n-repo")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitT(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# i18n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitT(t, repo, "add", "-A")
	runGitT(t, repo, "commit", "-m", "initial")
	cl := dialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Bug Triage", Handle: "triage", Purpose: "Reproduces incoming bugs", Provider: "demo"}); err != nil {
		t.Fatal(err)
	}
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "release-notes", InitialAgent: &protocol.AgentConfig{Provider: "demo"}, InitialPrompt: "Draft the release notes"})
	if err != nil || ws.Agent == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, ws.Agent.ID, 15000); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# i18n\n\nLocalised everywhere.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(w, h), nsgotest.Idiom(idiom), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"` + lang + `"}`}))
	return app, cl, ws
}

var (
	englishPhrase = regexp.MustCompile(`\b[A-Za-z][a-z]+ [a-z]{2,}\b`)
	cjk           = regexp.MustCompile(`[\p{Han}\p{Hiragana}\p{Katakana}]`)
	// seededContent is what the test and the demo agent wrote, which no locale translates: the prompt, the bot's purpose, the agent's reply and the checkout's text.
	seededContent = regexp.MustCompile(`^(Draft the release notes|Reproduces incoming bugs|Localised everywhere\.|Analysis for |Received prompt: |Workspace root: |// Ready for follow-up)`)
)

// untranslated returns the visible texts, accessibility labels and placeholders that read as English prose in a CJK locale (two or more words and no CJK character), less the seeded content.
func untranslated(app *nsgotest.App) []string {
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || cjk.MatchString(s) || !englishPhrase.MatchString(s) || seededContent.MatchString(s) || slices.Contains(out, s) {
			return
		}
		out = append(out, s)
	}
	for _, s := range app.Texts() {
		add(s)
	}
	for _, v := range app.Query("label:/[a-z]{2,} [a-z]{2,}/") {
		add(v.Props.Label)
	}
	for _, v := range app.Query("role:textbox") {
		add(v.Input.Placeholder)
	}
	return out
}

// overflowing returns the texts that leave the window's width w, other than those in a horizontal scroll view, which the user scrolls to.
func overflowing(app *nsgotest.App, w core.Points) []string {
	var out []string
	for _, v := range app.Query("text:/\\p{L}/") {
		f := v.WindowFrame()
		if f.Size.Width <= 0 || f.Size.Height <= 0 || (f.Origin.X >= -1 && f.Origin.X+f.Size.Width <= w+1) {
			continue
		}
		scrolled := false
		for p := v.Parent; p != nil && !scrolled; p = p.Parent {
			scrolled = p.Kind == nsgotest.KindScroll && p.Scroll.Horizontal
		}
		if !scrolled {
			out = append(out, v.Text)
		}
	}
	return out
}

// dataSections are Settings' sections that list what the daemon and its plugins describe in their own words (providers, profiles, skills, built-in prompts, plugins), which the app's catalogs do not cover.
var dataSections = []string{state.SettingsProviders, state.SettingsProfiles, state.SettingsPrompts, state.SettingsPlugins}

// acceptLocalized fails the test when the screen name shows English text in a CJK locale or a text overflows the window's width w.
func acceptLocalized(t *testing.T, app *nsgotest.App, name string, w core.Points) {
	t.Helper()
	app.Settle()
	if en := untranslated(app); len(en) > 0 {
		t.Errorf("%s shows untranslated text: %q", name, en)
	}
	if of := overflowing(app, w); len(of) > 0 {
		t.Errorf("%s: texts overflow the %vpt window: %q", name, w, of)
	}
}

// localizedLabel fails the test unless selector's accessibility label is in a CJK script.
func localizedLabel(t *testing.T, app *nsgotest.App, selector string) {
	t.Helper()
	if l := app.WaitFor(selector, 5*time.Second).Props.Label; !cjk.MatchString(l) {
		t.Errorf("%s is labelled %q, not in the app's language", selector, l)
	}
}

// TestKajiAcceptMobileI18nPhone walks a 390×844 phone in Simplified Chinese: the tab bar's pages, a workspace with its pane picker, ⋯ menu, Files and Review sheet, the ＋ dispatch sheet, every More destination and every Settings section, checking each for English leftovers and overflowing text; then it switches the language to Japanese from Settings and the tab bar follows.
func TestKajiAcceptMobileI18nPhone(t *testing.T) {
	const w = 390
	app, cl, ws := acceptI18nApp(t, "zh-Hans", w, 844, core.IdiomPhone)
	shot := func(name string) { app.Settle(); app.Screenshot("accept-mobile-i18n/phone-" + name) }

	// 1. Home with the tab bar, every tab named in Chinese.
	app.WaitFor("id:home-surface", 5*time.Second)
	app.WaitFor("id:tabbar", 3*time.Second)
	tabSelected(t, app, "tab-home")
	for i := range 3 {
		localizedLabel(t, app, mobileTabSelector(i))
	}
	app.WaitFor("id:tab-bar >> text:主页", 3*time.Second)
	acceptLocalized(t, app, "home", w)
	shot("01-home")

	// 2. Spaces lists the workspace; its row opens the workspace over the tab bar.
	pressMobileTab(app, 1)
	app.WaitFor("id:spaces-surface", 3*time.Second)
	tabSelected(t, app, "tab-spaces")
	revealRow(app, ws.Workspace.ID)
	acceptLocalized(t, app, "spaces", w)
	shot("02-spaces")
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	app.WaitForGone("id:tab-bar", 3*time.Second)
	app.WaitFor("id:ws-mobile-review", 10*time.Second)
	if got := app.Find("id:mobile-workspace-title").Text; got != "release-notes" {
		t.Fatalf("mobile header title = %q", got)
	}
	// The reply's actions are named in the app's language.
	for _, l := range []string{"复制", "朗读", "从此处分叉", "回退到此处"} {
		app.WaitFor("label:"+l, 3*time.Second)
	}
	for _, sel := range []string{"id:btn-mobile-back", "id:ws-mobile-review", "id:mobile-pane-switcher"} {
		localizedLabel(t, app, sel)
	}
	for _, sel := range []string{"id:btn-mobile-back", "id:ws-mobile-more", "id:ws-mobile-review"} {
		if f := app.Find(sel).WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > w {
			t.Errorf("%s is off the %dpt screen: %+v", sel, w, f)
		}
	}
	acceptLocalized(t, app, "workspace", w)
	shot("03-workspace-chat")

	// 3. The pane picker shows Diff in the main view and back to Chat.
	app.Press("id:btn-mobile-pane-switcher")
	app.WaitFor("id:mobile-tab-diff", 3*time.Second)
	acceptLocalized(t, app, "pane picker", w)
	shot("04-pane-picker")
	app.Press("id:mobile-tab-diff")
	app.WaitForGone("id:mobile-tab-diff", 3*time.Second)
	app.WaitFor("id:pane-diff", 5*time.Second)
	acceptLocalized(t, app, "diff pane", w)
	shot("05-diff-pane")
	app.Press("id:btn-mobile-pane-switcher")
	app.Press("id:mobile-tab-chat")
	app.WaitForGone("id:pane-diff", 3*time.Second)

	// 4. ⋯ lists the sheets and actions by name; Git opens as a sheet that closes back to the chat.
	app.Press("id:ws-mobile-more")
	app.WaitFor("id:ws-mobile-pane-git", 3*time.Second)
	for _, item := range []string{"ws-mobile-pane-git", "ws-mobile-pane-terminal", "ws-mobile-files", "ws-mobile-pane-browser", "ws-mobile-pane-scripts"} {
		app.WaitFor("id:"+item, 3*time.Second)
	}
	acceptLocalized(t, app, "workspace more menu", w)
	shot("06-workspace-more")
	app.Press("id:ws-mobile-pane-git")
	app.WaitFor("id:pane-sheet", 3*time.Second)
	localizedLabel(t, app, "id:pane-sheet-close")
	acceptLocalized(t, app, "git sheet", w)
	shot("07-git-sheet")
	app.Press("id:pane-sheet-close")
	app.WaitForGone("id:pane-sheet", 3*time.Second)

	// 5. The diff stat opens Review as a sheet with the changed file.
	app.Press("id:ws-mobile-review")
	app.WaitFor("id:pane-sheet >> id:pane-diff", 5*time.Second)
	app.WaitFor("id:pane-sheet >> text:README.md >> nth=0", 5*time.Second)
	acceptLocalized(t, app, "review sheet", w)
	shot("08-review-sheet")
	app.Back()
	app.WaitForGone("id:pane-sheet", 3*time.Second)

	// 6. Back leaves the workspace for Spaces, where it was opened.
	expireToasts(app)
	app.Back()
	app.WaitFor("id:spaces-surface", 3*time.Second)
	tabSelected(t, app, "tab-spaces")

	// 7. Spaces' ＋ goes to Home's dispatch bar; back returns to Home's root.
	app.Press("id:sidebar-new")
	app.WaitFor("id:home-dispatch", 3*time.Second)
	acceptLocalized(t, app, "home dispatch", w)
	shot("09-home-dispatch")

	// 8. More lists every destination; each opens in its place and back returns to the list.
	pressMobileTab(app, 2)
	app.WaitFor("id:more-surface", 3*time.Second)
	app.WaitFor("id:more-bots", 5*time.Second)
	acceptLocalized(t, app, "more", w)
	shot("10-more")
	for _, dest := range []struct{ item, screen, name string }{
		{"more-bots", "id:screen-bots", "11-bots"},
		{"more-fleet", "id:screen-fleet", "12-fleet"},
		{"more-automations", "id:automations-surface", "13-automations"},
		{"more-projects", "id:screen-projects", "14-projects"},
	} {
		app.Press("id:" + dest.item)
		app.WaitFor(dest.screen, 5*time.Second)
		app.WaitFor("id:btn-mobile-back", 3*time.Second)
		acceptLocalized(t, app, dest.item, w)
		shot(dest.name)
		app.Back()
		app.WaitFor("id:more-surface", 3*time.Second)
	}

	// 9. Settings: the list of sections, each section's page pushed over it and back; the language switches to Japanese live. A phone has no keyboard, so Shortcuts is not listed.
	app.Press("id:more-settings")
	app.WaitFor("id:settings-section-list", 3*time.Second)
	app.WaitForGone("id:settings-nav-"+state.SettingsShortcuts, 3*time.Second)
	for _, sec := range state.SettingsSections {
		if sec.ID == state.SettingsShortcuts {
			continue
		}
		app.ScrollIntoView("id:settings-nav-" + sec.ID)
		app.Press("id:settings-nav-" + sec.ID)
		app.WaitFor("id:settings-page-"+sec.ID, 3*time.Second)
		if !slices.Contains(dataSections, sec.ID) {
			acceptLocalized(t, app, "settings "+sec.ID, w)
		}
		app.Back()
		app.WaitFor("id:settings-section-list", 3*time.Second)
	}
	app.ScrollIntoView("id:settings-nav-" + state.SettingsGeneral)
	app.Press("id:settings-nav-" + state.SettingsGeneral)
	app.WaitFor("id:settings-page-"+state.SettingsGeneral, 3*time.Second)
	shot("15-settings-general")
	app.Press("id:settings-language-select")
	app.Press("role:option 日本語")
	app.WaitUntil(5*time.Second, func() bool { v, _ := app.Storage().GetItem("kaji.language"); return strings.Contains(v, `"ja"`) })
	app.Back()
	app.WaitFor("id:settings-section-list", 3*time.Second)
	app.Back()
	app.WaitFor("id:more-surface", 3*time.Second)
	app.WaitFor("id:tab-bar >> text:その他", 5*time.Second)
	app.WaitFor("id:more-list >> text:設定", 3*time.Second)
	acceptLocalized(t, app, "more in Japanese", w)
	shot("16-more-ja")

	// The daemon kept the workspace the walk opened and closed.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(list) != 1 || list[0].ID != ws.Workspace.ID {
		t.Fatalf("workspaces after the walk: %v %+v", err, list)
	}
}

// TestKajiAcceptMobileI18nDesktop walks the desktop's main screens at 1280×820 in Simplified Chinese and Japanese: Home, a workspace's chat and diff, Fleet, Automations with a new schedule's form, a bot and every Settings section, checking each for English leftovers.
func TestKajiAcceptMobileI18nDesktop(t *testing.T) {
	for _, tc := range []struct{ lang, readAloud, viewDiff string }{
		{"zh-Hans", "朗读", "查看差异"},
		{"ja", "読み上げ", "差分を表示"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			const w = 1280
			app, _, ws := acceptI18nApp(t, tc.lang, w, 820, core.IdiomDesktop)
			shot := func(name string) { app.Settle(); app.Screenshot("accept-mobile-i18n/desktop-" + tc.lang + "-" + name) }
			app.WaitFor("id:home-surface", 5*time.Second)
			acceptLocalized(t, app, "home", w)
			shot("01-home")

			revealRow(app, ws.Workspace.ID)
			app.Press("id:ws-row-" + ws.Workspace.ID)
			app.WaitFor("id:workspace-surface", 5*time.Second)
			app.WaitFor("label:"+tc.readAloud, 5*time.Second)
			app.WaitFor("id:composer-diff-pill", 10*time.Second)
			if l := app.Find("id:composer-diff-pill").Props.Label; l != tc.viewDiff {
				t.Errorf("diff pill labelled %q, want %q", l, tc.viewDiff)
			}
			acceptLocalized(t, app, "workspace", w)
			shot("02-workspace")

			app.Press("id:composer-diff-pill")
			app.WaitFor("id:pane-diff", 5*time.Second)
			app.WaitFor("id:pane-diff >> text:README.md >> nth=0", 5*time.Second)
			acceptLocalized(t, app, "diff", w)
			shot("03-diff")

			app.Press("id:nav-fleet")
			app.WaitFor("id:screen-fleet", 5*time.Second)
			acceptLocalized(t, app, "fleet", w)
			shot("04-fleet")

			app.Press("id:nav-automations")
			app.WaitFor("id:schedules-new-btn", 5*time.Second)
			acceptLocalized(t, app, "automations", w)
			shot("05-automations")
			app.Press("id:schedules-new-btn")
			app.WaitFor("id:sched-name", 5*time.Second)
			for _, sel := range []string{"id:sched-name", "id:sched-prompt"} {
				if p := app.Find(sel).Input.Placeholder; !cjk.MatchString(p) {
					t.Errorf("%s placeholder %q is not in the app's language", sel, p)
				}
			}
			acceptLocalized(t, app, "new schedule", w)
			shot("06-new-schedule")
			app.Press("id:schedules-new-btn")
			app.WaitForGone("id:sched-name", 3*time.Second)

			app.Press("id:sidebar-bot-triage")
			app.WaitFor("id:bot-workspace", 5*time.Second)
			acceptLocalized(t, app, "bot", w)
			shot("07-bot")

			app.Press("id:nav-settings")
			app.WaitFor("id:screen-settings", 5*time.Second)
			for _, sec := range state.SettingsSections {
				app.Press("id:settings-nav-" + sec.ID)
				app.WaitFor("id:settings-page-"+sec.ID, 3*time.Second)
				if !slices.Contains(dataSections, sec.ID) {
					acceptLocalized(t, app, "settings "+sec.ID, w)
				}
			}
			app.Press("id:settings-nav-" + state.SettingsGeneral)
			shot("08-settings")
		})
	}
}
