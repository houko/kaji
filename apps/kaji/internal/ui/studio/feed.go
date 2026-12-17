package studio

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"strings"

	"github.com/nsgo-dev/game/pkg/scenemodel"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// ScreenReport is a comparable snapshot of one scoped assignment, never a terminal subscription.
type ScreenReport struct {
	Source                                      string
	Number, Tasks, Integrated, Running, Blocked int
	Revision, Check                             string
	Files, Added, Removed                       int
	Output                                      [4]string
}

func TerminalExcerpt(output string) [4]string {
	var lines [4]string
	if len(output) > 2048 {
		output = output[len(output)-2048:]
	}
	for line := range strings.SplitSeq(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		copy(lines[:], lines[1:])
		lines[3] = strings.Map(func(r rune) rune {
			if r < 32 {
				return ' '
			}
			return r
		}, line[:min(50, len(line))])
	}
	return lines
}

type roomFeed struct {
	templates []*scenemodel.Drawable
	live      *scenemodel.Built
	handle    scenemodel.Handle
	last      ScreenReport
	phase     string
}

// Split only the surfaces with job data. The original nodes retain transforms, visibility and picking; swapping a report never rebuilds the office.
func (s *officeScene) separateDisplays(scene *scenemodel.Built) []*scenemodel.Drawable {
	base := make([]*scenemodel.Drawable, 0, len(scene.Drawables))
	s.feeds = map[string]*roomFeed{}
	for _, d := range scene.Drawables {
		room, ok := officeRoom(d.Object)
		if !ok {
			base = append(base, d)
			continue
		}
		start := 0
		for i := range d.Parts {
			tex := d.Parts[i].Material.BaseColorTexture
			if tex == nil {
				continue
			}
			switch tex.Name {
			case "studio-engineering", "studio-security", "studio-ops", "studio-data", "studio-build", "studio-wall0":
			default:
				continue
			}
			if i > start {
				prefix := *d
				prefix.Parts = d.Parts[start:i]
				base = append(base, &prefix)
			}
			panel := *d
			panel.Parts = d.Parts[i : i+1]
			if s.feeds[room] == nil {
				s.feeds[room] = &roomFeed{}
			}
			s.feeds[room].templates = append(s.feeds[room].templates, &panel)
			start = i + 1
		}
		if start == 0 {
			base = append(base, d)
		} else if start < len(d.Parts) {
			suffix := *d
			suffix.Parts = d.Parts[start:]
			base = append(base, &suffix)
		}
	}
	return base
}

func (feed *roomFeed) render(report ScreenReport, phase string) *scenemodel.Built {
	scene := &scenemodel.Built{}
	var summary, terminal *scenemodel.Texture
	for i, d := range feed.templates {
		copyPanel := *d
		p := d.Parts[0]
		if report != (ScreenReport{}) {
			tex := &summary
			switch p.Material.BaseColorTexture.Name {
			case "studio-engineering", "studio-security", "studio-ops", "studio-data":
				if report.Output != [4]string{} && (p.Material.BaseColorTexture.Name != "studio-data" || d.Object == "room_data") {
					tex = &terminal
				}
			}
			if *tex == nil {
				*tex = reportTexture(report, phase, tex == &terminal)
			}
			p.Material.BaseColorTexture = *tex
		}
		copyPanel.Parts = []scenemodel.Part{{Mesh: p.Mesh, VertexColors: p.VertexColors, Material: p.Material, MeshID: uint32(i), MaterialID: uint32(i)}}
		scene.Drawables = append(scene.Drawables, &copyPanel)
	}
	scene.Meshes = len(scene.Drawables)
	scene.Materials = scene.Meshes
	return scene
}

func (f Floor) reportFor(room string) (ScreenReport, string) {
	source := room
	if room == "lobby" {
		source = "ops"
	}
	c, _ := f.crewFor(source)
	report := c.Report
	if room != f.Room || !f.FirstPerson || room == "lobby" {
		report.Output = [4]string{}
		report.Source = ""
	}
	phase := displayPhases[displayRow("", c, 0)]
	if report == (ScreenReport{}) {
		phase = ""
	}
	return report, phase
}

func (w *world) syncReports(f Floor) error {
	for room, feed := range w.officeNodes().feeds {
		report, phase := f.reportFor(room)
		if feed.live == nil || feed.last != report || feed.phase != phase {
			next := feed.render(report, phase)
			h, err := w.renderer.Add(next)
			if err != nil {
				return fmt.Errorf("screen %s: %w", room, err)
			}
			w.renderer.Remove(feed.handle)
			feed.live, feed.handle, feed.last, feed.phase = next, h, report, phase
		}
		for i, d := range feed.live.Drawables {
			m := &d.Parts[0].Material
			if report == (ScreenReport{}) {
				m.UVTransform = feed.templates[i].Parts[0].Material.UVTransform
			} else {
				m.UVTransform.Scale = [2]float32{.5, .5}
				tick := int(w.elapsed * 2)
				if room != f.Room {
					tick = int(w.elapsed)
				}
				m.UVTransform.Offset = [2]float32{float32(tick%2) / 2, float32(tick/2%2) / 2}
			}
		}
	}
	return nil
}

func reportTexture(r ScreenReport, phase string, terminal bool) *scenemodel.Texture {
	const width, height = 384, 216
	sheet := image.NewRGBA(image.Rect(0, 0, width*2, height*2))
	for frame := range 4 {
		ox, oy := frame%2*width, frame/2*height
		bar := func(x, y, w, h int, col color.RGBA) {
			draw.Draw(sheet, image.Rect(ox+x, oy+y, ox+x+w, oy+y+h), image.NewUniform(col), image.Point{}, draw.Src)
		}
		text := func(y int, col color.RGBA, line string) {
			pen := font.Drawer{Dst: sheet, Src: image.NewUniform(col), Face: basicfont.Face7x13, Dot: fixed.P(ox+15, oy+y)}
			pen.DrawString(line[:min(len(line), 50)])
		}
		white := color.RGBA{230, 237, 255, 255}
		aqua := color.RGBA{106, 231, 210, 255}
		orange := color.RGBA{255, 171, 110, 255}
		bar(0, 0, width, height, color.RGBA{14, 23, 41, 255})
		bar(0, 0, width, 36, color.RGBA{31, 52, 77, 255})
		text(23, aqua, fmt.Sprintf("YLDM    /    JOB %d     %s", r.Number, phase))
		if terminal {
			text(59, orange, r.Source)
			for i, line := range r.Output {
				text(85+i*26, white, line)
			}
		} else {
			text(60, white, fmt.Sprintf("TASKS     %d / %d INTEGRATED", r.Integrated, r.Tasks))
			bar(16, 73, 350, 6, color.RGBA{58, 75, 96, 255})
			if r.Tasks > 0 {
				bar(16, 73, 350*r.Integrated/r.Tasks, 6, aqua)
			}
			text(103, aqua, fmt.Sprintf("RUNNING   %d          BLOCKED   %d", r.Running, r.Blocked))
			if r.Revision != "" {
				text(134, white, fmt.Sprintf("%s   %d FILES    +%d  -%d", r.Revision, r.Files, r.Added, r.Removed))
			}
			if r.Check != "" {
				text(171, orange, "CHECK   /   "+r.Check)
			} else {
				text(171, white, "CHECK   /   NO RESULT")
			}
		}
		bar(frame*96, 209, 96, 4, aqua)
	}
	return &scenemodel.Texture{Name: "studio-job", Image: sheet, Mipmaps: true}
}
