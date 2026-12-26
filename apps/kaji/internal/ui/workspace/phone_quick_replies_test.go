//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// TestPhoneQuickRepliesSpeakTheLanguage puts the first reply into the draft in each language of the app.
func TestPhoneQuickRepliesSpeakTheLanguage(t *testing.T) {
	for lang, want := range map[string]string{"en": "Continue", "ja": "続けて", "zh-Hans": "继续"} {
		t.Run(lang, func(t *testing.T) {
			s := startPhone(t, core.Environment{Locale: lang}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
			s.Focus("id:session-composer-input")
			s.WaitFor("id:composer-quick-replies >> text:"+want, 3*time.Second)
			s.Press("id:composer-quick-replies >> text:" + want)
			s.Settle()
			if got := s.Find("id:session-composer-input").Text; got != want {
				t.Fatalf("the draft reads %q, want %q", got, want)
			}
		})
	}
}

// TestPhoneQuickRepliesLeadToTheirList opens the list from the end of the row, on a host that keeps one.
func TestPhoneQuickRepliesLeadToTheirList(t *testing.T) {
	const edit = "id:composer-quick-replies-edit"
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
	s.Focus("id:session-composer-input")
	s.WaitFor("id:composer-quick-replies >> text:Continue", 3*time.Second)
	if s.Exists(edit) {
		t.Fatal("a host that keeps no list offers to edit it")
	}
	info := s.state.ServerInfo.GetUntracked()
	info.Features.QuickReplies = true
	s.state.ServerInfo.Set(info)
	s.WaitFor(edit, 3*time.Second)
	s.ScrollIntoView(edit)
	s.Press(edit)
	s.Settle()
	if nav, section := s.state.ActiveNav.GetUntracked(), s.state.SettingsSection.GetUntracked(); nav != state.NavSettings || section != state.SettingsPrompts {
		t.Fatalf("the pencil opened %v, section %v", nav, section)
	}
}
