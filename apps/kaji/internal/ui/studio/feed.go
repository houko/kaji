package studio

import (
	"fmt"
	"github.com/yldm-ai/kaji/packages/protocol"
	"image"
	"image/color"
	"image/draw"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	xdraw "golang.org/x/image/draw"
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

// Workload contains only public counts. Each task belongs to exactly one department.
type Workload struct {
	Tasks, Integrated, Running, Blocked int
}

func (f Floor) productionTotals() (ScreenReport, string) {
	var totals ScreenReport
	if f.Crews != nil {
		for _, c := range f.Crews {
			totals.Tasks += c.Workload.Tasks
			totals.Integrated += c.Workload.Integrated
			totals.Running += c.Workload.Running
			totals.Blocked += c.Workload.Blocked
		}
	}
	return totals, f.Progress()
}

// ActiveFloors is the number of floors the company uses, 1 to protocol.StudioFloors.
func (f Floor) ActiveFloors() int {
	if f.Floors < 1 || f.Floors > protocol.StudioFloors {
		return protocol.StudioFloors
	}
	return f.Floors
}

// ActiveHires is the number of specialist desks per desk room, 1 to protocol.MaxStudioHires.
func (f Floor) ActiveHires() int { return activeHires(f.Hires) }

// StageLevel is the floor that hosts a cycle stage in this company: protocol.StudioProfile.StageLevel for the floors in use.
func (f Floor) StageLevel(stage int) int {
	return protocol.StudioProfile{Floors: f.ActiveFloors()}.StageLevel(stage)
}

func (f Floor) approvals() []bool {
	if f.Company {
		return f.Stages[:]
	}
	return f.Accepted[:]
}
func (f Floor) Progress() string {
	approved := 0
	for _, ok := range f.approvals() {
		if ok {
			approved++
		}
	}
	return fmt.Sprintf("%d / %d", approved, len(f.approvals()))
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
			case "studio-engineering", "studio-security", "studio-ops", "studio-data", "studio-build", "studio-wall0", "studio-support", "studio-product", "studio-launch", "studio-meeting", "studio-milestones", "studio-review":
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
			key := room
			if tex.Name == "studio-milestones" {
				key = "@production"
			}
			if tex.Name == "studio-review" {
				key = "@" + room
			}
			if s.feeds[key] == nil {
				s.feeds[key] = &roomFeed{}
			}
			s.feeds[key].templates = append(s.feeds[key].templates, &panel)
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
		if p.Material.BaseColorTexture.Name == "studio-review" {
			p.Material.BaseColorTexture = progressTexture(report, phase, "")
		} else if p.Material.BaseColorTexture.Name == "studio-milestones" {
			p.Material.BaseColorTexture = progressTexture(report, "YLDM   /   PRODUCTION", phase)
		} else if report != (ScreenReport{}) {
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

type reportSyncKey struct {
	crews       *[12]Crew
	room        string
	firstPerson bool
	kind        string
	level       int
	hires       int
	floors      int
	company     bool
	accepted    [4]bool
	stages      [len(protocol.StudioCycle)]bool
}

func (f Floor) reportSyncKey() reportSyncKey {
	return reportSyncKey{
		crews:       f.Crews,
		room:        f.Room,
		firstPerson: f.FirstPerson,
		kind:        f.Kind,
		level:       f.Level,
		hires:       f.Hires,
		floors:      f.Floors,
		company:     f.Company,
		accepted:    f.Accepted,
		stages:      f.Stages,
	}
}

func (w *world) syncReports(f Floor) error {
	s := w.officeNodes()
	key := f.reportSyncKey()
	unchanged := s.reportKeyValid && s.lastReportKey == key
	for room, feed := range s.feeds {
		isSpecial := strings.HasPrefix(room, "@")
		if !unchanged || feed.live == nil {
			report, phase := f.reportFor(room)
			if room == "@production" {
				report, phase = f.productionTotals()
			} else if isSpecial {
				id := room[1:]
				c, _ := f.crewFor(id)
				area := strings.ToUpper(id)
				if name := protocol.StudioDiscipline(f.Kind, id, f.Level); name != "" {
					area = strings.ToUpper(name)
				}
				phase = area + "  /  " + displayPhases[displayRow("", c, 0)]
				report = ScreenReport{Tasks: c.Workload.Tasks, Integrated: c.Workload.Integrated, Running: c.Workload.Running, Blocked: c.Workload.Blocked}
			}
			if feed.live == nil || feed.last != report || feed.phase != phase {
				next := feed.render(report, phase)
				h, err := w.renderer.Add(next)
				if err != nil {
					return fmt.Errorf("screen %s: %w", room, err)
				}
				w.renderer.Remove(feed.handle)
				feed.live, feed.handle, feed.last, feed.phase = next, h, report, phase
			}
		}
		if !isSpecial && feed.last == (ScreenReport{}) {
			for i, d := range feed.live.Drawables {
				d.Parts[0].Material.UVTransform = feed.templates[i].Parts[0].Material.UVTransform
			}
		} else {
			for _, d := range feed.live.Drawables {
				m := &d.Parts[0].Material
				m.UVTransform.Scale = [2]float32{1, 1}
				m.UVTransform.Offset = [2]float32{}
			}
		}
	}
	s.lastReportKey = key
	s.reportKeyValid = true
	return nil
}

func progressTexture(r ScreenReport, heading, approved string) *scenemodel.Texture {
	img := image.NewRGBA(image.Rect(0, 0, 768, 432))
	navy := color.RGBA{14, 26, 45, 255}
	muted := color.RGBA{155, 185, 210, 255}
	white := color.RGBA{238, 246, 255, 255}
	green := color.RGBA{92, 226, 189, 255}
	gold := color.RGBA{255, 190, 100, 255}
	fill := func(x, y, w, h int, c color.RGBA) {
		draw.Draw(img, image.Rect(x, y, x+w, y+h), image.NewUniform(c), image.Point{}, draw.Src)
	}
	label := func(x, y, size int, c color.RGBA, text string) {
		line := image.NewRGBA(image.Rect(0, 0, 7*len(text), 14))
		pen := font.Drawer{Dst: line, Src: image.NewUniform(c), Face: basicfont.Face7x13, Dot: fixed.P(0, 11)}
		pen.DrawString(text)
		xdraw.NearestNeighbor.Scale(img, image.Rect(x, y, x+line.Bounds().Dx()*size, y+14*size), line, line.Bounds(), draw.Over, nil)
	}
	fill(0, 0, 768, 432, navy)
	label(36, 25, 3, green, heading)
	if approved != "" {
		label(36, 96, 2, muted, "MILESTONES")
		label(36, 130, 7, white, approved)
		label(386, 96, 2, muted, "INTEGRATED TASKS")
		label(386, 142, 4, white, fmt.Sprintf("%d / %d", r.Integrated, r.Tasks))
	} else {
		label(36, 96, 2, muted, "INTEGRATED TASKS")
		if r.Tasks == 0 {
			label(36, 148, 4, white, "NO TASKS ASSIGNED")
		} else {
			label(36, 132, 6, white, fmt.Sprintf("%d / %d", r.Integrated, r.Tasks))
		}
	}
	fill(36, 249, 696, 12, color.RGBA{53, 77, 103, 255})
	if r.Tasks > 0 {
		fill(36, 249, 696*r.Integrated/r.Tasks, 12, green)
	}
	label(36, 306, 2, muted, "RUNNING")
	label(36, 337, 4, green, fmt.Sprint(r.Running))
	label(386, 306, 2, muted, "BLOCKED")
	if r.Blocked == 0 {
		gold = white
	}
	label(386, 337, 4, gold, fmt.Sprint(r.Blocked))
	return &scenemodel.Texture{Name: "studio-production", Image: img, Mipmaps: true}
}

func reportTexture(r ScreenReport, phase string, terminal bool) *scenemodel.Texture {
	const width, height = 384, 216
	sheet := image.NewRGBA(image.Rect(0, 0, width, height))

	bar := func(x, y, w, h int, col color.RGBA) {
		draw.Draw(sheet, image.Rect(x, y, x+w, y+h), image.NewUniform(col), image.Point{}, draw.Src)
	}
	text := func(y int, col color.RGBA, line string) {
		pen := font.Drawer{Dst: sheet, Src: image.NewUniform(col), Face: basicfont.Face7x13, Dot: fixed.P(15, y)}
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

	return &scenemodel.Texture{Name: "studio-job", Image: sheet, Mipmaps: true}
}
