//go:build !js

package bots

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestStudioQualityEvidence(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	frame := func(name string, value uint8) {
		t.Helper()
		pixels := image.NewGray(image.Rect(0, 0, 320, 240))
		pixels.Pix[0] = value
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, pixels); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	frame("ready.png", 0)
	frame("repeat.png", 0)
	frame("live.png", 1)
	write("bad.png", "garbage")
	if err := os.Symlink("live.png", filepath.Join(dir, "link.png")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"missing.png", "../live.png", "link.png", "repeat.png", "bad.png"} {
		write("report.json", `{"playtest":"scored","frames":["ready.png","`+name+`"]}`)
		if _, err := readPlaytest(dir, &protocol.StudioQualityRound{}); err == nil {
			t.Fatalf("accepted %s", name)
		}
	}
	for _, report := range []string{"", `{"frames":["ready.png","live.png"]}`, `{"playtest":"ok","frames":["ready.png"]}`} {
		write("report.json", report)
		if _, err := readPlaytest(dir, &protocol.StudioQualityRound{}); err == nil {
			t.Fatalf("accepted %q", report)
		}
	}
}

func TestStudioQualityGate(t *testing.T) {
	exit := 0
	m := &protocol.StudioMission{Phase: "review", QualityCheck: "play", Stage: protocol.StudioReleaseStage, Evidence: &protocol.StudioEvidence{Tree: "build", ExitCode: &exit, ReleaseTest: &protocol.StudioReleaseTest{SHA256: strings.Repeat("a", 64), Playtest: "scored", Frames: []string{"start.png", "end.png"}}}}
	it := protocol.BotItem{Status: protocol.BotItemNeedsYou, Studio: m}
	reject := func() {
		t.Helper()
		if m.QualityApproved() || new(Service).validateDelivery(it) == nil {
			t.Fatal("owner could bypass the panel")
		}
	}
	reject()
	m.QualityRounds = []protocol.StudioQualityRound{{Tree: "build", Playtest: "steering", Frames: []string{"a.png", "b.png"}}}
	q := &m.QualityRounds[0]
	for _, role := range protocol.StudioQualityRoles {
		reject()
		q.Verdicts = append(q.Verdicts, protocol.StudioCritique{Role: role, Score: 8, Observation: "score is legible", Action: "approve"})
	}
	if !m.QualityApproved() {
		t.Fatal("valid panel rejected")
	}
	receipt := m.Evidence.ReleaseTest
	m.Evidence.ReleaseTest = nil
	reject()
	m.Evidence.ReleaseTest = receipt
	m.Evidence.Tree = "changed"
	reject()
	m.Evidence.Tree = "build"
	q.Verdicts[0].Score = 7
	reject()
	q.Verdicts[0].Score = 10
	q.Verdicts[1].Action = "revise"
	reject()
	q.Verdicts[1].Action = "approve"
	m.QualityRounds = append(m.QualityRounds, protocol.StudioQualityRound{Tree: "build", Failure: "no evidence"})
	reject()
}

func TestStudioQualityInvalidVerdict(t *testing.T) {
	for _, raw := range []string{`{}`, `{"action":"approve","score":7,"observation":"fine"}`, `{"action":"approve","score":11,"observation":"fine"}`, `{"action":"approve","score":10}`, `{"action":"revise","score":3,"observation":"clipping"}`, `{"action":"escalate","observation":"no image"}`} {
		if _, err := parseCritique("art director", raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}
