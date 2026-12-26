package protocol

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// MaxQuickReplies is the most quick replies a list holds.
	MaxQuickReplies = 20
	// MaxQuickReplyRunes is the length of the longest quick reply.
	MaxQuickReplyRunes = 500
)

// CleanQuickReplies puts each reply on one line and drops the empty ones and repeats.
func CleanQuickReplies(list []string) []string {
	var out []string
	for _, reply := range list {
		if reply = strings.Join(strings.Fields(reply), " "); reply != "" && !slices.Contains(out, reply) {
			out = append(out, reply)
		}
	}
	return out
}

// ValidateQuickReplies checks the list of quick replies.
func ValidateQuickReplies(list []string) error {
	if len(list) > MaxQuickReplies {
		return fmt.Errorf("at most %d quick replies are allowed, got %d", MaxQuickReplies, len(list))
	}
	for i, reply := range list {
		if n := utf8.RuneCountInString(reply); n > MaxQuickReplyRunes {
			return fmt.Errorf("quick reply %d has %d characters, at most %d are allowed", i+1, n, MaxQuickReplyRunes)
		}
	}
	return nil
}
