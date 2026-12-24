//go:build !js

package agent

import (
	"fmt"
	"html"
	"regexp"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var ruleEnd = regexp.MustCompile(`(?i)</(\s*kaji-rule)`)

// ruleBlock is a task rule as the system prompt carries it: marked with its ID and version, so rules cannot run into each other. A closing tag in the rule's own text is escaped, so it cannot end the block early.
func ruleBlock(r protocol.AppliedRule) string {
	return fmt.Sprintf("<kaji-rule id=\"%s\" version=\"%d\">\n%s\n</kaji-rule>", html.EscapeString(r.ID), r.Version, ruleEnd.ReplaceAllString(r.Body, "&lt;/$1"))
}
