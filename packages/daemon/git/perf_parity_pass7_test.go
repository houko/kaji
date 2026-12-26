//go:build !js

package git

import (
	"crypto/sha1"
	"encoding/hex"
	"path"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDiffParsersParity(t *testing.T) {
	oldOID := "1111111111111111111111111111111111111111"
	newOID := "2222222222222222222222222222222222222222"
	zeroOID := "0000000000000000000000000000000000000000"

	raw := strings.Join([]string{
		":100644 100644 " + oldOID + " " + newOID + " M", "a/mod.go",
		":000000 100644 " + zeroOID + " " + newOID + " A", "b/add.go",
		":100644 000000 " + oldOID + " " + zeroOID + " D", "c/del.go",
		":100644 100644 " + oldOID + " " + newOID + " R100", "old/name.go", "new/name.go",
		":100644 100644 " + oldOID + " " + newOID + " C100", "src/copy.go", "dst/copy.go",
		":100644 100644 " + oldOID + " " + newOID + " M", "img.png",
	}, "\x00") + "\x00"
	num := strings.Join([]string{
		"12\t3\ta/mod.go",
		"50\t0\tb/add.go",
		"0\t20\tc/del.go",
		"2\t1\t", "old/name.go", "new/name.go",
		"4\t0\t", "src/copy.go", "dst/copy.go",
		"-\t-\timg.png",
	}, "\x00") + "\x00"
	patch := "diff --git a/a/mod.go b/a/mod.go\n+hello\n"

	files1, stats1, patches1 := parseRawNumstatAndPatchZ(raw+num+"\x00"+patch, true)
	files2, stats2 := parseRawAndNumstatZ(raw+num, true)
	files3 := parseRawZ(raw, true)
	stats3 := parseNumstatZ(num)

	if !reflect.DeepEqual(files1, files2) || !reflect.DeepEqual(files1, files3) {
		t.Fatalf("files mismatch:\n1=%+v\n2=%+v\n3=%+v", files1, files2, files3)
	}
	if !reflect.DeepEqual(stats1, stats2) || !reflect.DeepEqual(stats1, stats3) {
		t.Fatalf("stats mismatch:\n1=%+v\n2=%+v\n3=%+v", stats1, stats2, stats3)
	}
	if len(files1) != 6 || files1[1].OldBlob != "" || files1[2].NewBlob != "" || files1[3].OldPath != "old/name.go" || files1[4].Status != diffStatusAdded || !stats1["img.png"].binary {
		t.Fatalf("unexpected parsed result: files=%+v stats=%+v", files1, stats1)
	}
	if patches1["a/mod.go"] != patch {
		t.Fatalf("patch=%q want %q", patches1["a/mod.go"], patch)
	}

	add, del := parseNumstatTotals("10\t2\ta.go\n-\t-\timg.png\n5\t7\tdir/b c.go\ninvalid\n")
	if add != 15 || del != 9 {
		t.Fatalf("parseNumstatTotals = (%d,%d), want (15,9)", add, del)
	}
}

func TestBlobIDAndAtRiskHelpersParity(t *testing.T) {
	for _, raw := range [][]byte{{}, []byte("hello"), []byte(strings.Repeat("x", 4096))} {
		h := sha1.New()
		h.Write([]byte("blob " + strconv.Itoa(len(raw)) + "\x00"))
		h.Write(raw)
		want := hex.EncodeToString(h.Sum(nil))
		if got := blobID(raw); got != want {
			t.Errorf("blobID(len=%d) = %q, want %q", len(raw), got, want)
		}
	}

	refGeneratedByPath := func(p string) string {
		p = strings.ReplaceAll(p, "\\", "/")
		base := path.Base(p)
		if generatedLockfiles[base] {
			return protocol.GeneratedReasonLockfile
		}
		for _, pattern := range generatedNamePatterns {
			if ok, _ := path.Match(pattern, base); ok {
				return protocol.GeneratedReasonPattern
			}
		}
		for _, seg := range strings.Split(path.Dir(p), "/") {
			if reason, ok := generatedDirs[seg]; ok {
				return reason
			}
		}
		return ""
	}
	paths := []string{
		"", "go.sum", "a/b/pnpm-lock.yaml", "api/v1/foo.pb.go", "pkg/x_gen.go",
		"py/a_pb2.py", "lib/a.g.dart", "src/x.generated.ts", "zz_generated.go",
		"static/app.min.js", "static/app.min.css", "vendor/a/b.go",
		"web/node_modules/x/y.js", "web\\dist\\bundle.js", "cmd/main.go",
		"dist", "vendor", "dist/a.go", "a/dist/b.go", ".generated.",
	}
	for _, p := range paths {
		if got, want := generatedByPath(p), refGeneratedByPath(p); got != want {
			t.Errorf("generatedByPath(%q) = %q, want %q", p, got, want)
		}
	}

	uploadPaths := []string{
		"",
		protocol.AttachmentUploadDir,
		protocol.AttachmentUploadDir + "/a.png",
		"a/" + protocol.AttachmentUploadDir + "/b.png",
		"a/" + protocol.AttachmentUploadDir + "2/b.png",
		"a/x" + protocol.AttachmentUploadDir + "/b.png",
		"a/b/c.go",
	}
	for _, p := range uploadPaths {
		want := strings.Contains("/"+strings.Trim(strings.ReplaceAll(p, "\\", "/"), "/")+"/", "/"+protocol.AttachmentUploadDir+"/")
		if got := inUploads(p); got != want {
			t.Errorf("inUploads(%q) = %v, want %v", p, got, want)
		}
	}
}
