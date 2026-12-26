package state

import (
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/windowshot"
)

// ActionWindowPicture puts a picture of the window in front into the message being written.
const ActionWindowPicture = "composer.window-picture"

// TakeWindowPicture is windowshot.Front; tests replace it.
var TakeWindowPicture = windowshot.Front

// AddWindowPicture puts p into the composer the user would write in next and shows it: Home's while Home is on screen or no workspace is open, else the open workspace's. It is not sent.
func (s *AppState) AddWindowPicture(p windowshot.Picture) {
	name := p.FileName(time.Now())
	home, workspace := false, false
	s.Scope.Untrack(func() { home, workspace = s.HomeShown(), s.SelectedWorkspace() != nil })
	if home || !workspace {
		s.ActiveNav.Set(NavHome)
		s.Home.upload(name, "image/png", p.PNG, "")
		return
	}
	s.ActiveNav.Set(NavWorkspace)
	s.ActivePane.Set(PaneChat)
	s.AttachBytes(name, "image/png", p.PNG)
}
