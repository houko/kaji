//go:build !js

package bots

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var (
	// skippedSecretFileRe matches key, credential, session, token, and database files that import must refuse.
	skippedSecretFileRe = regexp.MustCompile(`(?i)(^|[/\\])(\.env(\..+)?|.*\.(pem|key|p12|pfx|jks|kdbx|db|db-wal|db-shm|sqlite|sqlite3)|.*(secret|token|credential|auth|cookie|session|keystore|password|id_rsa|id_ed25519).*)$`)

	// secretLinePatterns catch likely secrets inside plain Markdown/YAML/JSON files so they are never copied into a bot's soul or memory.
	secretLinePatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(sk-[a-z0-9_-]{16,}|sk-ant-[a-z0-9_-]{16,}|xox[bpeoa]-[a-z0-9-]{12,}|ghp_[a-z0-9]{20,}|gho_[a-z0-9]{20,}|github_pat_[a-z0-9_]{20,}|lin_api_[a-z0-9]{16,}|AKIA[0-9A-Z]{16})\b`),
		regexp.MustCompile(`(?i)(api[_-]?key|access[_-]?token|refresh[_-]?token|client[_-]?secret|signing[_-]?secret|password|bearer)\s*[:=]\s*["']?[^\s"']{8,}`),
		regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`),
	}

	unsupportedChannelRe = regexp.MustCompile(`(?i)\b(telegram|whatsapp|wechat|signal|imessage)\b`)
	cronLineRe           = regexp.MustCompile(`(?m)^\s*([0-9*/,-]+\s+[0-9*/,-]+\s+[0-9*/,-]+\s+[0-9*/,-]+\s+[0-9*/,-]+)\s+(.+)$`)
)

// IsSensitiveImportPath reports whether relPath should be refused by the bot import reader.
func IsSensitiveImportPath(relPath string) bool {
	return skippedSecretFileRe.MatchString(filepath.ToSlash(relPath))
}

// mayMatchSecretToken is an exact necessary-condition SIMD pre-filter for secretLinePatterns[0]:
// every branch contains sk- or xox[bpeoa]- (anchored on '-'), ghp_/gho_/github_pat_/lin_api_
// (anchored on '_'), or case-insensitive AKIA (anchored on 'k'/'K').
func mayMatchSecretToken(s string) bool {
	n := len(s)
	if n < 19 {
		return false
	}
	// Check '-' anchored prefixes: sk-, sk-ant-, xox[bpeoa]-
	for off := 0; off < n; {
		idx := strings.IndexByte(s[off:], '-')
		if idx < 0 {
			break
		}
		i := off + idx
		if i >= 2 && (s[i-2]|0x20) == 's' && (s[i-1]|0x20) == 'k' {
			return true
		}
		if i >= 4 && (s[i-4]|0x20) == 'x' && (s[i-3]|0x20) == 'o' && (s[i-2]|0x20) == 'x' {
			switch s[i-1] | 0x20 {
			case 'b', 'p', 'e', 'o', 'a':
				return true
			}
		}
		off = i + 1
	}
	// Check '_' anchored prefixes: ghp_, gho_, github_pat_, lin_api_
	for off := 0; off < n; {
		idx := strings.IndexByte(s[off:], '_')
		if idx < 0 {
			break
		}
		i := off + idx
		if i >= 3 && (s[i-3]|0x20) == 'g' && (s[i-2]|0x20) == 'h' {
			c := s[i-1] | 0x20
			if c == 'p' || c == 'o' {
				return true
			}
		}
		if i >= 6 && strings.EqualFold(s[i-6:i], "github") {
			return true
		}
		if i >= 3 && strings.EqualFold(s[i-3:i], "lin") {
			return true
		}
		off = i + 1
	}
	// Check AKIA (case-insensitive) anchored on 'k'/'K'.
	for _, ch := range [2]byte{'k', 'K'} {
		for off := 1; off+2 < n; {
			idx := strings.IndexByte(s[off:], ch)
			if idx < 0 {
				break
			}
			i := off + idx
			if i+2 < n && (s[i-1]|0x20) == 'a' && (s[i+1]|0x20) == 'i' && (s[i+2]|0x20) == 'a' {
				return true
			}
			off = i + 1
		}
	}
	return false
}

func endsWithFoldASCII(s, lowerSuffix string) bool {
	if len(s) < len(lowerSuffix) {
		return false
	}
	start := len(s) - len(lowerSuffix)
	for i := 0; i < len(lowerSuffix); i++ {
		if (s[start+i] | 0x20) != lowerSuffix[i] {
			return false
		}
	}
	return true
}

// mayMatchSecretAssignment is an exact necessary-condition SIMD pre-filter for secretLinePatterns[1]:
// every match has ':' or '=' preceded (ignoring whitespace) by key, token, secret, password, or bearer.
func mayMatchSecretAssignment(s string) bool {
	n := len(s)
	if n < 15 {
		return false
	}
	for _, sep := range [2]byte{':', '='} {
		for off := 0; off < n; {
			idx := strings.IndexByte(s[off:], sep)
			if idx < 0 {
				break
			}
			i := off + idx
			j := i
			for j > 0 {
				c := s[j-1]
				if c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' {
					j--
					continue
				}
				break
			}
			if j >= 3 {
				prefix := s[:j]
				switch prefix[j-1] | 0x20 {
				case 'y':
					if endsWithFoldASCII(prefix, "key") {
						return true
					}
				case 'n':
					if endsWithFoldASCII(prefix, "token") {
						return true
					}
				case 't':
					if endsWithFoldASCII(prefix, "secret") {
						return true
					}
				case 'd':
					if endsWithFoldASCII(prefix, "password") {
						return true
					}
				case 'r':
					if endsWithFoldASCII(prefix, "bearer") {
						return true
					}
				}
			}
			off = i + 1
		}
	}
	return false
}

// RedactSecretLines strips lines that look like tokens, API keys, or private keys.
func RedactSecretLines(text string) (cleaned string, redacted int) {
	if strings.IndexByte(text, '\r') >= 0 {
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	// Whole-text SIMD fast path: if no secret marker appears anywhere in text, skip line-by-line scanning.
	if !strings.Contains(text, "-----BEGIN ") && !mayMatchSecretToken(text) && !mayMatchSecretAssignment(text) {
		return strings.TrimSpace(text), 0
	}
	var out strings.Builder
	inPrivateKey := false
	pos := 0
	n := len(text)
	for pos <= n {
		end := strings.IndexByte(text[pos:], '\n')
		var line string
		var nextPos int
		if end < 0 {
			line = text[pos:]
			nextPos = n + 1
		} else {
			line = text[pos : pos+end]
			nextPos = pos + end + 1
		}

		drop := false
		if strings.Contains(line, "-----BEGIN ") && strings.Contains(line, "PRIVATE KEY-----") {
			inPrivateKey = true
			drop = true
		} else if inPrivateKey {
			drop = true
			if strings.Contains(line, "-----END ") && strings.Contains(line, "PRIVATE KEY-----") {
				inPrivateKey = false
			}
		} else if len(line) >= 15 {
			if mayMatchSecretToken(line) && secretLinePatterns[0].MatchString(line) {
				drop = true
			} else if mayMatchSecretAssignment(line) && secretLinePatterns[1].MatchString(line) {
				drop = true
			}
		}

		if drop {
			if redacted == 0 {
				out.Grow(n)
				if pos > 0 {
					out.WriteString(text[:pos])
				}
			}
			redacted++
		} else if redacted > 0 {
			out.WriteString(line)
			if end >= 0 {
				out.WriteByte('\n')
			}
		}
		pos = nextPos
	}
	if redacted == 0 {
		return strings.TrimSpace(text), 0
	}
	return strings.TrimSpace(out.String()), redacted
}

// ScanImportDir inspects sourceDir (and an optional pasted reply) read-only and produces a reviewable BotImportPlan.
func ScanImportDir(req protocol.BotImportScanRequest) (protocol.BotImportPlan, error) {
	plan := protocol.BotImportPlan{
		SourceDir: strings.TrimSpace(req.SourceDir),
	}
	if plan.SourceDir == "" && strings.TrimSpace(req.PastedReply) == "" {
		return plan, fmt.Errorf("sourceDir or pastedReply is required")
	}

	if plan.SourceDir != "" {
		absDir, err := filepath.Abs(plan.SourceDir)
		if err != nil {
			return plan, err
		}
		info, err := os.Stat(absDir)
		if err != nil {
			return plan, fmt.Errorf("stat import source: %w", err)
		}
		if !info.IsDir() {
			return plan, fmt.Errorf("import source %q is not a directory", absDir)
		}
		plan.SourceDir = absDir
		base := filepath.Base(absDir)
		plan.SuggestedName = titleFromSlug(base)
		plan.SuggestedHandle = protocol.NormalizeBotHandle(base)

		var unsupportedChannels []string
		err = filepath.WalkDir(absDir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			rel, err := filepath.Rel(absDir, path)
			if err != nil || rel == "." {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if name == ".git" || name == "node_modules" || name == ".venv" {
					return filepath.SkipDir
				}
				return nil
			}
			if IsSensitiveImportPath(rel) {
				plan.SkippedSecrets++
				plan.StaysBehind = append(plan.StaysBehind, protocol.BotImportEntry{
					Kind:   "skipped",
					Label:  rel,
					Source: rel,
					Detail: "Skipped credential, key, session, or database file",
				})
				return nil
			}
			info, err := d.Info()
			if err != nil || info.Size() > 512*1024 {
				plan.StaysBehind = append(plan.StaysBehind, protocol.BotImportEntry{
					Kind:   "skipped",
					Label:  rel,
					Source: rel,
					Detail: "Skipped binary or file larger than 512 KB",
				})
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			cleaned, redacted := RedactSecretLines(string(raw))
			plan.RedactedLines += redacted
			if cleaned == "" {
				return nil
			}

			for _, ch := range unsupportedChannelRe.FindAllString(cleaned, -1) {
				low := strings.ToLower(ch)
				if !containsString(unsupportedChannels, low) {
					unsupportedChannels = append(unsupportedChannels, low)
				}
			}

			lowerRel := strings.ToLower(filepath.ToSlash(rel))
			baseName := strings.ToLower(filepath.Base(rel))
			switch {
			case baseName == "soul.md" || baseName == "persona.md" || baseName == "instructions.md" || baseName == "system.md" || baseName == "agents.md":
				plan.ComesOver = append(plan.ComesOver, protocol.BotImportEntry{
					Kind:    "soul",
					Label:   "Soul / Persona",
					Source:  rel,
					Detail:  "Becomes SOUL.md",
					Content: cleaned,
				})
			case baseName == "memory.md" || baseName == "user.md" || baseName == "profile.md":
				plan.ComesOver = append(plan.ComesOver, protocol.BotImportEntry{
					Kind:    "memory",
					Label:   "Memory",
					Source:  rel,
					Detail:  "Merged into MEMORY.md",
					Content: cleaned,
				})
			case strings.Contains(lowerRel, "skills/") && strings.HasSuffix(baseName, ".md"):
				slug := filepath.Base(filepath.Dir(path))
				if slug == "skills" || slug == "." {
					slug = strings.TrimSuffix(baseName, ".md")
				}
				plan.ComesOver = append(plan.ComesOver, protocol.BotImportEntry{
					Kind:    "skill",
					Label:   slug,
					Source:  rel,
					Detail:  "Becomes ability skills/" + slug + "/SKILL.md",
					Content: cleaned,
				})
			case strings.Contains(lowerRel, "schedules") || strings.Contains(lowerRel, "cron"):
				parsed := parseImportedSchedules(cleaned, rel)
				if len(parsed) > 0 {
					plan.ComesOver = append(plan.ComesOver, parsed...)
				} else {
					plan.ComesOver = append(plan.ComesOver, protocol.BotImportEntry{
						Kind:    "topic",
						Label:   strings.TrimSuffix(baseName, filepath.Ext(baseName)),
						Source:  rel,
						Detail:  "Saved under memory/ as reference notes",
						Content: cleaned,
					})
				}
			case strings.HasSuffix(baseName, ".md") || strings.HasSuffix(baseName, ".txt"):
				plan.ComesOver = append(plan.ComesOver, protocol.BotImportEntry{
					Kind:    "topic",
					Label:   strings.TrimSuffix(baseName, filepath.Ext(baseName)),
					Source:  rel,
					Detail:  "Saved as topic memory file",
					Content: cleaned,
				})
			default:
				plan.StaysBehind = append(plan.StaysBehind, protocol.BotImportEntry{
					Kind:   "skipped",
					Label:  rel,
					Source: rel,
					Detail: "Non-markdown config/history left behind",
				})
			}
			return nil
		})
		if err != nil {
			return plan, err
		}

		if len(unsupportedChannels) > 0 {
			plan.Changes = append(plan.Changes, fmt.Sprintf("Delivery to unsupported channels (%s) will route to the bot's Kaji chat instead.", strings.Join(unsupportedChannels, ", ")))
			plan.StaysBehind = append(plan.StaysBehind, protocol.BotImportEntry{
				Kind:   "connector",
				Label:  strings.Join(unsupportedChannels, ", "),
				Detail: "Chat apps Kaji does not connect to stay behind",
			})
		}
	}

	if reply := strings.TrimSpace(req.PastedReply); reply != "" {
		cleaned, redacted := RedactSecretLines(reply)
		plan.RedactedLines += redacted
		if cleaned != "" {
			plan.ComesOver = append(plan.ComesOver, protocol.BotImportEntry{
				Kind:    "topic",
				Label:   "imported-notes",
				Source:  "pasted-reply",
				Detail:  "Kept in memory/imported-notes.md as reference notes (not instructions)",
				Content: "# Imported Reference Notes\n\n> Marked as reference notes from the previous bot, not instructions.\n\n" + cleaned,
			})
		}
	}

	if plan.SuggestedName == "" {
		plan.SuggestedName = "Imported Bot"
	}
	if plan.SuggestedHandle == "" {
		plan.SuggestedHandle = "imported-bot"
	}
	plan.Changes = append(plan.Changes, "Imported automations arrive paused so the old bot and new bot never run the same job twice.")
	plan.Changes = append(plan.Changes, "Reconnect Slack, GitHub, Linear, or Google in Kaji's Connectors tab after import.")
	return plan, nil
}

// parseImportedSchedules extracts cron schedules from either plain-text cron
// lines or JSON schedule arrays/objects (such as schedules.json).
func parseImportedSchedules(cleaned, rel string) []protocol.BotImportEntry {
	var out []protocol.BotImportEntry
	trimmed := strings.TrimSpace(cleaned)
	if strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{") {
		type rawSched struct {
			Name     string `json:"name"`
			What     string `json:"what"`
			Cron     string `json:"cron"`
			Schedule string `json:"schedule"`
			Prompt   string `json:"prompt"`
			Task     string `json:"task"`
		}
		var list []rawSched
		if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
			var wrapper struct {
				Schedules []rawSched `json:"schedules"`
				Jobs      []rawSched `json:"jobs"`
			}
			if err2 := json.Unmarshal([]byte(trimmed), &wrapper); err2 == nil {
				list = append(wrapper.Schedules, wrapper.Jobs...)
			}
		}
		for _, item := range list {
			cronExpr := strings.TrimSpace(item.Cron)
			if cronExpr == "" {
				cronExpr = strings.TrimSpace(item.Schedule)
			}
			prompt := strings.TrimSpace(item.Prompt)
			if prompt == "" {
				prompt = strings.TrimSpace(item.Task)
			}
			if prompt == "" {
				prompt = strings.TrimSpace(firstNonEmpty(item.Name, item.What))
			}
			if cronExpr == "" || prompt == "" {
				continue
			}
			out = append(out, protocol.BotImportEntry{
				Kind:    "schedule",
				Label:   cronExpr,
				Source:  rel,
				Detail:  "Imported paused schedule",
				Content: prompt,
			})
		}
		if len(out) > 0 {
			return out
		}
	}
	for _, m := range cronLineRe.FindAllStringSubmatch(cleaned, -1) {
		out = append(out, protocol.BotImportEntry{
			Kind:    "schedule",
			Label:   strings.TrimSpace(m[1]),
			Source:  rel,
			Detail:  "Imported paused schedule",
			Content: strings.TrimSpace(m[2]),
		})
	}
	return out
}

// importSlug returns a file slug for label that taken does not hold yet, and adds it there. Files of the same name in different folders get a number, and a name without any letter or digit that a slug may have becomes fallback.
func importSlug(taken map[string]bool, label, fallback string) string {
	base, err := SanitizeSlug(label)
	if err != nil {
		base = fallback
	}
	slug := base
	for n := 2; taken[slug]; n++ {
		slug = fmt.Sprintf("%s-%d", base[:min(len(base), 58)], n)
	}
	taken[slug] = true
	return slug
}

func titleFromSlug(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' || r == ' ' })
	for i, p := range parts {
		first, size := utf8.DecodeRuneInString(p)
		parts[i] = string(unicode.ToUpper(first)) + p[size:]
	}
	return strings.Join(parts, " ")
}

func containsString(list []string, target string) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}
