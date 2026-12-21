//go:build !js

package cmdutil

import (
	"fmt"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// MetadataRequestTimeout leaves room for the daemon's five minute generation deadline.
const MetadataRequestTimeout = 6 * time.Minute

func PrintTitle(id, title string, source protocol.TitleSource) {
	PrintOutput(map[string]any{"id": id, "title": title, "titleSource": source}, func() { fmt.Printf("%s: %s\n", id, title) })
}
