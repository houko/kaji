package lab

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yldm/kaji/packages/protocol"
)

func TestPruneKeepsOwnedAndUnknownData(t *testing.T) {
	l := newLab(t)
	require := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	require(os.MkdirAll(filepath.Join(l.root, "versions"), 0700))
	var ids []string
	for i := range 11 {
		dir, err := os.MkdirTemp(l.root, "build-")
		require(err)
		data := []byte(fmt.Sprint(i))
		for _, name := range []string{"kaji", "kaji-cli"} {
			require(os.WriteFile(binary(dir, name), data, 0700))
		}
		id, err := l.publish(dir, Manifest{Channel: "development", Platform: runtime.GOOS + "/" + runtime.GOARCH, Protocol: protocol.ProtocolVersion, Source: "github.com/yldm/kaji", Revision: strings.Repeat("1", 40), App: hash(data), Server: hash(data)})
		require(err)
		ids = append(ids, id)
	}
	l.Active, l.Previous = ids[0], ids[1]
	l.Groups["running"] = &Group{Owner: ids[2], Cwd: l.release(ids[9])}
	l.Groups["moving"] = &Group{Owner: ids[3], Move: &Transfer{From: ids[3], To: ids[4]}}
	l.Desktops = map[int]string{os.Getpid(): ids[5]}
	require(os.WriteFile(filepath.Join(l.release(ids[6]), "user-data"), []byte("keep"), 0600))
	require(os.WriteFile(binary(l.release(ids[7]), "kaji"), []byte("modified"), 0700))
	for _, apply := range []bool{false, true, true} {
		selected, err := l.prune(apply)
		require(err)
		if len(selected) > 1 || len(selected) == 1 && selected[0] != ids[8] {
			t.Fatal("unexpected candidates", selected)
		}
		for i, id := range ids {
			_, err := os.Stat(l.release(id))
			if (apply && i == 8) != os.IsNotExist(err) {
				t.Fatalf("release %d changed unexpectedly: %v", i, err)
			}
		}
	}
}
