package protocol

import (
	"path"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNotificationSoundPreferences(t *testing.T) {
	def := ParseNotificationPreferences(nil)
	if def.Sound != NotificationSoundSystem || def.Volume != DefaultNotificationVolume {
		t.Fatalf("defaults: sound %q volume %v", def.Sound, def.Volume)
	}
	got := ParseNotificationPreferences([]byte(`{"sound":"chime","volume":0.25}`))
	if got.Sound != NotificationSoundChime || got.Volume != 0.25 || !NotificationSoundIsBuiltin(got.Sound) {
		t.Fatalf("builtin sound: %+v", got)
	}
	got = ParseNotificationPreferences([]byte(`{"sound":" /sounds/ding.m4a ","volume":3}`))
	if got.Sound != "/sounds/ding.m4a" || got.Volume != 1 || NotificationSoundIsBuiltin(got.Sound) {
		t.Fatalf("file sound and clamped volume: %+v", got)
	}
	if got := ParseNotificationPreferences([]byte(`{"sound":"","volume":-1}`)); got.Sound != NotificationSoundSystem || got.Volume != 0 {
		t.Fatalf("blank sound and negative volume: %+v", got)
	}
}

func TestNotificationIdentities(t *testing.T) {
	if SessionNotificationID("a1") != "session:a1" || TerminalNotificationID("w1", "t1") != "terminal:w1:t1" {
		t.Fatal("notification IDs changed; clients and push devices match on them")
	}
	if NotificationActionCategory(NotificationActionPermission) != "session-permission" || NotificationActionCategory("other") != "" {
		t.Fatal("unexpected push category")
	}
	if PermissionOperationText(SessionPermissionRequest{Command: " ls -la ", FilePath: "x"}) != "ls -la" || PermissionOperationText(SessionPermissionRequest{FilePath: "main.go"}) != "main.go" {
		t.Fatal("operation text prefers the command, then the file path")
	}
	if AttachmentUploadPath(`..\..\evil.png`) != ".kaji/uploads/evil.png" || AttachmentUploadPath("shot.png") != ".kaji/uploads/shot.png" {
		t.Fatalf("upload path: %q", AttachmentUploadPath(`..\..\evil.png`))
	}
}

func TestAttachmentUploadPathShortensLongNames(t *testing.T) {
	seen := map[string]bool{}
	for name, ext := range map[string]string{
		strings.Repeat("n", 251) + ".png":   ".png",
		strings.Repeat("n", 250) + ".png":   ".png",
		strings.Repeat("画", 80) + ".txt":    ".txt",
		"x" + strings.Repeat("画", 80):       "",
		"notes." + strings.Repeat("n", 240): "",
	} {
		got := AttachmentUploadPath(name)
		base := path.Base(got)
		if path.Dir(got) != AttachmentUploadDir || len(base) > maxUploadName || !utf8.ValidString(base) || !strings.HasPrefix(name, base[:100]) || !strings.HasSuffix(base, ext) || seen[got] {
			t.Fatalf("upload path of %q: %q", name, got)
		}
		seen[got] = true
	}
	if name := strings.Repeat("n", maxUploadName); AttachmentUploadPath(name) != AttachmentUploadDir+"/"+name {
		t.Fatal("a name that is short enough was changed")
	}
}
