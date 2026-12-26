//go:build !js

package providers

import (
	"slices"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// editPartBytes is what one side of an edit weighs in a conversation, well within the budget of a tool call.
	editPartBytes = protocol.TimelineToolCallBudget / 4
	// editContext is how many unchanged lines stay around a change.
	editContext = 3
	// editGap stands on both sides for the lines left out between two changes.
	editGap = "⋯"
)

// editPart is the changed lines of one file with a few around them, before and after.
type editPart struct {
	file          string
	before, after []string
}

// joinEditParts gives an edit's text before and after. Each of several files begins with its path. What no longer fits is left out.
func joinEditParts(parts []editPart) (before, after string) {
	var a, b strings.Builder
	write := func(out *strings.Builder, line string) {
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(line)
	}
	for _, p := range parts {
		size := func(lines []string) (n int) {
			for _, l := range lines {
				n += len(l) + 1
			}
			return n
		}
		if a.Len()+size(p.before)+len(p.file) > editPartBytes || b.Len()+size(p.after)+len(p.file) > editPartBytes {
			write(&a, editGap)
			write(&b, editGap)
			break
		}
		if len(parts) > 1 {
			write(&a, p.file)
			write(&b, p.file)
		}
		for _, l := range p.before {
			write(&a, l)
		}
		for _, l := range p.after {
			write(&b, l)
		}
	}
	return a.String(), b.String()
}

// changedPart leaves of a whole file before and after only what changed, with a few lines around it.
func changedPart(file, before, after string) editPart {
	a, b := splitLines(before), splitLines(after)
	start := 0
	for start < min(len(a), len(b)) && a[start] == b[start] {
		start++
	}
	end := 0
	for end < min(len(a), len(b))-start && a[len(a)-1-end] == b[len(b)-1-end] {
		end++
	}
	start, end = max(0, start-editContext), max(0, end-editContext)
	return editPart{file: file, before: a[start : len(a)-end], after: b[start : len(b)-end]}
}

// hunksPart reads the hunks of a unified diff of file.
func hunksPart(file, diff string) editPart {
	p := editPart{file: file}
	var oldLeft, newLeft int
	first := true
	for _, line := range splitLines(diff) {
		if oldLeft <= 0 && newLeft <= 0 {
			if o, n, ok := hunkSize(line); ok {
				oldLeft, newLeft = o, n
				if !first {
					p.before, p.after = append(p.before, editGap), append(p.after, editGap)
				}
				first = false
			}
			continue
		}
		mark, text := byte(' '), ""
		if line != "" {
			mark, text = line[0], line[1:]
		}
		switch mark {
		case '-':
			p.before = append(p.before, text)
			oldLeft--
		case '+':
			p.after = append(p.after, text)
			newLeft--
		case ' ':
			p.before, p.after = append(p.before, text), append(p.after, text)
			oldLeft--
			newLeft--
		}
	}
	return p
}

// hunkSize reads how many lines a hunk has before and after from its header, "@@ -1,4 +1,6 @@".
func hunkSize(line string) (before, after int, ok bool) {
	fields := strings.Fields(line)
	if len(fields) < 4 || fields[0] != "@@" || !strings.HasPrefix(fields[1], "-") || !strings.HasPrefix(fields[2], "+") {
		return 0, 0, false
	}
	count := func(r string) (int, bool) {
		_, n, ok := strings.Cut(r[1:], ",")
		if !ok {
			return 1, true
		}
		v, err := strconv.Atoi(n)
		return v, err == nil
	}
	before, okBefore := count(fields[1])
	after, okAfter := count(fields[2])
	return before, after, okBefore && okAfter
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// codexEditParts are the changes of a file change. The app-server gives each a diff, which is the whole file for one that is new or deleted, and a rollout file names the parts apart.
func codexEditParts(item map[string]any) []editPart {
	var parts []editPart
	add := func(file, kind, diff string) {
		if file == "" || diff == "" {
			return
		}
		switch kind {
		case "add":
			parts = append(parts, editPart{file: file, after: splitLines(diff)})
		case "delete":
			parts = append(parts, editPart{file: file, before: splitLines(diff)})
		default:
			parts = append(parts, hunksPart(file, diff))
		}
	}
	switch changes := item["changes"].(type) {
	case []any:
		for _, c := range changes {
			if m, _ := c.(map[string]any); m != nil {
				kind := firstString(m, "kind")
				if k, _ := m["kind"].(map[string]any); k != nil {
					kind = firstString(k, "type")
				}
				add(firstString(m, "path"), kind, firstString(m, "diff"))
			}
		}
	case map[string]any:
		for _, file := range sortedKeys(changes) {
			if m, _ := changes[file].(map[string]any); m != nil {
				add(file, firstString(m, "type"), firstString(m, "unified_diff", "content"))
			}
		}
	}
	return slices.DeleteFunc(parts, func(p editPart) bool { return len(p.before) == 0 && len(p.after) == 0 })
}

// acpEditParts are the changes that a call's content shows as diffs, each with the whole file before and after.
func acpEditParts(content any) []editPart {
	var parts []editPart
	blocks, _ := content.([]any)
	for _, b := range blocks {
		m, _ := b.(map[string]any)
		if m == nil || firstString(m, "type") != "diff" {
			continue
		}
		before, _ := m["oldText"].(string)
		after, _ := m["newText"].(string)
		if before != after {
			parts = append(parts, changedPart(firstString(m, "path"), before, after))
		}
	}
	return parts
}
