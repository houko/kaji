//go:build !js

package metadata

import (
	"math/bits"
	"os"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Candidate is one provider/model pair metadata generation may try.
type Candidate struct {
	Provider         string `json:"provider"`
	Model            string `json:"model,omitempty"`
	ThinkingOptionID string `json:"thinkingOptionId,omitempty"`
}

// defaultCandidate matches a small, fast model by id or label substring.
type defaultCandidate struct {
	modelSubstring   string
	thinkingOptionID string
}

// defaultModelOrder is the Automatic mode preference: small, fast, cheap models before the current selection.
var defaultModelOrder = []defaultCandidate{
	{modelSubstring: "haiku"},
	{modelSubstring: "gpt-6-luna", thinkingOptionID: "low"},
	{modelSubstring: "minimax-m3"},
	{modelSubstring: "nemotron-3-super"},
}

// defaultFirstByteMask maps each ASCII byte (both cases) to the bitmask of defaultModelOrder entries starting with it.
var defaultFirstByteMask = func() [256]uint8 {
	var t [256]uint8
	for i, d := range defaultModelOrder {
		if len(d.modelSubstring) == 0 || i >= 8 {
			continue
		}
		b := d.modelSubstring[0]
		bit := uint8(1 << uint(i))
		t[b] |= bit
		if b >= 'a' && b <= 'z' {
			t[b-('a'-'A')] |= bit
		}
	}
	return t
}()

// demoProviderID is Kaji's scripted demo agent; it replays canned output and cannot follow a JSON schema, so it is never a metadata generation candidate.
const demoProviderID = "demo"

// automaticModeEnabled reports whether Automatic mode may pick candidates. KAJI_METADATA_GENERATION=manual limits generation to a configured Manual list, so nothing reaches a coding agent CLI that merely happens to be installed (test daemons set it).
func automaticModeEnabled() bool {
	v := os.Getenv("KAJI_METADATA_GENERATION")
	if v == "" {
		return true
	}
	return !strings.EqualFold(strings.TrimSpace(v), "manual")
}

// ResolveCandidates builds the ordered candidate list. A non-empty configured list is Manual mode: only those entries, in order. Otherwise Automatic mode: the built-in defaults matched against ready providers, then the current selection; with KAJI_METADATA_GENERATION=manual Automatic mode has no candidates. Duplicates are removed.
func ResolveCandidates(snapshots []protocol.ProviderSnapshotEntry, cfg protocol.MetadataGenerationConfig, current *Candidate) []Candidate {
	if len(cfg.Providers) > 0 {
		byProvider := make(map[string]*protocol.ProviderSnapshotEntry, len(snapshots))
		for i := range snapshots {
			s := &snapshots[i]
			if !s.Enabled || s.Provider == demoProviderID {
				continue
			}
			byProvider[s.Provider] = s
		}
		out := make([]Candidate, 0, len(cfg.Providers))
		for _, p := range cfg.Providers {
			if c, ok := resolveConfiguredFromMap(Candidate{Provider: p.Provider, Model: p.Model, ThinkingOptionID: p.ThinkingOptionID}, byProvider); ok {
				out = append(out, c)
			}
		}
		return dedupe(out)
	}
	if !automaticModeEnabled() {
		return nil
	}

	// Single-pass scan across ready snapshots for all defaultModelOrder needles without copying snapshot entries.
	var matched [8]Candidate
	unfound := uint8((1 << uint(len(defaultModelOrder))) - 1)
	for i := range snapshots {
		if unfound == 0 {
			break
		}
		s := &snapshots[i]
		if !s.Enabled || s.Provider == demoProviderID || s.Status != protocol.ProviderStatusReady || len(s.Models) == 0 {
			continue
		}
		for mi := range s.Models {
			m := &s.Models[mi]
			hits := matchDefaultNeedles(m.ID, unfound)
			if remaining := unfound &^ hits; remaining != 0 {
				hits |= matchDefaultNeedles(m.Label, remaining)
			}
			if hits == 0 {
				continue
			}
			for h := hits; h != 0; {
				di := bits.TrailingZeros8(h)
				h &= h - 1
				matched[di] = Candidate{
					Provider:         s.Provider,
					Model:            m.ID,
					ThinkingOptionID: resolveThinking(m, defaultModelOrder[di].thinkingOptionID),
				}
			}
			unfound &^= hits
			if unfound == 0 {
				break
			}
		}
	}

	foundCount := bits.OnesCount8(uint8((1<<uint(len(defaultModelOrder)))-1) &^ unfound)
	capOut := foundCount
	if current != nil {
		capOut++
	}
	out := make([]Candidate, 0, capOut)
	for di := range defaultModelOrder {
		if unfound&(1<<uint(di)) == 0 {
			out = append(out, matched[di])
		}
	}
	if current != nil && strings.TrimSpace(current.Provider) != "" && current.Provider != demoProviderID {
		if c, ok := resolveConfiguredFromSlice(*current, snapshots); ok {
			out = append(out, c)
		}
	}
	return dedupe(out)
}

const minDefaultNeedleLen = 5 // len("haiku")

func matchDefaultNeedles(s string, unfound uint8) uint8 {
	n := len(s)
	if n < minDefaultNeedleLen {
		return 0
	}
	var hits uint8
	limit := n - minDefaultNeedleLen
	for pos := 0; pos <= limit; pos++ {
		cand := defaultFirstByteMask[s[pos]] & unfound
		if cand == 0 {
			continue
		}
		for cand != 0 {
			di := bits.TrailingZeros8(cand)
			cand &= cand - 1
			needle := defaultModelOrder[di].modelSubstring
			if hasPrefixFoldASCII(s[pos:], needle) {
				bit := uint8(1 << uint(di))
				hits |= bit
				unfound &^= bit
				if unfound == 0 {
					return hits
				}
			}
		}
	}
	return hits
}

// hasPrefixFoldASCII reports whether s starts with lowerNeedle (which must be lowercase ASCII)
// under ASCII case folding. Caller has already verified byte 0 matches.
func hasPrefixFoldASCII(s, lowerNeedle string) bool {
	if len(s) < len(lowerNeedle) {
		return false
	}
	for j := 1; j < len(lowerNeedle); j++ {
		nb := lowerNeedle[j]
		sb := s[j]
		if nb >= 'a' && nb <= 'z' {
			if (sb | 0x20) != nb {
				return false
			}
		} else if sb != nb {
			return false
		}
	}
	return true
}

func resolveConfiguredEntry(c Candidate, entry *protocol.ProviderSnapshotEntry) (Candidate, bool) {
	c.Provider = strings.TrimSpace(c.Provider)
	c.Model = strings.TrimSpace(c.Model)
	if c.Provider == "" || c.Provider == demoProviderID {
		return Candidate{}, false
	}
	if entry == nil {
		// Unknown or disabled providers are still tried in Manual mode so the failure is recorded as an unavailable attempt instead of being silently dropped.
		return c, true
	}
	if c.Model != "" {
		if m := findModel(entry.Models, c.Model); m != nil {
			c.ThinkingOptionID = resolveThinking(m, c.ThinkingOptionID)
		}
		return c, true
	}
	m := defaultModel(entry.Models)
	if m == nil {
		return c, true
	}
	c.Model = m.ID
	c.ThinkingOptionID = resolveThinking(m, c.ThinkingOptionID)
	return c, true
}

func resolveConfiguredFromMap(c Candidate, byProvider map[string]*protocol.ProviderSnapshotEntry) (Candidate, bool) {
	prov := strings.TrimSpace(c.Provider)
	if prov == "" || prov == demoProviderID {
		return Candidate{}, false
	}
	return resolveConfiguredEntry(c, byProvider[prov])
}

func resolveConfiguredFromSlice(c Candidate, snapshots []protocol.ProviderSnapshotEntry) (Candidate, bool) {
	prov := strings.TrimSpace(c.Provider)
	if prov == "" || prov == demoProviderID {
		return Candidate{}, false
	}
	var entry *protocol.ProviderSnapshotEntry
	for i := range snapshots {
		s := &snapshots[i]
		if s.Enabled && s.Provider == prov {
			entry = s
		}
	}
	return resolveConfiguredEntry(c, entry)
}

func findModel(models []protocol.AgentModelDefinition, id string) *protocol.AgentModelDefinition {
	for i := range models {
		if strings.EqualFold(models[i].ID, id) {
			return &models[i]
		}
		for _, alias := range models[i].Aliases {
			if strings.EqualFold(alias, id) {
				return &models[i]
			}
		}
	}
	return nil
}

func defaultModel(models []protocol.AgentModelDefinition) *protocol.AgentModelDefinition {
	for i := range models {
		if models[i].IsDefault {
			return &models[i]
		}
	}
	if len(models) > 0 {
		return &models[0]
	}
	return nil
}

// resolveThinking keeps a preferred thinking option only when the model offers it, otherwise falls back to the model's default.
func resolveThinking(m *protocol.AgentModelDefinition, preferred string) string {
	if preferred != "" {
		for _, o := range m.ThinkingOptions {
			if o.ID == preferred {
				return preferred
			}
		}
	}
	return m.DefaultThinkingOptionID
}

func dedupe(in []Candidate) []Candidate {
	if len(in) <= 1 {
		return in
	}
	if len(in) <= 16 {
		n := 0
		for i := range in {
			c := in[i]
			dup := false
			for j := 0; j < n; j++ {
				if in[j] == c {
					dup = true
					break
				}
			}
			if !dup {
				in[n] = c
				n++
			}
		}
		return in[:n]
	}
	seen := make(map[Candidate]bool, len(in))
	out := make([]Candidate, 0, len(in))
	for _, c := range in {
		if seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}
