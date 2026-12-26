package forms

import (
	"path"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SessionFileFolder is the folder of file p, "" for one directly in the session's folder.
func SessionFileFolder(p string) string {
	if dir := path.Dir(p); dir != "." {
		return dir
	}
	return ""
}

// SessionFileWhen is when f was changed last, or that it is gone.
func SessionFileWhen(cx *core.Scope, f protocol.SessionFile) string {
	if f.Deleted {
		return locales.ExplorerGitDeleted(cx)
	}
	return SearchDate(cx, f.Timestamp)
}

// SessionFilesEmpty is what stands where no file is listed (tracked).
func SessionFilesEmpty(cx *core.Scope, sf *state.SessionFilesState) string {
	if len(sf.Result.Get().Files) == 0 {
		return locales.SessionFilesNone(cx)
	}
	return locales.ExplorerNoMatches(cx)
}

// SessionFilesOlder says that the list leaves the oldest files out.
func SessionFilesOlder(cx *core.Scope, sf *state.SessionFilesState) string {
	return locales.SessionFilesOlder(cx, strconv.Itoa(len(sf.Result.Get().Files)))
}
