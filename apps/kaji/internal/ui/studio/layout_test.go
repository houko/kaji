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
		if len(r.Occluders) == 0 || len(r.Obstacles) < 5 {
			t.Errorf("%s: walls missing", id)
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
	if r, _ := layoutRoom("product"); r.at3(r.Sign).Sub(vec{X: -12.05, Y: .75, Z: -4.44}).Len() > 1e-4 {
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
