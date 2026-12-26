package workspace

import (
	"hash/maphash"
	"regexp"
	"strings"

	"github.com/elastic/go-freelru"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

var findPatternCache = func() *freelru.SyncedLRU[string, *regexp.Regexp] {
	seed := maphash.MakeSeed()
	lru, err := freelru.NewSynced[string, *regexp.Regexp](128, func(k string) uint32 {
		return uint32(maphash.String(seed, k))
	})
	if err != nil {
		panic(err)
	}
	return lru
}()

// FindPattern matches the find bar's query as the bar counts it, literally and ignoring case, so Replace and Replace All change exactly the matches the count reports.
func FindPattern(q string) *regexp.Regexp {
	if re, ok := findPatternCache.Get(q); ok {
		return re
	}
	re := regexp.MustCompile("(?i)" + regexp.QuoteMeta(q))
	findPatternCache.Add(q, re)
	return re
}

func IsASCIIString(s string) bool {
	i := 0
	for ; i+8 <= len(s); i += 8 {
		v := uint64(s[i]) | uint64(s[i+1])<<8 | uint64(s[i+2])<<16 | uint64(s[i+3])<<24 |
			uint64(s[i+4])<<32 | uint64(s[i+5])<<40 | uint64(s[i+6])<<48 | uint64(s[i+7])<<56
		if v&0x8080808080808080 != 0 {
			return false
		}
	}
	for ; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func AsciiLowerByte(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

// ReplaceInFile puts with in place of the find bar's first match in the open file, or of all of them.
func ReplaceInFile(app *state.AppState, with string, all bool) {
	q := strings.TrimSpace(app.PaneFindQuery.GetUntracked())
	if q == "" {
		return
	}
	cur := app.OpenFileContent.GetUntracked()
	next := cur
	if all {
		next = FindPattern(q).ReplaceAllLiteralString(cur, with)
	} else if loc := FindPattern(q).FindStringIndex(cur); loc != nil {
		next = cur[:loc[0]] + with + cur[loc[1]:]
	}
	if next != cur {
		app.UpdateOpenFileContent(next)
	}
}
