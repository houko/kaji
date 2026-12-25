package protocol

// Session visuals: self-contained HTML pages a session publishes with the render_visual tool. The daemon stores each one in its workspace and appends a TimelineVisual item, and clients read the page through file.read so remote, web and mobile clients show it too.

// VisualsDir is the workspace-relative directory that holds published visuals.
const VisualsDir = ".kaji/visuals"

// Height bounds of a visual card in points.
const (
	VisualMinHeight     = 120
	VisualMaxHeight     = 640
	VisualDefaultHeight = 320
)

// VisualPath is the workspace-relative path of a published visual's page.
func VisualPath(visualID string) string {
	return VisualsDir + "/" + visualID + ".html"
}

// ClampVisualHeight bounds a requested visual height to the card's range, using the default for an unset height.
func ClampVisualHeight(h int) int {
	if h <= 0 {
		return VisualDefaultHeight
	}
	return min(max(h, VisualMinHeight), VisualMaxHeight)
}
