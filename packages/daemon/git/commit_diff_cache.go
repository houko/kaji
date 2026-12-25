//go:build !js

package git

import (
	"container/list"
	"path/filepath"
	"slices"
	"sync"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	maxCachedCommitDiffs      = 256
	maxCachedCommitDiffBytes  = 4 << 20
)

type commitDiffKey struct {
	commonDir string
	sha       string
	path      string
	oldPath   string
}

type gitAttrStamp struct {
	rootAttrs fastFileMeta
	infoAttrs fastFileMeta
}

func readGitAttrStamp(topLevel, commonDir string) gitAttrStamp {
	return gitAttrStamp{
		rootAttrs: fastStat(filepath.Join(topLevel, ".gitattributes")),
		infoAttrs: fastStat(filepath.Join(commonDir, "info", "attributes")),
	}
}

type cachedCommitDiff struct {
	key   commitDiffKey
	stamp gitAttrStamp
	resp  protocol.CommitDiffResponse
}

// commitDiffCache is a bounded LRU cache of immutable CommitDiff responses keyed by
// (commonDir, resolvedFullSHA, path, oldPath), validated against .gitattributes stamps.
type commitDiffCache struct {
	mu      sync.Mutex
	entries map[commitDiffKey]*list.Element
	lru     *list.List
}

func (c *commitDiffCache) get(key commitDiffKey, topLevel, cwd string) (protocol.CommitDiffResponse, bool) {
	c.mu.Lock()
	if c.entries == nil {
		c.mu.Unlock()
		return protocol.CommitDiffResponse{}, false
	}
	elem := c.entries[key]
	if elem == nil {
		c.mu.Unlock()
		return protocol.CommitDiffResponse{}, false
	}
	entry := elem.Value.(*cachedCommitDiff)
	expectedStamp := entry.stamp
	resp := entry.resp
	c.lru.MoveToFront(elem)
	c.mu.Unlock()

	if readGitAttrStamp(topLevel, key.commonDir) != expectedStamp {
		c.mu.Lock()
		if cur := c.entries[key]; cur == elem {
			c.lru.Remove(elem)
			delete(c.entries, key)
		}
		c.mu.Unlock()
		return protocol.CommitDiffResponse{}, false
	}

	return cloneCommitDiffResponse(resp, cwd), true
}

func (c *commitDiffCache) set(key commitDiffKey, stamp gitAttrStamp, resp protocol.CommitDiffResponse) {
	if commitDiffSizeBytes(&resp) > maxCachedCommitDiffBytes {
		return
	}
	stored := cloneCommitDiffResponse(resp, "")
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[commitDiffKey]*list.Element, 32)
		c.lru = list.New()
	}
	if elem, ok := c.entries[key]; ok {
		entry := elem.Value.(*cachedCommitDiff)
		entry.stamp = stamp
		entry.resp = stored
		c.lru.MoveToFront(elem)
		return
	}
	elem := c.lru.PushFront(&cachedCommitDiff{
		key:   key,
		stamp: stamp,
		resp:  stored,
	})
	c.entries[key] = elem
	for len(c.entries) > maxCachedCommitDiffs {
		oldest := c.lru.Back()
		if oldest == nil {
			break
		}
		c.lru.Remove(oldest)
		delete(c.entries, oldest.Value.(*cachedCommitDiff).key)
	}
}

func cloneCommitDiffResponse(resp protocol.CommitDiffResponse, cwd string) protocol.CommitDiffResponse {
	out := resp
	out.Cwd = cwd
	if resp.Files != nil {
		out.Files = slices.Clone(resp.Files)
	}
	return out
}

func commitDiffSizeBytes(resp *protocol.CommitDiffResponse) int {
	n := len(resp.Patch) + len(resp.Subject)
	for i := range resp.Files {
		f := &resp.Files[i]
		n += len(f.Patch) + len(f.OldContent) + len(f.NewContent) + len(f.Path) + len(f.OldPath)
	}
	return n
}
