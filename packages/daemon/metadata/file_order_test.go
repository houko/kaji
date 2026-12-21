//go:build !js

package metadata

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/protocol/diffrank"
)

func rankFiles() []protocol.CheckoutDiffRankFile {
	return []protocol.CheckoutDiffRankFile{
		{Path: "README.md", Additions: 3},
		{Path: "api/service.go", Additions: 30},
		{Path: "cmd/main.go", Additions: 2},
		{Path: "go.sum", Additions: 400, Generated: true},
	}
}

func rankService(src fakeSource, cfg protocol.MetadataGenerationConfig) *Service {
	return NewService(nil, func() ProviderSource { return src }, func() protocol.MetadataGenerationConfig { return cfg })
}

func TestRankDiffFilesSkipsOutsideBounds(t *testing.T) {
	s := rankService(fakeSource{}, protocol.MetadataGenerationConfig{})
	if paths, source := s.RankDiffFiles(t.Context(), "/repo", rankFiles()[:1]); source != protocol.DiffRankSourceSkipped || paths != nil {
		t.Fatalf("one file: %v %q, want skipped", paths, source)
	}
	many := make([]protocol.CheckoutDiffRankFile, protocol.DiffRankMaxFiles+1)
	for i := range many {
		many[i] = protocol.CheckoutDiffRankFile{Path: fmt.Sprintf("f%03d.go", i)}
	}
	if paths, source := s.RankDiffFiles(t.Context(), "/repo", many); source != protocol.DiffRankSourceSkipped || paths != nil {
		t.Fatalf("%d files: %d paths %q, want skipped", len(many), len(paths), source)
	}
}

func TestRankDiffFilesWithoutModelUsesHeuristic(t *testing.T) {
	// Automatic mode does not spend a model on every finished turn, even with a ready small model.
	ready := &scriptedProvider{id: "haiku", status: protocol.ProviderStatusReady, reply: func(providers.TurnRequest) (string, error) {
		return "", errors.New("automatic mode must not ask a model")
	}}
	s := rankService(fakeSource{"haiku": ready}, protocol.MetadataGenerationConfig{})
	paths, source := s.RankDiffFiles(t.Context(), "/repo", rankFiles())
	if source != protocol.DiffRankSourceHeuristic || !slices.Equal(paths, diffrank.Heuristic(rankFiles())) {
		t.Fatalf("got %v %q, want the heuristic order", paths, source)
	}
}

func TestRankDiffFilesModelOrder(t *testing.T) {
	model := &scriptedProvider{id: "small", status: protocol.ProviderStatusReady, reply: func(req providers.TurnRequest) (string, error) {
		if strings.Contains(req.Prompt, "go.sum") {
			return "", errors.New("generated files must not reach the model")
		}
		return `{"paths":["README.md","api/service.go","cmd/main.go"]}`, nil
	}}
	s := rankService(fakeSource{"small": model}, protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: "small"}}})
	paths, source := s.RankDiffFiles(t.Context(), "/repo", rankFiles())
	want := []string{"README.md", "api/service.go", "cmd/main.go", "go.sum"}
	if source != protocol.DiffRankSourceModel || !slices.Equal(paths, want) {
		t.Fatalf("got %v %q, want the model's order with go.sum last", paths, source)
	}
}

func TestRankDiffFilesRejectsNonPermutation(t *testing.T) {
	calls := 0
	model := &scriptedProvider{id: "small", status: protocol.ProviderStatusReady, reply: func(providers.TurnRequest) (string, error) {
		calls++
		return `{"paths":["api/service.go","api/service.go","made/up.go"]}`, nil
	}}
	s := rankService(fakeSource{"small": model}, protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: "small"}}})
	paths, source := s.RankDiffFiles(t.Context(), "/repo", rankFiles())
	if source != protocol.DiffRankSourceHeuristic || !slices.Equal(paths, diffrank.Heuristic(rankFiles())) {
		t.Fatalf("got %v %q, want the heuristic after an invalid answer", paths, source)
	}
	if calls != DefaultMaxRetries+1 {
		t.Fatalf("model asked %d times, want %d (retried with the validation errors)", calls, DefaultMaxRetries+1)
	}
}

func TestRankDiffFilesModelFailureFallsBack(t *testing.T) {
	model := &scriptedProvider{id: "small", status: protocol.ProviderStatusReady, reply: func(providers.TurnRequest) (string, error) {
		return "", errors.New("model overloaded")
	}}
	s := rankService(fakeSource{"small": model}, protocol.MetadataGenerationConfig{Providers: []protocol.MetadataGenerationProvider{{Provider: "small"}}})
	paths, source := s.RankDiffFiles(t.Context(), "/repo", rankFiles())
	if source != protocol.DiffRankSourceHeuristic || !slices.Equal(paths, diffrank.Heuristic(rankFiles())) {
		t.Fatalf("got %v %q, want the heuristic after a model failure", paths, source)
	}
}
