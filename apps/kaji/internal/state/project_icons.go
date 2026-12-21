package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ProjectIcon is a project's own icon, found among its files by its host: an SVG, or the PNG bytes of any other image. Both empty means the project has none, or its host cannot look.
type ProjectIcon struct {
	SVG *core.SVG
	PNG []byte
}

// None reports whether the project has no icon to draw.
func (i ProjectIcon) None() bool { return i.SVG == nil && len(i.PNG) == 0 }

// projectIcons caches the icons of the active host's projects: each is asked for once per connection.
type projectIcons struct {
	client *client.Client
	icons  map[string]ProjectIcon
	asked  map[string]bool
	// version changes when an icon arrives, for the views that drew the project without it.
	version *core.Signal[int]
}

// ProjectIcon is the icon of the active host's project id, and asks the host for it the first time; a view reading it draws again when it arrives. Until then, and for a project without one or a host too old to look, it is empty.
func (s *AppState) ProjectIcon(id string) ProjectIcon {
	if id == "" || s.projectIcons.version == nil || !s.ServerInfo.Get().Features.ProjectIcons {
		return ProjectIcon{}
	}
	s.projectIcons.version.Get()
	cl := s.Client()
	if cl == nil {
		return ProjectIcon{}
	}
	s.mu.Lock()
	c := &s.projectIcons
	if c.client != cl {
		c.client, c.icons, c.asked = cl, map[string]ProjectIcon{}, map[string]bool{}
	}
	icon, have := c.icons[id]
	ask := !have && !c.asked[id]
	if ask {
		c.asked[id] = true
	}
	s.mu.Unlock()
	if ask {
		go s.loadProjectIcon(cl, id)
	}
	return icon
}

func (s *AppState) loadProjectIcon(cl *client.Client, id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	resp, err := cl.ProjectIcon(ctx, id)
	if err != nil {
		return
	}
	var icon ProjectIcon
	switch resp.MimeType {
	case protocol.ProjectIconSVG:
		if svg, err := core.ParseSVG(resp.Data); err == nil {
			icon.SVG = svg
		}
	case protocol.ProjectIconPNG:
		icon.PNG = resp.Data
	}
	s.Scope.Post(func() {
		s.mu.Lock()
		c := &s.projectIcons
		stale := c.client != cl
		if !stale {
			c.icons[id] = icon
		}
		s.mu.Unlock()
		if !stale {
			c.version.Set(c.version.GetUntracked() + 1)
		}
	})
}
