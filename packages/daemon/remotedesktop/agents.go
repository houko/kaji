package remotedesktop

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// AgentShotSide caps the longer side of an agent's screenshot, in pixels; coordinates the agent sends back are in that picture's pixels.
	AgentShotSide = 1280
	// defaultAgentIdle is how long an agent counts as controlling the computer after its last computer_* call.
	defaultAgentIdle = 15 * time.Second
	agentShotQuality = 80
)

// Errors an agent sees from the computer_* tools.
var (
	ErrAgentsDisabled = errors.New("computer use is disabled in Kaji settings on this computer; the user can turn on \"Let agents control this computer\" there")
	ErrAgentBlocked   = errors.New("the user ended this agent's control of the computer; do not try again unless the user asks you to")
)

// Agent is an agent operating the computer through the computer_* tools.
type Agent struct {
	ID string
	// Name is how the host's notice names it: its bot's or its own title.
	Name string
	// Owner is who the user stops with Disconnect: "bot:<id>" for any of a bot's agents, so the bot cannot carry on from another chat; empty for the agent alone.
	Owner string
}

// owner is the key Disconnect blocks a by.
func (a Agent) owner() string {
	if a.Owner != "" {
		return a.Owner
	}
	return a.ID
}

type agentSession struct {
	name      string
	owner     string
	startedAt time.Time
	timer     *time.Timer
}

// AgentShot is a screenshot taken for an agent, scaled so its longer side is at most AgentShotSide.
type AgentShot struct {
	JPEG          []byte
	Width, Height int
	Display       protocol.RemoteDisplay
	// CursorX and CursorY place the pointer in the picture, -1 when it is on another display.
	CursorX, CursorY int
}

// agentShotSize is the picture an agent sees of display d: the display's own size fitted into AgentShotSide, so a click maps back to the same place whatever the capture's pixel density.
func agentShotSize(d protocol.RemoteDisplay) (int, int) {
	return frameSize(d.Width, d.Height, AgentShotSide, AgentShotSide)
}

// agentCheck refuses an agent while computer use is off or after the user ended its control (of it or of its bot).
func (s *Service) agentCheck(a Agent) error {
	if !s.opts.AgentsEnabled() {
		return ErrAgentsDisabled
	}
	if ok, reason := s.opts.Backend.Supported(); !ok {
		return errUnsupported(reason)
	}
	s.mu.Lock()
	blocked := s.blocked[a.owner()]
	s.mu.Unlock()
	if blocked {
		return ErrAgentBlocked
	}
	return nil
}

// touchAgent counts a as controlling the computer for the next AgentIdle, announcing it when it starts.
func (s *Service) touchAgent(a Agent) {
	s.mu.Lock()
	if sess := s.agents[a.ID]; sess != nil {
		sess.timer.Reset(s.opts.AgentIdle)
		sess.name, sess.owner = a.Name, a.owner()
		s.mu.Unlock()
		return
	}
	sess := &agentSession{name: a.Name, owner: a.owner(), startedAt: time.Now()}
	sess.timer = time.AfterFunc(s.opts.AgentIdle, func() { s.endAgent(a.ID, sess) })
	s.agents[a.ID] = sess
	s.mu.Unlock()
	s.notify()
}

// endAgent drops an agent's session once it has been idle for AgentIdle, unless a newer one replaced it.
func (s *Service) endAgent(id string, sess *agentSession) {
	s.mu.Lock()
	if s.agents[id] != sess {
		s.mu.Unlock()
		return
	}
	delete(s.agents, id)
	s.mu.Unlock()
	s.notify()
}

// endAgents drops every agent session, blocking those agents from the computer when block is set.
func (s *Service) endAgents(block bool) bool {
	// Waits for an agent's step in progress, which cannot start again once the owner is blocked.
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	s.mu.Lock()
	ended := len(s.agents) > 0
	for _, sess := range s.agents {
		sess.timer.Stop()
		if block {
			s.blocked[sess.owner] = true
		}
	}
	clear(s.agents)
	s.mu.Unlock()
	return ended
}

// AgentsTurnedOff ends every agent session and forgets which agents the user stopped, so turning computer use back on lets them in again.
func (s *Service) AgentsTurnedOff() {
	ended := s.endAgents(false)
	s.mu.Lock()
	clear(s.blocked)
	s.mu.Unlock()
	if ended {
		s.notify()
	}
}

// AgentDisplays lists the displays an agent can look at.
func (s *Service) AgentDisplays(a Agent) ([]protocol.RemoteDisplay, error) {
	if err := s.agentCheck(a); err != nil {
		return nil, err
	}
	return s.opts.Backend.Displays(), nil
}

// AgentScreenshot captures display displayID (0 for the primary) for an agent.
func (s *Service) AgentScreenshot(a Agent, displayID int) (AgentShot, error) {
	d, err := s.admitShot(a, displayID)
	if err != nil {
		return AgentShot{}, err
	}
	capture, err := s.opts.Backend.Capture(d)
	if err != nil {
		return AgentShot{}, err
	}
	w, h := agentShotSize(d)
	pic := capture
	if capture.Bounds().Dx() != w || capture.Bounds().Dy() != h {
		pic = image.NewRGBA(image.Rect(0, 0, w, h))
		scaleInto(pic, capture)
	}
	buf := jpegBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	err = jpeg.Encode(buf, pic, &jpeg.Options{Quality: agentShotQuality})
	var jpegBytes []byte
	if err == nil {
		jpegBytes = bytes.Clone(buf.Bytes())
	}
	putJPEGBuf(buf)
	if err != nil {
		return AgentShot{}, err
	}
	cx, cy := s.cursorIn(d, w, h)
	return AgentShot{JPEG: jpegBytes, Width: w, Height: h, Display: d, CursorX: cx, CursorY: cy}, nil
}

// admitShot checks a and starts or extends its session for a screenshot of display displayID, as one step against StopAll.
func (s *Service) admitShot(a Agent, displayID int) (protocol.RemoteDisplay, error) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	if err := s.agentCheck(a); err != nil {
		return protocol.RemoteDisplay{}, err
	}
	if screen, _ := s.opts.Backend.Permissions(); screen == protocol.RemoteDesktopPermDenied {
		return protocol.RemoteDisplay{}, ErrNoScreenGrant
	}
	d, ok := pickDisplay(s.opts.Backend.Displays(), displayID)
	if !ok {
		return protocol.RemoteDisplay{}, fmt.Errorf("display %d is not connected; computer_displays lists the displays", displayID)
	}
	s.touchAgent(a)
	return d, nil
}

// AgentInput posts one input for an agent on display displayID (0 for the primary). in.X and in.Y are pixels of that display's AgentScreenshot, not fractions.
func (s *Service) AgentInput(a Agent, displayID int, in protocol.RemoteDesktopInput) error {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	if err := s.agentCheck(a); err != nil {
		return err
	}
	d, ok := pickDisplay(s.opts.Backend.Displays(), displayID)
	if !ok {
		return fmt.Errorf("display %d is not connected; computer_displays lists the displays", displayID)
	}
	if in.Kind != protocol.RemoteInputKey && in.Kind != protocol.RemoteInputText {
		w, h := agentShotSize(d)
		if in.X < 0 || in.Y < 0 || in.X > float64(w-1) || in.Y > float64(h-1) {
			return fmt.Errorf("(%g, %g) is outside the %dx%d screenshot of display %d", in.X, in.Y, w, h, d.ID)
		}
		in.X, in.Y = pixelFraction(in.X, w), pixelFraction(in.Y, h)
	}
	s.touchAgent(a)
	return s.apply(d, in)
}

// pixelFraction turns pixel v of a side of n pixels into the 0..1 fraction apply maps onto the display.
func pixelFraction(v float64, n int) float64 {
	if n <= 1 {
		return 0
	}
	return v / float64(n-1)
}
