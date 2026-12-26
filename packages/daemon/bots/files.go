//go:build !js

package bots

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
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

// SanitizeSlug normalizes a topic or skill slug and validates it against path traversal.
func SanitizeSlug(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if len(s) >= 3 && (s[len(s)-3] == '.' && (s[len(s)-2]|0x20) == 'm' && (s[len(s)-1]|0x20) == 'd') {
		s = s[:len(s)-3]
	}
	// Fast path: already a valid normalized slug with zero allocations.
	if len(s) > 0 && len(s) <= 64 {
		c0 := s[0]
		last := s[len(s)-1]
		if ((c0 >= 'a' && c0 <= 'z') || (c0 >= '0' && c0 <= '9')) &&
			((last >= 'a' && last <= 'z') || (last >= '0' && last <= '9')) {
			clean := true
			for i := 1; i < len(s)-1; i++ {
				c := s[i]
				if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
					clean = false
					break
				}
			}
			if clean {
				return s, nil
			}
		}
	}
	var buf [128]byte
	out := buf[:0]
	hasNonASCII := false
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			hasNonASCII = true
			break
		}
	}
	if hasNonASCII {
		s = strings.ToLower(s)
		s = strings.TrimSuffix(s, ".md")
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z':
			c += 'a' - 'A'
		case c == ' ':
			c = '-'
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_':
		default:
			continue
		}
		if len(out) == 0 && (c == '-' || c == '_') {
			continue
		}
		out = append(out, c)
	}
	for len(out) > 0 && (out[len(out)-1] == '-' || out[len(out)-1] == '_') {
		out = out[:len(out)-1]
	}
	if len(out) == 0 || len(out) > 64 {
		return "", fmt.Errorf("invalid slug %q", raw)
	}
	return string(out), nil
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

type cachedMemorySnapshot struct {
	soul      fileFingerprint
	memory    fileFingerprint
	prev      fileFingerprint
	diff      fileFingerprint
	memDir    fileFingerprint
	topics    []fileFingerprint
	skillsDir fileFingerprint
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
	if entry.prev.exists && !entry.prev.isDirectory() {
		snap.CanUndoMemory = true
		t := entry.prev.modTimeUTC()
		snap.LastMemoryAt = &t
	}
	if entry.diff.exists {
		if b, err := os.ReadFile(diffPath); err == nil {
			snap.LastMemoryDiff = string(b)
		}
	}

	// Read topic memory files.
	if entry.memDir.exists && entry.memDir.isDirectory() {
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
					mod = fp.modTimeUTC()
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
	if entry.skillsDir.exists && entry.skillsDir.isDirectory() {
		if entries, err := os.ReadDir(skillsDirPath); err == nil {
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				skillPath := filepath.Join(skillsDirPath, e.Name(), "SKILL.md")
				fp := statFingerprint(skillPath)
				// Track both existing and missing SKILL.md paths so creating, editing, or deleting SKILL.md invalidates the cache.
				entry.skills = append(entry.skills, fp)
				if !fp.exists {
					continue
				}
				data, err := os.ReadFile(skillPath)
				if err != nil {
					continue
				}
				snap.Skills = append(snap.Skills, protocol.BotSkillFile{
					Slug:      e.Name(),
					Content:   string(data),
					UpdatedAt: fp.modTimeUTC(),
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

// appendNote returns memory with note as its last list item, or unchanged when one of its items already says exactly that.
func appendNote(memory, note string) string {
	memory = strings.TrimRight(memory, "\n")
	note = strings.TrimSpace(note)
	entry := note
	if !strings.HasPrefix(entry, "- ") && !strings.HasPrefix(entry, "* ") && !strings.HasPrefix(entry, "#") {
		entry = "- " + entry
	}
	lines := "\n" + memory + "\n"
	if note == "" || strings.Contains(lines, "\n"+note+"\n") || strings.Contains(lines, "\n"+entry+"\n") {
		return memory + "\n"
	}
	return memory + "\n" + entry + "\n"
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
	if before == after {
		return "No changes."
	}
	var oldBuf, newBuf [64]string
	oldLines := appendNonEmptyLines(oldBuf[:0], before)
	newLines := appendNonEmptyLines(newBuf[:0], after)
	oldCounts := make(map[string]int, len(oldLines))
	for _, l := range oldLines {
		oldCounts[l]++
	}
	var addedBuf, removedBuf [32]string
	added := addedBuf[:0]
	for _, l := range newLines {
		if oldCounts[l] > 0 {
			oldCounts[l]--
		} else {
			added = append(added, l)
		}
	}
	// Remaining positive counts in oldCounts are exact removal counts; walking oldLines in reverse
	// removes the trailing unmatched duplicates, matching forward consumption of newSet.
	removed := removedBuf[:0]
	for i := len(oldLines) - 1; i >= 0; i-- {
		l := oldLines[i]
		if oldCounts[l] > 0 {
			oldCounts[l]--
			removed = append(removed, l)
		}
	}
	slices.Reverse(removed)
	if len(added) == 0 && len(removed) == 0 {
		return "No changes."
	}
	est := 24
	for _, l := range removed {
		est += len(l) + 3
	}
	for _, l := range added {
		est += len(l) + 3
	}
	var b strings.Builder
	b.Grow(est)
	var numBuf [24]byte
	b.WriteByte('+')
	b.Write(strconv.AppendInt(numBuf[:0], int64(len(added)), 10))
	b.WriteString(" / -")
	b.Write(strconv.AppendInt(numBuf[:0], int64(len(removed)), 10))
	b.WriteString(" lines")
	for _, l := range removed {
		b.WriteString("\n- ")
		b.WriteString(l)
	}
	for _, l := range added {
		b.WriteString("\n+ ")
		b.WriteString(l)
	}
	return b.String()
}

func appendNonEmptyLines(dst []string, s string) []string {
	for len(s) > 0 {
		var line string
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			line = s[:nl]
			s = s[nl+1:]
		} else {
			line = s
			s = ""
		}
		if t := strings.TrimSpace(line); t != "" {
			dst = append(dst, t)
		}
	}
	return dst
}
