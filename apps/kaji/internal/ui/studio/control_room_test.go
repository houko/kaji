package studio

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func checkFiniteStance(t *testing.T, label string, st stance) {
	t.Helper()
	vals := []float32{st.pos.X, st.pos.Y, st.pos.Z, st.yaw, st.tuck}
	for _, j := range st.joints {
		vals = append(vals, j[0], j[1], j[2])
	}
	for i, v := range vals {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("%s produced non-finite value at index %d: %v", label, i, v)
		}
	}
}

func stanceDiff(a, b stance) float32 {
	total := absf(a.pos.Y - b.pos.Y)
	for j := range jointCount {
		for axis := range 3 {
			total += absf(a.joints[j][axis] - b.joints[j][axis])
		}
	}
	return total
}

func TestControlRoomCameraOverviewAndFocus(t *testing.T) {
	w := officeWorld("lobby")
	w.built = buildStudio(t)
	w.orbit = .42
	w.planner().zoom = 19.5
	w.planner().pitch = .91

	base := Floor{Office: true, Room: "lobby"}
	w.step(.016, base, func(int) {})

	// Enter Control Room: smoothly pulls back to elevated tactical overview with ceiling hidden.
	ctrl := Floor{Office: true, Room: "lobby", ControlRoom: true, FocusSeat: -1}
	for range 90 {
		w.step(1.0/60, ctrl, func(int) {})
	}
	w.pose(ctrl)
	w.sceneMode(ctrl)
	cam := w.camera(1.6)
	if cam.Pos.Y <= ceilingY {
		t.Fatalf("Control Room overview camera should stay above ceiling, got Y=%.2f", cam.Pos.Y)
	}
	if w.built.Objects["office_ceiling"].Visible {
		t.Fatal("ceiling must be hidden in Control Room mode")
	}
	if w.planner().dist < 40 {
		t.Fatalf("expected elevated overview distance >= 40, got %.2f", w.planner().dist)
	}

	// Orbit and zoom gestures remain active inside Control Room.
	orbitBefore := w.orbit
	w.drag(core.PanEvent{Phase: core.GestureBegan, Translation: core.Point{}})
	w.drag(core.PanEvent{Phase: core.GestureChanged, Translation: core.Point{X: 80, Y: 20}})
	if w.orbit == orbitBefore {
		t.Fatal("Control Room should allow dragging to orbit")
	}
	zoomBefore := w.planner().zoom
	w.scroll(wheelNotch * 2)
	if w.planner().zoom == zoomBefore {
		t.Fatal("Control Room should allow scroll zoom")
	}

	// Focus a specific room and seat: camera smoothly frames that target.
	eng, ok := layoutRoom("engineering")
	if !ok {
		t.Fatal("missing engineering room")
	}
	ctrl.FocusRoom = "engineering"
	ctrl.FocusSeat = 1
	for range 90 {
		w.step(1.0/60, ctrl, func(int) {})
	}
	wantSeat := eng.at(eng.Seats[1].Pos)
	dx := absf(w.planner().focus.X - wantSeat.X)
	dz := absf(w.planner().focus.Z - wantSeat.Z)
	if dx > .35 || dz > .35 {
		t.Fatalf("expected camera focus near engineering seat 1 (%v), got %v", wantSeat, w.planner().focus)
	}
	if w.planner().dist > 25 {
		t.Fatalf("expected focused seat distance <= 25, got %.2f", w.planner().dist)
	}

	// Clearing focus returns smoothly to full-floor overview.
	ctrl.FocusRoom = ""
	ctrl.FocusSeat = -1
	for range 90 {
		w.step(1.0/60, ctrl, func(int) {})
	}
	if w.planner().dist < 40 {
		t.Fatalf("clearing focus should return to overview distance >= 40, got %.2f", w.planner().dist)
	}

	// Exiting Control Room restores previous zoom, pitch, and orbit.
	w.step(.016, base, func(int) {})
	if absf(w.planner().zoom-19.5) > .01 || absf(w.planner().pitch-.91) > .01 || absf(w.orbit-.42) > .01 {
		t.Fatalf("exiting Control Room did not restore prior camera: zoom=%.2f pitch=%.2f orbit=%.2f", w.planner().zoom, w.planner().pitch, w.orbit)
	}
}

func TestControlRoomNewSkeletalAnimations(t *testing.T) {
	eng, ok := layoutRoom("engineering")
	if !ok {
		t.Fatal("missing engineering room")
	}
	far := vec{X: 99, Z: 99}

	for _, model := range staffModels {
		idle := seated(model, 0.5, 1)
		checkFiniteStance(t, model+"/idle", idle)

		think0 := crewStance(eng, &Crew{Room: "engineering", Names: [4]string{"Lead", "Ada"}, SeatStatuses: [4]string{"", SeatThinking}}, 1, model, nil, nil, nil, 0.2, far)
		think1 := crewStance(eng, &Crew{Room: "engineering", Names: [4]string{"Lead", "Ada"}, SeatStatuses: [4]string{"", SeatThinking}}, 1, model, nil, nil, nil, 1.3, far)
		checkFiniteStance(t, model+"/thinking0", think0)
		checkFiniteStance(t, model+"/thinking1", think1)
		if stanceDiff(think0, idle) < 1.0 {
			t.Fatalf("%s: thinkingPose too close to idle", model)
		}
		if stanceDiff(think0, think1) < .05 {
			t.Fatalf("%s: thinkingPose did not animate over time", model)
		}

		alert0 := crewStance(eng, &Crew{Room: "engineering", Names: [4]string{"Lead", "Ada"}, SeatStatuses: [4]string{"", SeatError}}, 1, model, nil, nil, nil, 0.1, far)
		alert1 := crewStance(eng, &Crew{Room: "engineering", Names: [4]string{"Lead", "Ada"}, SeatStatuses: [4]string{"", SeatError}}, 1, model, nil, nil, nil, 0.35, far)
		checkFiniteStance(t, model+"/alert0", alert0)
		checkFiniteStance(t, model+"/alert1", alert1)
		// Both arms raised well overhead (negative pitch < -1.8 rad).
		if alert0.joints[jArmL][0] > -1.8 || alert0.joints[jArmR][0] > -1.8 {
			t.Fatalf("%s: alertPose must raise both arms overhead, got L=%.2f R=%.2f", model, alert0.joints[jArmL][0], alert0.joints[jArmR][0])
		}
		if stanceDiff(alert0, alert1) < .2 {
			t.Fatalf("%s: alertPose did not animate over time", model)
		}

		celeb0 := crewStance(eng, &Crew{Room: "engineering", Names: [4]string{"Lead", "Ada"}, SeatStatuses: [4]string{"", SeatCelebrating}}, 1, model, nil, nil, nil, 0.1, far)
		celeb1 := crewStance(eng, &Crew{Room: "engineering", Names: [4]string{"Lead", "Ada"}, SeatStatuses: [4]string{"", SeatCelebrating}}, 1, model, nil, nil, nil, 0.45, far)
		checkFiniteStance(t, model+"/celeb0", celeb0)
		checkFiniteStance(t, model+"/celeb1", celeb1)
		if celeb0.joints[jArmL][0] > -1.8 || celeb0.joints[jArmR][0] > -1.8 {
			t.Fatalf("%s: celebratingPose must raise arms cheerfully, got L=%.2f R=%.2f", model, celeb0.joints[jArmL][0], celeb0.joints[jArmR][0])
		}
		if stanceDiff(celeb0, celeb1) < .15 {
			t.Fatalf("%s: celebratingPose did not animate over time", model)
		}

		// All three new animations must be clearly distinct from each other and from typing.
		typeSt := crewStance(eng, &Crew{Room: "engineering", Names: [4]string{"Lead", "Ada"}, SeatStatuses: [4]string{"", SeatWorking}}, 1, model, nil, nil, nil, 0.2, far)
		if stanceDiff(think0, alert0) < 2.0 || stanceDiff(think0, celeb0) < 2.0 || stanceDiff(think0, typeSt) < .5 {
			t.Fatalf("%s: new animations are not sufficiently distinct", model)
		}
		if stanceDiff(alert0, celeb0) < .4 {
			t.Fatalf("%s: alert and celebrating animations should be distinct", model)
		}
	}
}

func TestControlRoomCommandBeamsAndStrips(t *testing.T) {
	// Verify Floor remains comparable with CommandBeams set.
	beams := NewCommandBeams(CommandBeam{ID: 1, FromRoom: "@ceo", ToRoom: "engineering", ToSeat: 0, Kind: "dispatch", Duration: 2.0})
	f1 := Floor{Office: true, Room: "lobby", ControlRoom: true, CommandBeams: beams}
	f2 := f1
	if f1 != f2 {
		t.Fatal("identical Floors with CommandBeams must compare equal")
	}

	w := officeWorld("lobby")
	w.step(.1, f1, func(int) {})
	if len(w.beams) != 1 {
		t.Fatalf("expected 1 active beam, got %d", len(w.beams))
	}
	// Repeating the same beam ID does not duplicate it.
	w.step(.5, f1, func(int) {})
	if len(w.beams) != 1 {
		t.Fatalf("expected deduplicated 1 active beam, got %d", len(w.beams))
	}
	// After duration expires (> 2.0s), beam is pruned automatically.
	for range 20 {
		w.step(.12, f1, func(int) {})
	}
	if len(w.beams) != 0 {
		t.Fatalf("expected expired beam to be pruned, got %d", len(w.beams))
	}

	// Verify per-seat desk strip color mapping for working, thinking, attention, error, celebrating, and idle.
	_, scene := officeSceneFixture(t)
	sw := world{built: scene, office: true}
	s := sw.officeNodes()
	crews := []Crew{{
		Room:         "engineering",
		Names:        [4]string{"Lead", "Thinker", "Alerted", "ErrorSeat"},
		SeatStatuses: [4]string{SeatWorking, SeatThinking, SeatAttention, SeatError},
	}}
	// Evaluate at peak pulse for each status.
	s.pulseStrips(crews, .25/typingGlance)
	seats := s.strips["engineering"]
	if seats == nil {
		t.Fatal("missing engineering strips")
	}
	// Working seat should be strongly green (mint).
	if c := seats[0][0].m.BaseColor; c.Y <= c.X || c.Y <= c.Z {
		t.Errorf("working seat strip expected mint green, got %+v", c)
	}
	// Error seat at its own peak should be strongly red (coral).
	s.pulseStrips(crews, .25/(typingGlance*2.5))
	if c := seats[3][0].m.BaseColor; c.X <= c.Y || c.X <= c.Z {
		t.Errorf("error seat strip expected coral red, got %+v", c)
	}
	// Attention seat at its peak should be amber (high R and medium G > B).
	s.pulseStrips(crews, .25/(typingGlance*1.4))
	if c := seats[2][0].m.BaseColor; c.X <= c.Z || c.Y <= c.Z {
		t.Errorf("attention seat strip expected amber, got %+v", c)
	}
	// Idle seat restores original lit color.
	crews[0].SeatStatuses = [4]string{SeatIdle, SeatIdle, SeatIdle, SeatIdle}
	s.pulseStrips(crews, 0)
	for n := range 4 {
		if p := seats[n][0]; p.m.BaseColor != p.lit || p.m.Emissive != p.emissive {
			t.Errorf("idle seat %d did not restore lit strip color", n)
		}
	}
	// SeatStatusColor returns distinct non-zero colors for live statuses.
	if SeatStatusColor(SeatWorking) == SeatStatusColor(SeatError) || SeatStatusColor(SeatThinking) == SeatStatusColor(SeatAttention) {
		t.Fatal("SeatStatusColor returned duplicate colors for distinct statuses")
	}
}

func TestControlRoomTapSelectsWithoutWalkingCEO(t *testing.T) {
	var arrivedRoom string
	var inspected int = -999
	w := officeWorld("lobby")
	w.arrive = func(room string) { arrivedRoom = room }
	w.inspect = func(i int) { inspected = i }
	startPos := w.player

	w.signs = []signHit{{room: "engineering", seat: 2, x0: 100, y0: 100, x1: 200, y1: 130}}
	f := Floor{Office: true, Room: "lobby", ControlRoom: true}
	w.tap(150, 115, 1280, 800, f)

	if arrivedRoom != "engineering" || inspected != 2 {
		t.Fatalf("Control Room tag tap expected (engineering, 2), got (%q, %d)", arrivedRoom, inspected)
	}
	if w.player != startPos || w.travel {
		t.Fatalf("Control Room tap must not move CEO avatar: start=%v now=%v travel=%v", startPos, w.player, w.travel)
	}
}
