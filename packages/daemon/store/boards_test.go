//go:build !js

package store

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBoardsAndCardsCRUD(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	b, err := st.SaveBoard(protocol.Board{ID: "brd-1", ProjectID: "proj-1", Name: "Board"})
	if err != nil || b.CreatedAt.IsZero() {
		t.Fatalf("save board: %+v %v", b, err)
	}
	if _, err := st.SaveBoard(protocol.Board{ID: "brd-2", ProjectID: "proj-2", Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.ListBoards("proj-1"); len(list) != 1 || list[0].ID != "brd-1" {
		t.Fatalf("project boards: %+v", list)
	}
	if list, _ := st.ListBoards(""); len(list) != 2 {
		t.Fatalf("all boards: %+v", list)
	}

	card, err := st.SaveBoardCard(protocol.BoardCard{ID: "card-1", BoardID: "brd-1", Title: "Fix login", Status: protocol.BoardTodo, NeedsYou: true})
	if err != nil || card.CreatedAt.IsZero() || card.UpdatedAt.IsZero() || card.NeedsYou {
		t.Fatalf("save card: %+v %v", card, err)
	}
	card.SessionID = "se-1"
	if _, err := st.SaveBoardCard(card); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveBoardCard(protocol.BoardCard{ID: "card-2", BoardID: "brd-1", Title: "Docs", Status: protocol.BoardTodo}); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.BoardCardsForSession("se-1"); len(got) != 1 || got[0].ID != "card-1" {
		t.Fatalf("cards for session: %+v", got)
	}
	if got, _ := st.BoardCardsForSession(""); len(got) != 0 {
		t.Fatalf("an empty session ID matched cards: %+v", got)
	}
	if got, ok, _ := st.GetBoardCard("card-1"); !ok || got.SessionID != "se-1" || !got.CreatedAt.Equal(card.CreatedAt) {
		t.Fatalf("get card: %+v", got)
	}
	if err := st.DeleteBoardCard("card-2"); err != nil {
		t.Fatal(err)
	}
	if cards, _ := st.ListBoardCards("brd-1"); len(cards) != 1 {
		t.Fatalf("cards after delete: %+v", cards)
	}

	// Deleting a board takes its cards with it.
	if err := st.DeleteBoard("brd-1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.GetBoard("brd-1"); ok {
		t.Fatal("board still there")
	}
	if _, ok, _ := st.GetBoardCard("card-1"); ok {
		t.Fatal("card of a deleted board still there")
	}
}
