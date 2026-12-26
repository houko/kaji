//go:build !js

package acceptance

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var (
	englishPhrase = regexp.MustCompile(`\b[A-Za-z][a-z]+ [a-z]{2,}\b`)
	cjk           = regexp.MustCompile(`[\p{Han}\p{Hiragana}\p{Katakana}]`)
	// seededContent is what the test and the demo agent wrote, which no locale translates: the prompt, the bot's purpose, the session's reply, which a control room row shows after its project, and the checkout's text.
	seededContent = regexp.MustCompile(`^(?:\S+\x{2060}\x{FFFC})?(Draft the release notes|Reproduces incoming bugs|Localised everywhere\.|Analysis for |Received prompt: |Workspace root: |// Ready for follow-up)`)
)

// signInCommand reports whether s is what a user types to sign in to a forge, which Settings shows while its command-line tool is not signed in, as in a scenario's own home.
func signInCommand(s string) bool {
	return slices.ContainsFunc(protocol.ForgeDefinitions, func(d protocol.ForgeDefinition) bool { return s == d.SignInCommand })
}

// untranslated returns the visible texts, accessibility labels and placeholders that read as English prose in a CJK locale (two or more words and no CJK character), less the seeded content and commands.
func untranslated(app *nsgotest.App) []string {
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || cjk.MatchString(s) || !englishPhrase.MatchString(s) || seededContent.MatchString(s) || signInCommand(s) || slices.Contains(out, s) {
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

// AcceptMobileI18nPhone walks a 390×844 phone in Simplified Chinese: the tab bar's pages, a workspace's conversation with a message's actions, the steps and the Git and Changes pages, the ＋ dispatch sheet, every More destination and every Settings section, checking each for English leftovers and overflowing text; then it switches the language to Japanese from Settings and the tab bar follows.
func AcceptMobileI18nPhone(t *testing.T) {
	const w = 390
	app, cl, ws := fixture.AcceptI18nApp(t, "zh-Hans", w, 844, core.IdiomPhone)
	shot := func(name string) { app.Settle(); app.Screenshot("accept-mobile-i18n/phone-" + name) }

	// 1. The control room with the tab bar, every tab named in Chinese.
	app.WaitFor("id:control-room-surface", 5*time.Second)
	app.WaitFor("id:tabbar", 3*time.Second)
	fixture.TabSelected(t, app, "tab-control")
	localizedLabel(t, app, "id:open-settings")
	for _, tab := range []string{"tab-control", "tab-spaces", "tab-team", "tab-hosts"} {
		localizedLabel(t, app, fixture.MobileTabSelector(tab))
	}
	app.WaitFor("id:tab-bar >> text:团队", 3*time.Second)
	acceptLocalized(t, app, "control", w)
	shot("01-control")

	// 2. Spaces lists the workspace; its row opens the workspace over the tab bar.
	fixture.PressMobileTab(app, "tab-spaces")
	app.WaitFor("id:spaces-surface", 3*time.Second)
	fixture.TabSelected(t, app, "tab-spaces")
	fixture.RevealRow(app, ws.Workspace.ID)
	acceptLocalized(t, app, "spaces", w)
	shot("02-spaces")
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	app.WaitForGone("id:tab-bar", 3*time.Second)
	app.WaitFor("id:assistant-message", 10*time.Second)
	app.WaitFor("id:thread-diff", 10*time.Second)
	for _, sel := range []string{"id:btn-mobile-back", "id:thread-diff", "id:thread-steps", "id:composer-add"} {
		localizedLabel(t, app, sel)
		if f := app.Find(sel).WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > w {
			t.Errorf("%s is off the %dpt screen: %+v", sel, w, f)
		}
	}
	acceptLocalized(t, app, "workspace", w)
	shot("03-workspace-chat")

	// 3. A long press names a reply's actions in the app's language.
	app.LongPress("id:assistant-message >> nth=0")
	app.WaitFor("id:message-copy", 3*time.Second)
	acceptLocalized(t, app, "message actions", w)
	shot("04-message-actions")
	app.Back()
	app.WaitForGone("id:message-copy", 3*time.Second)
	app.Press("id:thread-steps")
	app.WaitFor("id:thread-steps-sheet >> id:thread-step >> nth=0", 3*time.Second)
	shot("05-steps")
	app.Back()
	app.WaitForGone("id:thread-steps-sheet >> id:thread-step >> nth=0", 3*time.Second)

	// 4. The header is one row; Git opens as a page whose back is the chat.
	if h := app.Find("id:mobile-workspace-header").WindowFrame().Size.Height; h > 64 {
		t.Errorf("the phone workspace header is %vpt tall, want one row", h)
	}
	app.Key("mod+alt+5")
	app.WaitFor("id:phone-pane-git", 3*time.Second)
	localizedLabel(t, app, "id:btn-mobile-back")
	acceptLocalized(t, app, "git page", w)
	shot("07-git")
	app.Press("id:btn-mobile-back")
	app.WaitForGone("id:phone-pane-git", 3*time.Second)

	// 5. The diff stat opens Review as a page with the changed file.
	app.Press("id:thread-diff")
	app.WaitFor("id:phone-pane-diff >> id:pane-diff", 5*time.Second)
	app.WaitFor("id:phone-pane-diff >> text:README.md >> nth=0", 5*time.Second)
	acceptLocalized(t, app, "review page", w)
	shot("08-review")
	app.Back()
	app.WaitForGone("id:phone-pane-diff", 3*time.Second)

	// 6. Back leaves the workspace for Spaces, where it was opened.
	fixture.ExpireToasts(app)
	app.Back()
	app.WaitFor("id:spaces-surface", 3*time.Second)
	fixture.TabSelected(t, app, "tab-spaces")

	// 7. The compose key opens the workspace composer over Spaces.
	fixture.PressCompose(app)
	app.WaitFor("id:home-dispatch", 3*time.Second)
	acceptLocalized(t, app, "home dispatch", w)
	shot("09-home-dispatch")
	app.Back()
	app.WaitForGone("id:home-dispatch", 3*time.Second)

	// The Hosts tab and the page of a computer.
	fixture.PressMobileTab(app, "tab-hosts")
	app.WaitFor("id:hosts-surface", 3*time.Second)
	acceptLocalized(t, app, "hosts", w)
	shot("09b-hosts")
	app.Press("id:host-card-local")
	app.WaitFor("id:host-page", 3*time.Second)
	acceptLocalized(t, app, "host", w)
	shot("09c-host")
	app.Back()
	app.WaitForGone("id:host-page", 3*time.Second)

	// 8. The settings list opens the computer's own pages; each opens in its place and back returns to the list.
	fixture.PressMobileTab(app, "tab-settings")
	app.WaitFor("id:more-surface", 3*time.Second)
	app.WaitFor("id:more-projects", 5*time.Second)
	acceptLocalized(t, app, "more", w)
	shot("10-more")
	for _, dest := range []struct{ item, screen, name string }{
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
	app.WaitFor("id:more-list", 3*time.Second)
	// Under -target the app keeps the platform's idiom (nsgotest.Idiom applies headless only), so a narrow Mac window has its keyboard and lists Shortcuts, as it should.
	if fixture.Headless() {
		app.WaitForGone("id:settings-nav-"+state.SettingsShortcuts, 3*time.Second)
	}
	for _, sec := range state.SettingsSections {
		if sec.ID == state.SettingsShortcuts {
			continue
		}
		fixture.SelectSettingsSection(app, sec.ID)
		app.WaitFor("id:settings-page-"+sec.ID, 3*time.Second)
		if !slices.Contains(dataSections, sec.ID) {
			acceptLocalized(t, app, "settings "+sec.ID, w)
		}
		app.Back()
		// A grouped section opens from its group's page, so back passes that first.
		if sec.Group != "" && sec.Group != state.SettingsGroupGeneral {
			app.WaitFor("id:settings-group", 3*time.Second)
			app.Back()
		}
		app.WaitFor("id:more-list", 3*time.Second)
	}
	app.ScrollIntoView("id:settings-nav-" + state.SettingsGeneral)
	app.Press("id:settings-nav-" + state.SettingsGeneral)
	app.WaitFor("id:settings-page-"+state.SettingsGeneral, 3*time.Second)
	shot("15-settings-general")
	app.Press("id:settings-language-select")
	app.Press("role:button 日本語")
	app.WaitUntil(5*time.Second, func() bool { v, _ := app.Storage().GetItem("kaji.language"); return strings.Contains(v, `"ja"`) })
	app.Back()
	app.WaitFor("id:more-surface", 3*time.Second)
	app.WaitFor("id:more-surface >> text:設定", 5*time.Second)
	app.WaitFor("id:more-list >> text:一般", 3*time.Second)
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

// AcceptMobileI18nDesktop walks the desktop's main screens at 1280×820 in Simplified Chinese and Japanese: Home, a workspace's chat and diff, Fleet, Automations with a new schedule's form, a bot and every Settings section, checking each for English leftovers.
func AcceptMobileI18nDesktop(t *testing.T) {
	for _, tc := range []struct{ lang, readAloud, viewDiff string }{
		{"zh-Hans", "朗读", "查看差异"},
		{"ja", "読み上げ", "差分を表示"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			const w = 1280
			app, _, ws := fixture.AcceptI18nApp(t, tc.lang, w, 820, core.IdiomDesktop)
			shot := func(name string) { app.Settle(); app.Screenshot("accept-mobile-i18n/desktop-" + tc.lang + "-" + name) }
			app.WaitFor("id:home-surface", 5*time.Second)
			acceptLocalized(t, app, "home", w)
			shot("01-home")

			fixture.RevealRow(app, ws.Workspace.ID)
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
				fixture.SelectSettingsSection(app, sec.ID)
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
