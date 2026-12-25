//go:build !js

package bots

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	soulFileName       = "SOUL.md"
	memoryFileName     = "MEMORY.md"
	memoryPrevFileName = "MEMORY.prev.md"
	memoryDiffFileName = "MEMORY.diff.txt"
)

var safeSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// SanitizeSlug normalizes a topic or skill slug and validates it against path traversal.
func SanitizeSlug(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimSuffix(s, ".md")
	s = strings.ReplaceAll(s, " ", "-")
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	out := strings.Trim(b.String(), "-_")
	if !safeSlugRe.MatchString(out) {
		return "", fmt.Errorf("invalid slug %q", raw)
	}
	return out, nil
}

// BotDir returns the persistent directory on disk for a bot handle under homeDir/bots/<handle>.
func BotDir(homeDir, handle string) string {
	return filepath.Join(homeDir, "bots", protocol.NormalizeBotHandle(handle))
}

// EnsureBotFiles creates the bot's folder hierarchy and seeds SOUL.md and MEMORY.md if absent.
func EnsureBotFiles(dir, soul, initialMemory string) error {
	for _, sub := range []string{dir, filepath.Join(dir, "memory"), filepath.Join(dir, "skills")} {
		if err := os.MkdirAll(sub, 0o700); err != nil {
			return err
		}
	}
	soulPath := filepath.Join(dir, soulFileName)
	if _, err := os.Stat(soulPath); errors.Is(err, os.ErrNotExist) {
		if err := config.WriteFileAtomic(soulPath, []byte(soul), 0o600); err != nil {
			return err
		}
	}
	memPath := filepath.Join(dir, memoryFileName)
	if _, err := os.Stat(memPath); errors.Is(err, os.ErrNotExist) {
		if initialMemory == "" {
			initialMemory = "# Memory\n\n- Long-term facts, owner preferences, and learned context live here.\n"
		}
		if err := config.WriteFileAtomic(memPath, []byte(initialMemory), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// ReadMemorySnapshot loads SOUL.md, MEMORY.md, memory/*.md, skills/*/SKILL.md, and undo metadata.
func ReadMemorySnapshot(botID, dir string) (protocol.BotMemorySnapshot, error) {
	snap := protocol.BotMemorySnapshot{
		BotID: botID,
		Dir:   dir,
	}
	if b, err := os.ReadFile(filepath.Join(dir, soulFileName)); err == nil {
		snap.Soul = string(b)
	}
	if b, err := os.ReadFile(filepath.Join(dir, memoryFileName)); err == nil {
		snap.Memory = string(b)
	}
	if info, err := os.Stat(filepath.Join(dir, memoryPrevFileName)); err == nil && !info.IsDir() {
		snap.CanUndoMemory = true
		t := info.ModTime().UTC()
		snap.LastMemoryAt = &t
	}
	if b, err := os.ReadFile(filepath.Join(dir, memoryDiffFileName)); err == nil {
		snap.LastMemoryDiff = string(b)
	}

	// Read topic memory files.
	if entries, err := os.ReadDir(filepath.Join(dir, "memory")); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
				continue
			}
			full := filepath.Join(dir, "memory", e.Name())
			data, err := os.ReadFile(full)
			if err != nil {
				continue
			}
			var mod time.Time
			if info, err := e.Info(); err == nil {
				mod = info.ModTime().UTC()
			}
			slug := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
			snap.Topics = append(snap.Topics, protocol.BotMemoryTopic{
				Slug:      slug,
				Content:   string(data),
				UpdatedAt: mod,
			})
		}
		sort.Slice(snap.Topics, func(i, j int) bool { return snap.Topics[i].Slug < snap.Topics[j].Slug })
	}

	// Read skills/<slug>/SKILL.md files.
	if entries, err := os.ReadDir(filepath.Join(dir, "skills")); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			skillPath := filepath.Join(dir, "skills", e.Name(), "SKILL.md")
			data, err := os.ReadFile(skillPath)
			if err != nil {
				continue
			}
			var mod time.Time
			if info, err := os.Stat(skillPath); err == nil {
				mod = info.ModTime().UTC()
			}
			snap.Skills = append(snap.Skills, protocol.BotSkillFile{
				Slug:      e.Name(),
				Content:   string(data),
				UpdatedAt: mod,
			})
		}
		sort.Slice(snap.Skills, func(i, j int) bool { return snap.Skills[i].Slug < snap.Skills[j].Slug })
	}
	return snap, nil
}

// WriteSoul overwrites SOUL.md inside the bot folder.
func WriteSoul(dir, content string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return config.WriteFileAtomic(filepath.Join(dir, soulFileName), []byte(content), 0o600)
}

// WriteMemory writes MEMORY.md, optionally saving the previous copy and diff summary for Undo.
func WriteMemory(dir, content string, saveBackup bool) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	memPath := filepath.Join(dir, memoryFileName)
	var prev string
	if b, err := os.ReadFile(memPath); err == nil {
		prev = string(b)
	}
	diffSummary := computeLineDiffSummary(prev, content)
	if saveBackup && prev != content {
		if err := config.WriteFileAtomic(filepath.Join(dir, memoryPrevFileName), []byte(prev), 0o600); err != nil {
			return "", err
		}
		_ = config.WriteFileAtomic(filepath.Join(dir, memoryDiffFileName), []byte(diffSummary), 0o600)
	}
	if err := config.WriteFileAtomic(memPath, []byte(content), 0o600); err != nil {
		return "", err
	}
	return diffSummary, nil
}

// UndoMemory restores MEMORY.prev.md back to MEMORY.md and clears the backup slot.
func UndoMemory(dir string) error {
	prevPath := filepath.Join(dir, memoryPrevFileName)
	data, err := os.ReadFile(prevPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("no previous MEMORY.md snapshot available to undo")
		}
		return err
	}
	if err := config.WriteFileAtomic(filepath.Join(dir, memoryFileName), data, 0o600); err != nil {
		return err
	}
	_ = os.Remove(prevPath)
	_ = os.Remove(filepath.Join(dir, memoryDiffFileName))
	return nil
}

// WriteMemoryTopic creates or updates memory/<slug>.md inside the bot folder.
func WriteMemoryTopic(dir, rawSlug, content string) (string, error) {
	slug, err := SanitizeSlug(rawSlug)
	if err != nil {
		return "", err
	}
	memDir := filepath.Join(dir, "memory")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		return "", err
	}
	target := filepath.Join(memDir, slug+".md")
	if strings.TrimSpace(content) == "" {
		if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		return slug, nil
	}
	return slug, config.WriteFileAtomic(target, []byte(content), 0o600)
}

// WriteSkill creates or updates skills/<slug>/SKILL.md inside the bot folder.
func WriteSkill(dir, rawSlug, content string) (string, error) {
	slug, err := SanitizeSlug(rawSlug)
	if err != nil {
		return "", err
	}
	skillDir := filepath.Join(dir, "skills", slug)
	if strings.TrimSpace(content) == "" {
		if err := os.RemoveAll(skillDir); err != nil {
			return "", err
		}
		return slug, nil
	}
	if err := os.MkdirAll(skillDir, 0o700); err != nil {
		return "", err
	}
	return slug, config.WriteFileAtomic(filepath.Join(skillDir, "SKILL.md"), []byte(content), 0o600)
}

func computeLineDiffSummary(before, after string) string {
	oldLines := splitNonEmptyLines(before)
	newLines := splitNonEmptyLines(after)
	oldSet := make(map[string]int, len(oldLines))
	for _, l := range oldLines {
		oldSet[l]++
	}
	newSet := make(map[string]int, len(newLines))
	for _, l := range newLines {
		newSet[l]++
	}
	var added, removed []string
	for _, l := range newLines {
		if oldSet[l] > 0 {
			oldSet[l]--
		} else {
			added = append(added, "+ "+l)
		}
	}
	for _, l := range oldLines {
		if newSet[l] > 0 {
			newSet[l]--
		} else {
			removed = append(removed, "- "+l)
		}
	}
	if len(added) == 0 && len(removed) == 0 {
		return "No changes."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "+%d / -%d lines\n", len(added), len(removed))
	for _, l := range removed {
		b.WriteString(l + "\n")
	}
	for _, l := range added {
		b.WriteString(l + "\n")
	}
	return strings.TrimSpace(b.String())
}

func splitNonEmptyLines(s string) []string {
	raw := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(raw))
	for _, l := range raw {
		t := strings.TrimSpace(l)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}
