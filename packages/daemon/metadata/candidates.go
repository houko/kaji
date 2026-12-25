//go:build !js

package metadata

import (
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

// demoProviderID is Kaji's scripted demo agent; it replays canned output and cannot follow a JSON schema, so it is never a metadata generation candidate.
const demoProviderID = "demo"

// automaticModeEnabled reports whether Automatic mode may pick candidates. KAJI_METADATA_GENERATION=manual limits generation to a configured Manual list, so nothing reaches a coding agent CLI that merely happens to be installed (test daemons set it).
func automaticModeEnabled() bool {
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("KAJI_METADATA_GENERATION")), "manual")
}

// ResolveCandidates builds the ordered candidate list. A non-empty configured list is Manual mode: only those entries, in order. Otherwise Automatic mode: the built-in defaults matched against ready providers, then the current selection; with KAJI_METADATA_GENERATION=manual Automatic mode has no candidates. Duplicates are removed.
func ResolveCandidates(snapshots []protocol.ProviderSnapshotEntry, cfg protocol.MetadataGenerationConfig, current *Candidate) []Candidate {
	byProvider := make(map[string]protocol.ProviderSnapshotEntry, len(snapshots))
	ready := make([]protocol.ProviderSnapshotEntry, 0, len(snapshots))
	for _, s := range snapshots {
		if !s.Enabled || s.Provider == demoProviderID {
			continue
		}
		byProvider[s.Provider] = s
		if s.Status == protocol.ProviderStatusReady && len(s.Models) > 0 {
			ready = append(ready, s)
		}
	}

	if len(cfg.Providers) > 0 {
		out := make([]Candidate, 0, len(cfg.Providers))
		for _, p := range cfg.Providers {
			if c, ok := resolveConfigured(Candidate{Provider: p.Provider, Model: p.Model, ThinkingOptionID: p.ThinkingOptionID}, byProvider); ok {
				out = append(out, c)
			}
		}
		return dedupe(out)
	}
	if !automaticModeEnabled() {
		return nil
	}

	out := make([]Candidate, 0, len(defaultModelOrder)+1)
	for _, d := range defaultModelOrder {
		if c, ok := resolveBySubstring(ready, d); ok {
			out = append(out, c)
		}
	}
	if current != nil && strings.TrimSpace(current.Provider) != "" && current.Provider != demoProviderID {
		if c, ok := resolveConfigured(*current, byProvider); ok {
			out = append(out, c)
		}
	}
	return dedupe(out)
}

func resolveConfigured(c Candidate, byProvider map[string]protocol.ProviderSnapshotEntry) (Candidate, bool) {
	c.Provider = strings.TrimSpace(c.Provider)
	c.Model = strings.TrimSpace(c.Model)
	if c.Provider == "" || c.Provider == demoProviderID {
		return Candidate{}, false
	}
	entry, known := byProvider[c.Provider]
	if !known {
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

func resolveBySubstring(entries []protocol.ProviderSnapshotEntry, d defaultCandidate) (Candidate, bool) {
	needle := d.modelSubstring
	for _, e := range entries {
		for i := range e.Models {
			m := &e.Models[i]
			if containsFoldASCII(m.ID, needle) || containsFoldASCII(m.Label, needle) {
				return Candidate{Provider: e.Provider, Model: m.ID, ThinkingOptionID: resolveThinking(m, d.thinkingOptionID)}, true
			}
		}
	}
	return Candidate{}, false
}

// containsFoldASCII reports whether s contains lowerNeedle (which must be lowercase ASCII)
// under ASCII case folding, without allocating lowercase copies.
func containsFoldASCII(s, lowerNeedle string) bool {
	nLen := len(lowerNeedle)
	if nLen == 0 {
		return true
	}
	if len(s) < nLen {
		return false
	}
	first := lowerNeedle[0]
	limit := len(s) - nLen
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		matched := true
		for j := 1; j < nLen; j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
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
