package reviewdata

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ToolEdit is the text of an edit before and after; a written file is new as a whole. ok is false for a call that shows neither.
func ToolEdit(d *protocol.ToolCallDetail) (before, after string, ok bool) {
	switch {
	case d == nil:
		return "", "", false
	case d.OldString != "" || d.NewString != "":
		return d.OldString, d.NewString, true
	case d.Type == protocol.ToolDetailWrite && d.Content != "":
		return "", d.Content, true
	}
	return "", "", false
}

// BesidesEdit is what a call that ToolEdit shows left otherwise.
func BesidesEdit(d *protocol.ToolCallDetail) string {
	if _, _, ok := ToolEdit(d); !ok {
		return ToolOutput(d)
	}
	rest := *d
	rest.OldString, rest.NewString, rest.Content, rest.RawInput = "", "", "", nil
	return ToolOutput(&rest)
}

// ToolInput is what a tool was given, for one that shows nothing else.
func ToolInput(d *protocol.ToolCallDetail) string {
	if len(d.RawInput) == 0 {
		return ""
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if enc.Encode(d.RawInput) != nil {
		return ""
	}
	return strings.TrimRight(out.String(), "\n")
}
