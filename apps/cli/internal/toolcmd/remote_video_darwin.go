//go:build darwin && !ios

package toolcmd

import (
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo-remote/host"
)

// macOS shows the privacy screen from the main thread, which only an init function can keep for the main goroutine.
func init() {
	if slices.Contains(os.Args[1:], remoteVideoUse) {
		runtime.LockOSThread()
	}
}

// privacyText is what this Mac's displays say while a remote session keeps them dark, in the language of whoever is at it.
func privacyText() host.PrivacyText {
	lang := systemLanguage()
	switch {
	case strings.HasPrefix(lang, "zh"):
		return host.PrivacyText{Line: "有人正在远程使用这台电脑，屏幕已遮住", Hint: "按住 Esc 键恢复显示"}
	case strings.HasPrefix(lang, "ja"):
		return host.PrivacyText{Line: "このコンピュータはリモートで使用中のため、画面を隠しています", Hint: "Esc キーを長押しすると表示されます"}
	}
	return host.PrivacyText{Line: "This screen is hidden while someone uses the computer remotely", Hint: "Hold Esc to show it"}
}

func systemLanguage() string {
	if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
		return ""
	}
	langs := objc.ID(objc.GetClass("NSLocale")).Send(objc.RegisterName("preferredLanguages"))
	first := langs.Send(objc.RegisterName("firstObject"))
	return objc.Send[string](first, objc.RegisterName("UTF8String"))
}
