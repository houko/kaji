package protocol

// A canvas is a picture the workers of a swarm share, each with a pointer of its own. The daemon of the session that started the swarm moves the pointers and streams what changes to the clients that watch.

const (
	MsgCanvasWatchReq    = "canvas.watch.request"
	MsgCanvasWatchResp   = "canvas.watch.response"
	MsgCanvasUnwatchReq  = "canvas.unwatch.request"
	MsgCanvasUnwatchResp = "canvas.unwatch.response"
	// MsgCanvasFrameEvent carries a CanvasFrameEvent to the clients that watch the canvas.
	MsgCanvasFrameEvent = "canvas.frame"
)

// LabelCanvas names the session whose canvas a session works on: itself for the lead, the lead for a worker of its swarm.
const LabelCanvas = "kaji.canvas"

// LabelPainter marks a swarm worker that only paints. Other workers have a pointer on the canvas as well, but change code.
const LabelPainter = "kaji.painter"

// CanvasRequest names a canvas by the session it belongs to.
type CanvasRequest struct {
	SessionID string `json:"sessionId"`
}

// CanvasFrameEvent is one frame of a session's canvas.
type CanvasFrameEvent struct {
	SessionID string      `json:"sessionId"`
	Frame     CanvasFrame `json:"frame"`
}

// Pointer states in CanvasFrame.Cursors.
const (
	CanvasPointerIdle = iota
	CanvasPointerMoving
	CanvasPointerDrawing
)

// CanvasPoint is x and y in pixels of the canvas.
type CanvasPoint [2]float64

// CanvasStroke is a line of one color drawn with a round pen. Layers are painted bottom up whatever the order of drawing, so a background painter that is slow never covers the work of a faster one.
type CanvasStroke struct {
	Color  string        `json:"color" jsonschema:"#rrggbb"`
	Width  float64       `json:"width" jsonschema:"Width of the round pen in pixels, up to 200"`
	Layer  int           `json:"layer,omitempty" jsonschema:"0 (background) to 9 (front); higher layers cover lower ones whoever paints first"`
	Points []CanvasPoint `json:"points" jsonschema:"The line as [x, y] pairs in pixels from the top left; one point makes a dot. Fill an area with a zigzag of a wide pen"`
}

// CanvasWorker is a painter as viewers see it.
type CanvasWorker struct {
	ID int `json:"id"`
	// SessionID is the painting session.
	SessionID string `json:"sessionId,omitempty"`
	Name      string `json:"name"`
	Color     string `json:"color"`
	Gone      bool   `json:"gone,omitempty"`
}

// CanvasLine starts a line in a frame; its points follow in Ink of this frame and later ones.
type CanvasLine struct {
	ID     int     `json:"id"`
	Worker int     `json:"worker"`
	Color  string  `json:"color"`
	Width  float64 `json:"width"`
	Layer  int     `json:"layer"`
}

// CanvasInk adds points to a line, as x, y pairs.
type CanvasInk struct {
	Line   int       `json:"line"`
	Points []float64 `json:"points"`
}

// CanvasFrame is what changed on a canvas in one tick. A frame with a Width holds the whole picture and replaces what the viewer had; the first one is always such a frame.
type CanvasFrame struct {
	T       int64          `json:"t"` // milliseconds on the canvas's clock, which stands still while nobody paints
	Width   int            `json:"width,omitempty"`
	Height  int            `json:"height,omitempty"`
	Workers []CanvasWorker `json:"workers,omitempty"`
	Lines   []CanvasLine   `json:"lines,omitempty"`
	Ink     []CanvasInk    `json:"ink,omitempty"`
	// Cursors holds id, x, y and state of every pointer that moved or changed state.
	Cursors [][4]float64 `json:"cursors,omitempty"`
}

// Empty reports whether nothing changed.
func (f CanvasFrame) Empty() bool {
	return f.Width == 0 && len(f.Workers)+len(f.Lines)+len(f.Ink)+len(f.Cursors) == 0
}
