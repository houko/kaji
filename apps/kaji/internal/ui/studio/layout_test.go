package studio

import "testing"

func TestLayoutContract(t *testing.T) {
	if layout.Version != 1 || len(layout.Rooms) != len(officeRooms) {
		t.Fatalf("layout version %d with %d rooms", layout.Version, len(layout.Rooms))
	}
	for _, id := range officeRooms {
		r, ok := layoutRoom(id)
		if !ok {
			t.Fatalf("%s: missing from the layout", id)
		}
		for i, s := range r.Seats {
			if s.Kind == "" {
				t.Errorf("%s: seat %d is empty", id, i)
			}
		}
		if (r.Kind == "desk" || r.Kind == "meeting") != (r.Present != nil && r.Call != nil) {
			t.Errorf("%s: present and call belong to rooms that take assignments", id)
		}
		if r.Closed != (id == "meeting" || id == "security") {
			t.Errorf("%s: closed is %v; only the meeting room and security close their walls", id, r.Closed)
		}
		// A closed room has its back, side and two front walls; an open zone only its back edge, and reception's solid wall alone hides what stands behind it.
		walls := 0
		for _, o := range r.Obstacles {
			side := r.Half[0] - .1
			if o.Min[0] <= -side && o.Max[0] >= -side || o.Max[0] >= side && o.Min[0] <= side || o.Min[1] <= -2.4 {
				walls++
			}
		}
		if r.Closed && walls < 5 || !r.Closed && walls < 1 {
			t.Errorf("%s: %d walls", id, walls)
		}
		if solid := r.Closed || id == "lobby"; solid != (len(r.Occluders) == 1) {
			t.Errorf("%s: %d occluders", id, len(r.Occluders))
		}
		door, ok := layout.Graph.Doors[id]
		if !ok || layout.Graph.node(door).Sub(r.at(r.Doorway)).Len() > 1e-4 {
			t.Errorf("%s: corridor door node does not match its doorway", id)
		}
	}
	for _, e := range layout.Graph.Edges {
		if e[0] < 0 || e[1] < 0 || e[0] >= len(layout.Graph.Nodes) || e[1] >= len(layout.Graph.Nodes) {
			t.Fatalf("edge %v out of range", e)
		}
	}
	if r, _ := layoutRoom("product"); r.at3(r.Sign).Sub(vec{X: -5.9, Y: .75, Z: -4.44}).Len() > 1e-4 {
		t.Fatalf("product sign at %v", r.at3(r.Sign))
	}
}

// TestCorridorsClear walks every corridor edge at the player's radius: the corridor props and the rooms' furniture leave each one open.
func TestCorridorsClear(t *testing.T) {
	if len(layout.Props) == 0 {
		t.Fatal("no corridor props")
	}
	for _, e := range layout.Graph.Edges {
		a, b := layout.Graph.node(e[0]), layout.Graph.node(e[1])
		for _, o := range officeObstacles {
			grown := rect{Min: [2]float32{o.Min[0] - playerRadius, o.Min[1] - playerRadius}, Max: [2]float32{o.Max[0] + playerRadius, o.Max[1] + playerRadius}}
			if crossesRect([2]float32{a.X, a.Z}, [2]float32{b.X, b.Z}, grown, 0) {
				t.Errorf("edge %v (%v to %v) passes within the player's radius of %v", e, a, b, o)
			}
		}
	}
}
