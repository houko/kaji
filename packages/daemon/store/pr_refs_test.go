//go:build !js

package store

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSessionPRRefsRoundTrip(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ref := func(session, url string, n int) protocol.SessionPRRef {
		r, _ := protocol.ParseChangeRequestURL(url)
		return protocol.SessionPRRef{SessionID: session, Origin: protocol.SessionPRRefMentioned, FirstSeenAt: time.Unix(int64(n), 0).UTC(), ChangeRequestRef: r}
	}
	a1 := ref("a", "https://github.com/acme/widgets/pull/2", 1)
	a2 := ref("a", "https://github.com/acme/widgets/pull/1", 2)
	b1 := ref("b", "https://github.com/acme/widgets/pull/2", 3)
	for _, r := range []protocol.SessionPRRef{a1, a2, b1} {
		if err := st.SaveSessionPRRef(r); err != nil {
			t.Fatal(err)
		}
	}
	// Updating a ref keeps its position: refs list in first-seen order.
	a1.Origin = protocol.SessionPRRefCreated
	a1.Status = &protocol.ChangeRequestStatus{State: "open", ChecksState: "failed", UnresolvedThreads: 1}
	if err := st.SaveSessionPRRef(a1); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListSessionPRRefs("a")
	if err != nil || len(list) != 2 || list[0].Number != 2 || list[0].Origin != protocol.SessionPRRefCreated || !list[0].NeedsAttention() || list[1].Number != 1 {
		t.Fatalf("session a refs: %+v %v", list, err)
	}
	byURL, err := st.ListSessionPRRefsByURL("https://github.com/acme/widgets/pull/2")
	if err != nil || len(byURL) != 2 {
		t.Fatalf("refs by URL: %+v %v", byURL, err)
	}
	if err := st.DeleteSessionPRRefs("a"); err != nil {
		t.Fatal(err)
	}
	all, err := st.ListSessionPRRefs("")
	if err != nil || len(all) != 1 || all[0].SessionID != "b" {
		t.Fatalf("after delete: %+v %v", all, err)
	}
}
