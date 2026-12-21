package studio

import (
	"github.com/yldm-ai/kaji-assets/runtime/motion"
	"os"
	"path/filepath"
	"testing"
)

func TestLiveRevision(t *testing.T) {
	root := t.TempDir()
	if _, err := readLiveAssets(root, "../bad"); err == nil {
		t.Fatal("unsafe revision accepted")
	}
	rev := "a258216a-12a0-447a-8d2a-7c865eebf392"
	dir := filepath.Join(root, rev)
	if err := os.CopyFS(filepath.Join(dir, "studio"), assets); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(dir, "motion"), motion.Art); err != nil {
		t.Fatal(err)
	}
	set, err := readLiveAssets(root, rev)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.art["ceo"]) == 0 || set.plans[1][0].level != 1 {
		t.Fatal("missing art or plans")
	}
	if err := os.WriteFile(filepath.Join(dir, "studio/models/office.layout.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readLiveAssets(root, rev); err == nil {
		t.Fatal("incomplete revision accepted")
	}
}
