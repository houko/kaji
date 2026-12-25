//go:build !js

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func openSearchStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if !st.searchFTS {
		t.Fatal("the bundled SQLite should provide the FTS5 trigram index")
	}
	return st
}

func searchHits(t *testing.T, st *Store, sessionIDs []string, terms ...string) []SearchHit {
	t.Helper()
	q := SearchTextQuery{SessionIDs: sessionIDs}
	for _, term := range terms {
		q.Terms = append(q.Terms, protocol.NormalizeSearchText(term))
	}
	hits, _, err := st.SearchText(q)
	if err != nil {
		t.Fatal(err)
	}
	return hits
}

func TestSearchIndexTextMatching(t *testing.T) {
	st := openSearchStore(t)
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-1", Title: "Menu work", Provider: "claude"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-2", Title: "Café redesign", Provider: "codex"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendTimelineRow("se-1", 0, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Add the café menu to the 東京都庁 page"}); err != nil {
		t.Fatal(err)
	}
	ids := []string{"se-1", "se-2"}

	// Accents fold both ways, and the session whose title matches ranks above a message match.
	hits := searchHits(t, st, ids, "CAFE")
	if len(hits) != 2 || hits[0].SessionID != "se-2" || hits[0].Kind != protocol.SearchKindTitle || hits[1].Kind != protocol.SearchKindMessage {
		t.Fatalf("cafe should find the title first, then the message: %+v", hits)
	}
	if hits[1].Snippet != "Add the café menu to the 東京都庁 page" || hits[1].ItemType != string(protocol.TimelineUserMessage) {
		t.Fatalf("message snippet comes from the original text: %+v", hits[1])
	}
	// A two-character CJK word is shorter than a trigram and goes through instr; a four-character one through the trigram index.
	if hits := searchHits(t, st, ids, "東京"); len(hits) != 1 || hits[0].SessionID != "se-1" {
		t.Fatalf("two-character CJK word: %+v", hits)
	}
	if hits := searchHits(t, st, ids, "東京都庁"); len(hits) != 1 {
		t.Fatalf("four-character CJK word: %+v", hits)
	}
	// Item JSON keys are never indexed.
	for _, key := range []string{"itemType", "user_message", "text"} {
		if hits := searchHits(t, st, ids, key); len(hits) != 0 {
			t.Fatalf("%q matched raw JSON: %+v", key, hits)
		}
	}
	// A streaming assistant message is indexed once it settles.
	row, err := st.AppendTimelineRow("se-1", 0, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "partial", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	if hits := searchHits(t, st, ids, "partial"); len(hits) != 0 {
		t.Fatalf("streaming rows wait: %+v", hits)
	}
	row.Item.Text, row.Item.Streaming = "partial answer done", false
	if err := st.UpdateTimelineRow(row); err != nil {
		t.Fatal(err)
	}
	if hits := searchHits(t, st, ids, "answer done"); len(hits) != 1 || hits[0].Seq != row.Sequence {
		t.Fatalf("settled row: %+v", hits)
	}
	// Retiring rows by a rewind removes them from the index.
	if err := st.RetireTimelineAfter("se-1", 1); err != nil {
		t.Fatal(err)
	}
	if hits := searchHits(t, st, ids, "answer"); len(hits) != 0 {
		t.Fatalf("retired rows stay out of results: %+v", hits)
	}
	// Renaming rewrites the title row.
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-2", Title: "Bakery redesign", Provider: "codex"}); err != nil {
		t.Fatal(err)
	}
	if hits := searchHits(t, st, ids, "cafe"); len(hits) != 1 || hits[0].SessionID != "se-1" {
		t.Fatalf("old title should no longer match: %+v", hits)
	}
	if err := st.DeleteSession("se-1"); err != nil {
		t.Fatal(err)
	}
	if hits := searchHits(t, st, ids, "cafe"); len(hits) != 0 {
		t.Fatalf("deleted session stays out of results: %+v", hits)
	}
}

func TestSearchIndexFiles(t *testing.T) {
	st := openSearchStore(t)
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-1", WorkspaceID: "ws-1", Cwd: "/repo", Title: "Edits"}); err != nil {
		t.Fatal(err)
	}
	edit, err := st.AppendTimelineRow("se-1", 0, protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Edit", ToolStatus: protocol.ToolCallRunning, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "/repo/src/auth.ts"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendTimelineRow("se-1", 0, protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Read", Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: "/repo/src/read-only.ts"}}); err != nil {
		t.Fatal(err)
	}
	failed, err := st.AppendTimelineRow("se-1", 0, protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Write", ToolStatus: protocol.ToolCallRunning, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailWrite, FilePath: "src/never.ts"}})
	if err != nil {
		t.Fatal(err)
	}
	failed.Item.ToolStatus = protocol.ToolCallFailed
	if err := st.UpdateTimelineRow(failed); err != nil {
		t.Fatal(err)
	}
	turn, err := st.AppendTimelineRow("se-1", 0, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "rename the docs"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordSessionFiles("se-1", turn.Sequence, time.Now().Add(time.Second), []string{"docs/guide.md", "src/auth.ts"}, protocol.SessionFileSourceDiff); err != nil {
		t.Fatal(err)
	}

	files, err := st.SessionFiles(SessionFilesQuery{SessionIDs: []string{"se-1"}, Patterns: []string{"src/**"}})
	if err != nil {
		t.Fatal(err)
	}
	// The edit and the turn diff both touched src/auth.ts; the latest change wins. Reads and failed writes are not changes.
	if len(files) != 1 || files[0].Path != "src/auth.ts" || files[0].Source != protocol.SessionFileSourceDiff || files[0].WorkspaceID != "ws-1" {
		t.Fatalf("src files: %+v", files)
	}
	files, err = st.SessionFiles(SessionFilesQuery{SessionIDs: []string{"se-1"}, Patterns: []string{"auth.ts"}, Before: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Source != protocol.SessionFileSourceTool || files[0].TurnSeq != edit.Sequence {
		t.Fatalf("tool edit before the diff: %+v", files)
	}
	if files, _ := st.SessionFiles(SessionFilesQuery{SessionIDs: []string{"se-1"}, Patterns: []string{"docs/guide.md"}}); len(files) != 1 {
		t.Fatalf("diff file: %+v", files)
	}
	// A rewind past the turn drops its files.
	if err := st.RetireTimelineAfter("se-1", edit.Sequence); err != nil {
		t.Fatal(err)
	}
	if files, _ := st.SessionFiles(SessionFilesQuery{SessionIDs: []string{"se-1"}, Patterns: []string{"docs"}}); len(files) != 0 {
		t.Fatalf("retired turn files: %+v", files)
	}
}

func TestSearchIndexBackfillResumes(t *testing.T) {
	st := openSearchStore(t)
	if _, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-1", Cwd: "/repo", Title: "Old session"}); err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"alpha one", "beta two", "gamma three", "delta four", "epsilon five"} {
		item := protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: text}
		if i == 1 {
			item.CheckpointRef, item.EndCheckpointRef = "start-1", "end-1"
		}
		if i == 3 {
			item.CheckpointRef, item.EndCheckpointRef = "pruned", "pruned-end"
		}
		if _, err := st.AppendTimelineRow("se-1", 0, item); err != nil {
			t.Fatal(err)
		}
	}
	// A database from before the index: rows exist, the index is empty and the backfill has not started.
	for _, q := range []string{`DELETE FROM session_search_text`, `DELETE FROM session_files`, `UPDATE store_meta SET value = '0' WHERE key = '` + searchBackfillKey + `'`} {
		if _, err := st.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	defer func(n int) { searchBackfillBatch = n }(searchBackfillBatch)
	searchBackfillBatch = 2
	diffs := func(_ context.Context, cwd, from, to string) ([]string, error) {
		if from == "pruned" {
			return nil, errors.New("bad object")
		}
		return []string{"lib/" + from + ".go"}, nil
	}

	// The first step indexes two rows, then the backfill is interrupted.
	if done, err := st.backfillSearchBatch(context.Background(), diffs); err != nil || done {
		t.Fatalf("first batch: done=%v err=%v", done, err)
	}
	if hits := searchHits(t, st, []string{"se-1"}, "two"); len(hits) != 1 {
		t.Fatalf("first batch indexed: %+v", hits)
	}
	if hits := searchHits(t, st, []string{"se-1"}, "five"); len(hits) != 0 {
		t.Fatalf("later rows wait for the next run: %+v", hits)
	}
	var cursor string
	if err := st.db.QueryRow(`SELECT value FROM store_meta WHERE key = ?`, searchBackfillKey).Scan(&cursor); err != nil || cursor == "0" || cursor == "-1" {
		t.Fatalf("cursor after one batch: %q %v", cursor, err)
	}

	// A later run resumes from the cursor and completes, titles included; pruned checkpoints are skipped silently.
	if err := st.BackfillSearchIndex(context.Background(), diffs); err != nil {
		t.Fatal(err)
	}
	for _, term := range []string{"alpha", "five", "old session"} {
		if hits := searchHits(t, st, []string{"se-1"}, term); len(hits) != 1 {
			t.Fatalf("%q after backfill: %+v", term, hits)
		}
	}
	files, err := st.SessionFiles(SessionFilesQuery{SessionIDs: []string{"se-1"}, Patterns: []string{"lib/**"}})
	if err != nil || len(files) != 1 || files[0].Path != "lib/start-1.go" {
		t.Fatalf("backfilled diff files: %+v %v", files, err)
	}
	if err := st.db.QueryRow(`SELECT value FROM store_meta WHERE key = ?`, searchBackfillKey).Scan(&cursor); err != nil || cursor != "-1" {
		t.Fatalf("cursor after completion: %q %v", cursor, err)
	}
	if done, err := st.backfillSearchBatch(context.Background(), diffs); err != nil || !done {
		t.Fatalf("a finished backfill returns at once: %v %v", done, err)
	}
}
