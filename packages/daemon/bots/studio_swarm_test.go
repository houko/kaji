//go:build !js

package bots

import (
	"github.com/yldm/kaji/packages/protocol"
	"testing"
)

func TestSwarmTeamRouting(t *testing.T) {
	for n := 2; n <= 64; n++ {
		for groups := 1; groups <= n; groups++ {
			hires := make([]protocol.StudioHire, n)
			for i := range hires {
				hires[i].Group = string(rune('一' + i%groups))
			}
			tasks := teamTasks(hires)
			seen := map[int]bool{}
			for i, task := range tasks {
				j := task.Reviewer - 1
				if j < 0 || j >= n || j == i || seen[j] || task.Lead != i%groups+1 {
					t.Fatalf("n=%d groups=%d index=%d task=%+v", n, groups, i, task)
				}
				if n >= groups*2 && hires[i].Group != hires[j].Group {
					t.Fatal("missed specialist")
				}
				seen[j] = true
			}
		}
	}
}

func TestSwarmDependencies(t *testing.T) {
	for _, ids := range []string{"[2]", "[0]", "[1,1]", "[-1]"} {
		if _, err := studioPlan(`[{"role":"a","task":"a"},{"role":"b","task":"b","dependsOn":`+ids+`}]`, 2); err == nil {
			t.Fatal(ids)
		}
	}
	hires, err := studioPlan(`[{"role":"a","task":"a"},{"role":"b","task":"b","dependsOn":[1]},{"role":"c","task":"c"}]`, 3)
	if err != nil {
		t.Fatal(err)
	}
	tasks := teamTasks(hires)
	if nextReady(tasks, []int{1, 2}) != 1 || nextReady(tasks, []int{1}) != -1 {
		t.Fatal("blocked chain stalled independent work")
	}
	tasks[0].Report = "done"
	if nextReady(tasks, []int{1, 2}) != 0 {
		t.Fatal("missing handoff")
	}
}
