package state

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

const quarantineAttr = "com.apple.quarantine"

// markDownloaded has Gatekeeper check the file at path before it first runs, as browsers do. A mark the web view set stays. File systems without attributes take none, which leaves the file as if it had been copied.
func markDownloaded(path string) {
	if _, err := unix.Lgetxattr(path, quarantineAttr, nil); err == nil {
		return
	}
	mark := fmt.Sprintf("0081;%08x;Kaji;%s", time.Now().Unix(), strings.ToUpper(uuid.NewString()))
	_ = unix.Lsetxattr(path, quarantineAttr, []byte(mark), 0)
}
