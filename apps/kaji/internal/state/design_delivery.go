package state

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/yldm-ai/kaji/apps/kaji/internal/design"
)

type DesignCheck struct{ State, Change, Target, Step, Result, Evidence string }
type DesignDelivery struct {
	Host, Workspace, Session, Source, Digest, Parent, Task, Stop string
	Checks                                                       []DesignCheck
	Submitted                                                    bool
}

const (
	designDigestCacheSlots  = 4
	maxCachedDesignHTMLSize = 2 << 20
)

type designDigestEntry struct {
	html   string
	digest string
}

var (
	lastDesignDigest atomic.Pointer[designDigestEntry]
	designDigestMu   sync.Mutex
	designDigestRing [designDigestCacheSlots]designDigestEntry
	designDigestNext int
)

func designHTMLDigest(html string) string {
	if e := lastDesignDigest.Load(); e != nil && len(e.html) == len(html) &&
		(len(html) == 0 || unsafe.StringData(e.html) == unsafe.StringData(html) || e.html == html) {
		return e.digest
	}
	designDigestMu.Lock()
	for i := range designDigestRing {
		e := &designDigestRing[i]
		if e.digest != "" && len(e.html) == len(html) &&
			(len(html) == 0 || unsafe.StringData(e.html) == unsafe.StringData(html) || e.html == html) {
			digest := e.digest
			hit := *e
			designDigestMu.Unlock()
			lastDesignDigest.Store(&hit)
			return digest
		}
	}
	designDigestMu.Unlock()

	var sum [sha256.Size]byte
	if len(html) == 0 {
		sum = sha256.Sum256(nil)
	} else {
		// sha256.Sum256 only reads the slice and never retains or mutates it.
		sum = sha256.Sum256(unsafe.Slice(unsafe.StringData(html), len(html)))
	}
	digest := hex.EncodeToString(sum[:])
	if len(html) <= maxCachedDesignHTMLSize {
		entry := designDigestEntry{html: html, digest: digest}
		designDigestMu.Lock()
		designDigestRing[designDigestNext] = entry
		designDigestNext = (designDigestNext + 1) % designDigestCacheSlots
		designDigestMu.Unlock()
		lastDesignDigest.Store(&entry)
	}
	return digest
}

func (d DesignDelivery) Key() string {
	var stack [256]byte
	b := stack[:0]
	b = strconv.AppendQuote(b, d.Host)
	b = append(b, '/')
	b = strconv.AppendQuote(b, d.Workspace)
	b = append(b, '/')
	b = strconv.AppendQuote(b, d.Source)
	b = append(b, '/')
	b = append(b, d.Digest...)
	return string(b)
}
func (s *AppState) NewDelivery(source, html string) DesignDelivery {
	d := DesignDelivery{Host: s.ActiveHostID.Get(), Workspace: s.SelectedWorkspaceID.Get(), Source: source, Digest: designHTMLDigest(html)}
	all := s.Deliveries.Get()
	if len(all) > 0 {
		if saved, ok := all[d.Key()]; ok {
			return saved
		}
		d.Parent = all[(DesignDelivery{Host: d.Host, Workspace: d.Workspace, Source: source}).Key()].Parent
	}
	d.Checks = []DesignCheck{{State: "default"}}
	return d
}
func (s *AppState) RememberDesignOrigin(source, target string) {
	if source == "" || s.Deliveries == nil {
		return
	}
	d := DesignDelivery{Host: s.ActiveHostID.GetUntracked(), Workspace: s.SelectedWorkspaceID.GetUntracked(), Source: target, Parent: source}
	s.SaveDelivery(d)
}

func (s *AppState) SaveDelivery(d DesignDelivery) bool {
	if d.Host != s.ActiveHostID.GetUntracked() || d.Workspace != s.SelectedWorkspaceID.GetUntracked() || !design.ValidPath(d.Source) {
		return false
	}
	all := maps.Clone(s.Deliveries.GetUntracked())
	if prior := all[d.Key()]; prior.Submitted {
		if !d.Submitted || d.Task != prior.Task || d.Stop != prior.Stop || d.Parent != prior.Parent || d.Session != prior.Session || len(d.Checks) != len(prior.Checks) {
			return false
		}
		for i, check := range d.Checks {
			old := prior.Checks[i]
			old.Result, old.Evidence = check.Result, check.Evidence
			if old != check {
				return false
			}
		}
	}
	if d.Submitted && !d.Ready() {
		return false
	}
	d.Checks = append([]DesignCheck(nil), d.Checks...)
	all[d.Key()] = d
	if err := s.Deliveries.Set(all); err != nil {
		s.NotifyError(err.Error())
		return false
	}
	return true
}
func (d DesignDelivery) Ready() bool {
	if d.Digest == "" || len(d.Checks) == 0 || strings.TrimSpace(d.Task) == "" || strings.TrimSpace(d.Stop) == "" {
		return false
	}
	for _, c := range d.Checks {
		if strings.TrimSpace(c.Change) == "" || strings.TrimSpace(c.Target) == "" || strings.TrimSpace(c.Step) == "" || c.Result != "" && strings.TrimSpace(c.Evidence) == "" {
			return false
		}
	}
	return true
}
func (d DesignDelivery) Verified() bool {
	if !d.Submitted || !d.Ready() {
		return false
	}
	for _, c := range d.Checks {
		if c.Result != "pass" {
			return false
		}
	}
	return true
}
func (d DesignDelivery) Prompt() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\nSHA-256: %s. Stop if the source revision differs.\n", design.Handoff(d.Source), d.Digest)
	if d.Parent != "" {
		fmt.Fprintf(&b, "Original: %s\n", d.Parent)
	}
	fmt.Fprintf(&b, "Task: %s\nStop when: %s\n", d.Task, d.Stop)
	for _, c := range d.Checks {
		fmt.Fprintf(&b, "- %s: %s → %s. Verify: %s\n", c.State, c.Change, c.Target, c.Step)
	}
	return b.String()
}
func (s *AppState) SubmitDelivery(d DesignDelivery, html string) bool {
	if html == "" || d.Submitted || !d.Ready() || d.Key() != s.NewDelivery(d.Source, html).Key() || s.Deliveries.GetUntracked()[d.Key()].Submitted {
		return false
	}
	d.Submitted = true
	d.Session = s.SelectedSessionID.GetUntracked()
	if !s.SaveDelivery(d) {
		return false
	}
	s.SendDesignPrompt(d.Prompt())
	s.ActivePane.Set(PaneChat)
	return true
}
