package state

// QuickReplies returns short, safe follow-ups that can be inserted into the composer without interrupting the current agent turn. The list mirrors the high-frequency hold-to-send phrases Alma exposes on mobile while keeping the desktop interaction keyboard and mouse friendly.
func QuickReplies() []string {
	return []string{
		"Continue",
		"OK, go ahead",
		"Commit and push",
		"Explain that again, simpler",
		"Stop, don't change anything yet",
		"Thanks!",
	}
}
