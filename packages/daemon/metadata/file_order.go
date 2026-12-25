//go:build !js

package metadata

import (
	"context"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/protocol/diffrank"
)

const fileOrderContract = "Order the changed files of a code change for a reviewer reading it top to bottom.\n" +
	"Put first the files that explain the change: entry points and the core of the change, then the interfaces, protocols and schemas it touches, then the remaining sources. Place each test right after the source it covers, and documentation last.\n" +
	"Return every path from the list exactly once, spelled exactly as given. Do not add, drop or rename paths.\n" +
	"Do not read files, write files, run tools, or execute commands."

// fileOrderTimeout bounds the model's ordering of a diff, which the diff pane waits on in the background; past it the heuristic order stands.
const fileOrderTimeout = 90 * time.Second

var fileOrderSchema = newStaticSchema("DiffFileOrder", map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []string{"paths"},
	"properties": map[string]any{
		"paths": map[string]any{
			"type":        "array",
			"items":       map[string]any{"type": "string"},
			"description": "Every changed file path exactly once, in the order a reviewer should read them.",
		},
	},
})

type fileOrderReply struct {
	Paths []string `json:"paths"`
}

// FileOrderPrompt renders the prompt that asks for a reading order of the hand-written files of a diff, the heuristic order offered as the starting point.
func FileOrderPrompt(files []protocol.CheckoutDiffRankFile, heuristic []string) string {
	byPath := make(map[string]int, len(files))
	listEst := len("Changed files (status, path, lines added and deleted), in a suggested order:")
	for i := range files {
		byPath[files[i].Path] = i
		listEst += 16 + len(files[i].Status) + len(files[i].Path)
	}
	var b strings.Builder
	writeMetadataPromptHeader(&b, PromptOptions{
		Contract: fileOrderContract,
		After:    "Return JSON only with a single field 'paths'.",
	}, listEst)
	b.WriteString("\n\nChanged files (status, path, lines added and deleted), in a suggested order:")
	var numBuf [24]byte
	for _, p := range heuristic {
		var f protocol.CheckoutDiffRankFile
		if idx, ok := byPath[p]; ok {
			f = files[idx]
		}
		b.WriteByte('\n')
		b.WriteString(f.Status)
		b.WriteByte('\t')
		b.WriteString(f.Path)
		b.WriteString("\t(+")
		b.Write(strconv.AppendInt(numBuf[:0], int64(f.Additions), 10))
		b.WriteString(" -")
		b.Write(strconv.AppendInt(numBuf[:0], int64(f.Deletions), 10))
		b.WriteByte(')')
	}
	return b.String()
}

// RankDiffFiles orders a diff's files for reading. A diff outside protocol.DiffRankMinFiles..DiffRankMaxFiles files is skipped. Otherwise the metadata model orders the hand-written files when metadata generation is configured with models, its answer accepted only as a permutation of them, and the heuristic order stands in whenever it is not; generated files always come last, in heuristic order.
func (s *Service) RankDiffFiles(ctx context.Context, cwd string, files []protocol.CheckoutDiffRankFile) (paths []string, source string) {
	if len(files) < protocol.DiffRankMinFiles || len(files) > protocol.DiffRankMaxFiles {
		return nil, protocol.DiffRankSourceSkipped
	}
	heuristic := diffrank.Heuristic(files)
	generated := map[string]bool{}
	var authored []protocol.CheckoutDiffRankFile
	for _, f := range files {
		if f.Generated {
			generated[f.Path] = true
		} else {
			authored = append(authored, f)
		}
	}
	if len(authored) < protocol.DiffRankMinFiles {
		return heuristic, protocol.DiffRankSourceHeuristic
	}
	// Ranking runs after every finished turn, so a model is asked only when metadata generation names its models (Manual mode); Automatic mode keeps the free heuristic.
	cfg := s.config()
	if len(cfg.Providers) == 0 {
		return heuristic, protocol.DiffRankSourceHeuristic
	}
	candidates := ResolveCandidates(s.providers().Snapshots(ctx), cfg, nil)
	if len(candidates) == 0 {
		return heuristic, protocol.DiffRankSourceHeuristic
	}
	var authoredOrder, generatedOrder []string
	for _, p := range heuristic {
		if generated[p] {
			generatedOrder = append(generatedOrder, p)
		} else {
			authoredOrder = append(authoredOrder, p)
		}
	}
	validate := func(r *fileOrderReply) []string { return diffrank.CheckPermutation(r.Paths, authoredOrder) }
	out, err := GenerateWithFallback(ctx, s.providers(), cwd, FileOrderPrompt(authored, authoredOrder), fileOrderSchema, validate, candidates, fileOrderTimeout)
	if err != nil {
		log.Printf("metadata: diff file order in %s fell back to the heuristic: %v", cwd, err)
		return heuristic, protocol.DiffRankSourceHeuristic
	}
	return append(out.Paths, generatedOrder...), protocol.DiffRankSourceModel
}
