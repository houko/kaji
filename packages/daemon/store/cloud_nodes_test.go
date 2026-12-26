//go:build !js

package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCloudNodesSurviveAReopen(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	first := CloudNodeRecord{Node: protocol.CloudNode{ID: "b", Phase: protocol.CloudNodeCreating, CreatedAt: now}, Image: "ami", RequestedAt: now}
	for _, rec := range []CloudNodeRecord{first, {Node: protocol.CloudNode{ID: "a"}}, {Node: protocol.CloudNode{ID: "c"}}} {
		if err := st.SaveCloudNode(rec); err != nil {
			t.Fatal(err)
		}
	}
	first.Node.Phase, first.Node.IdleSince, first.Seen, first.CheckedAt = protocol.CloudNodeReady, &now, true, now
	if err := st.SaveCloudNode(first); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteCloudNode("a"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err = Open(home); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.ListCloudNodes()
	if err != nil || len(got) != 2 || !reflect.DeepEqual(got[0], first) || got[1].Node.ID != "c" {
		t.Fatalf("nodes = %+v %v", got, err)
	}
}
