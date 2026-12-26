//go:build !js

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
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
