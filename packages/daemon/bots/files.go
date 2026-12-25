//go:build !js

package bots

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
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
	invalidateMemorySnapshotCache(dir)
	return nil
}

type fileFingerprint struct {
	path   string
	exists bool
	info   os.FileInfo
}

func statFingerprint(path string) fileFingerprint {
	info, err := os.Stat(path)
	if err != nil {
		return fileFingerprint{path: path}
	}
	return fileFingerprint{path: path, exists: true, info: info}
}

func (fp fileFingerprint) valid() bool {
	info, err := os.Stat(fp.path)
	if err != nil {
		return !fp.exists
	}
	if !fp.exists {
		return false
	}
	return os.SameFile(fp.info, info) &&
		fp.info.Size() == info.Size() &&
		fp.info.ModTime().Equal(info.ModTime()) &&
		fp.info.IsDir() == info.IsDir()
}

type cachedMemorySnapshot struct {
	soul      fileFingerprint
	memory    fileFingerprint
	prev      fileFingerprint
	diff      fileFingerprint
	memDir    fileFingerprint
	topics    []fileFingerprint
	skillsDir fileFingerprint
	skillDirs []fileFingerprint
	skills    []fileFingerprint
	snap      protocol.BotMemorySnapshot
}

func (c *cachedMemorySnapshot) valid() bool {
	if !c.soul.valid() || !c.memory.valid() || !c.prev.valid() || !c.diff.valid() || !c.memDir.valid() || !c.skillsDir.valid() {
		return false
	}
	for i := range c.topics {
		if !c.topics[i].valid() {
			return false
		}
	}
	for i := range c.skillDirs {
		if !c.skillDirs[i].valid() {
			return false
		}
	}
	for i := range c.skills {
		if !c.skills[i].valid() {
			return false
		}
	}
	return true
}

const maxMemSnapshotCacheEntries = 256

var (
	memSnapCacheMu sync.RWMutex
	memSnapCache   = make(map[string]*cachedMemorySnapshot)
)

func invalidateMemorySnapshotCache(dir string) {
	if dir == "" {
		return
	}
	memSnapCacheMu.Lock()
	delete(memSnapCache, dir)
	memSnapCacheMu.Unlock()
}

func cloneMemorySnapshot(snap protocol.BotMemorySnapshot, botID string) protocol.BotMemorySnapshot {
	snap.BotID = botID
	if len(snap.Topics) > 0 {
		snap.Topics = slices.Clone(snap.Topics)
	}
	if len(snap.Skills) > 0 {
		snap.Skills = slices.Clone(snap.Skills)
	}
	return snap
}

// ReadMemorySnapshot loads SOUL.md, MEMORY.md, memory/*.md, skills/*/SKILL.md, and undo metadata.
func ReadMemorySnapshot(botID, dir string) (protocol.BotMemorySnapshot, error) {
	if dir != "" {
		memSnapCacheMu.RLock()
		cached := memSnapCache[dir]
		memSnapCacheMu.RUnlock()
		if cached != nil && cached.valid() {
			return cloneMemorySnapshot(cached.snap, botID), nil
		}
	}

	snap := protocol.BotMemorySnapshot{
		BotID: botID,
		Dir:   dir,
	}
	soulPath := filepath.Join(dir, soulFileName)
	memPath := filepath.Join(dir, memoryFileName)
	prevPath := filepath.Join(dir, memoryPrevFileName)
	diffPath := filepath.Join(dir, memoryDiffFileName)
	memDirPath := filepath.Join(dir, "memory")
	skillsDirPath := filepath.Join(dir, "skills")

	entry := &cachedMemorySnapshot{
		soul:      statFingerprint(soulPath),
		memory:    statFingerprint(memPath),
		prev:      statFingerprint(prevPath),
		diff:      statFingerprint(diffPath),
		memDir:    statFingerprint(memDirPath),
		skillsDir: statFingerprint(skillsDirPath),
	}

	if entry.soul.exists {
		if b, err := os.ReadFile(soulPath); err == nil {
			snap.Soul = string(b)
		}
	}
	if entry.memory.exists {
		if b, err := os.ReadFile(memPath); err == nil {
			snap.Memory = string(b)
		}
	}
	if entry.prev.exists && !entry.prev.info.IsDir() {
		snap.CanUndoMemory = true
		t := entry.prev.info.ModTime().UTC()
		snap.LastMemoryAt = &t
	}
	if entry.diff.exists {
		if b, err := os.ReadFile(diffPath); err == nil {
			snap.LastMemoryDiff = string(b)
		}
	}

	// Read topic memory files.
	if entry.memDir.exists && entry.memDir.info.IsDir() {
		if entries, err := os.ReadDir(memDirPath); err == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
					continue
				}
				full := filepath.Join(memDirPath, e.Name())
				fp := statFingerprint(full)
				data, err := os.ReadFile(full)
				if err != nil {
					continue
				}
				var mod time.Time
				if fp.exists {
					mod = fp.info.ModTime().UTC()
					entry.topics = append(entry.topics, fp)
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
	}

	// Read skills/<slug>/SKILL.md files.
	if entry.skillsDir.exists && entry.skillsDir.info.IsDir() {
		if entries, err := os.ReadDir(skillsDirPath); err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				subDir := filepath.Join(skillsDirPath, e.Name())
				entry.skillDirs = append(entry.skillDirs, statFingerprint(subDir))
				skillPath := filepath.Join(subDir, "SKILL.md")
				fp := statFingerprint(skillPath)
				if !fp.exists {
					continue
				}
				data, err := os.ReadFile(skillPath)
				if err != nil {
					continue
				}
				entry.skills = append(entry.skills, fp)
				snap.Skills = append(snap.Skills, protocol.BotSkillFile{
					Slug:      e.Name(),
					Content:   string(data),
					UpdatedAt: fp.info.ModTime().UTC(),
				})
			}
			sort.Slice(snap.Skills, func(i, j int) bool { return snap.Skills[i].Slug < snap.Skills[j].Slug })
		}
	}

	if dir != "" {
		cachedSnap := snap
		cachedSnap.BotID = ""
		entry.snap = cachedSnap
		memSnapCacheMu.Lock()
		if len(memSnapCache) >= maxMemSnapshotCacheEntries {
			clear(memSnapCache)
		}
		memSnapCache[dir] = entry
		memSnapCacheMu.Unlock()
	}
	return cloneMemorySnapshot(snap, botID), nil
}

// WriteSoul overwrites SOUL.md inside the bot folder.
func WriteSoul(dir, content string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	err := config.WriteFileAtomic(filepath.Join(dir, soulFileName), []byte(content), 0o600)
	invalidateMemorySnapshotCache(dir)
	return err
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
	invalidateMemorySnapshotCache(dir)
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
	invalidateMemorySnapshotCache(dir)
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
		invalidateMemorySnapshotCache(dir)
		return slug, nil
	}
	err = config.WriteFileAtomic(target, []byte(content), 0o600)
	invalidateMemorySnapshotCache(dir)
	return slug, err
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
		invalidateMemorySnapshotCache(dir)
		return slug, nil
	}
	if err := os.MkdirAll(skillDir, 0o700); err != nil {
		return "", err
	}
	err = config.WriteFileAtomic(filepath.Join(skillDir, "SKILL.md"), []byte(content), 0o600)
	invalidateMemorySnapshotCache(dir)
	return slug, err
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
