//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/bots"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ReadDeliveryProgress is strictly offline. Count reservations, including attempts made since the last saved snapshot.
func ReadDeliveryProgress(dir string) (DeliveryResult, error) {
	var r DeliveryResult
	data, err := os.ReadFile(filepath.Join(dir, "progress.json"))
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(data, &r); err != nil {
		return r, err
	}
	if r.Output != dir || r.Cycle == "" || r.ProjectID == "" || r.Turns < 0 || r.Unlimited && r.Limit != 0 || !r.Unlimited && (r.Limit < 1 || r.Turns > r.Limit) {
		return r, errors.New("invalid delivery checkpoint or moved project")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return r, err
	}
	n := 0
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "turn-") {
			n++
		}
	}
	if n < r.Turns || !r.Unlimited && n > r.Limit {
		return r, errors.New("delivery reservation count mismatch")
	}
	for i := 1; i <= n; i++ {
		info, err := os.Lstat(filepath.Join(dir, fmt.Sprintf("turn-%02d", i)))
		if err != nil || !info.Mode().IsRegular() {
			return r, errors.New("incomplete delivery reservation history")
		}
	}
	r.Turns = n
	return r, nil
}

func (r *DeliveryResult) saveProgress() error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(filepath.Join(r.Output, "progress.json"), data, 0600)
}

func deliveryStage(it protocol.BotItem) DeliveryStage {
	m := it.Studio
	s := DeliveryStage{Room: m.Room, Summary: it.Summary, Number: m.Stage + 1, Phase: m.Phase, Closed: it.Status == protocol.BotItemClosed}
	if m.Stage == protocol.StudioEngineeringStage {
		s.QualityRounds = m.QualityRounds
	}
	s.Repairs, s.PreviousChecks, s.Turns = m.RepairsUsed, m.PastChecks, len(m.Charges)
	if m.ManagerEscalated && s.Closed {
		s.ReviewedEscalation = m.DecisionReason
	}
	if e := m.Evidence; e != nil {
		s.ReleaseTest = e.ReleaseTest
		s.Checkpoint = e.Checkpoint
		s.ExitCode = e.ExitCode
		s.Files, s.CheckFailure = e.Paths, e.Failure
	}
	return s
}

// Check every ticket against the saved cycle before closing any gate or dispatching more work.
func (r *DeliveryResult) snapshot(items []protocol.BotItem, provider string, o StudioDelivery) error {
	if len(items) != len(protocol.StudioCycle) {
		return fmt.Errorf("unexpected delivery queue size %d", len(items))
	}
	order := protocol.StudioOrder{Check: o.Check, DesignCheck: o.DesignCheck}
	stages := make([]DeliveryStage, len(items))
	for _, it := range items {
		m := it.Studio
		if m == nil || m.Cycle != r.Cycle || m.ProjectID != r.ProjectID || m.Provider != provider || m.Stage < 0 || m.Stage >= len(stages) || stages[m.Stage].Number != 0 || m.Room != protocol.StudioCycle[m.Stage].Room {
			return errors.New("unexpected delivery project or stage")
		}
		if m.Check != order.StageCheck(m.Stage) || m.QualityCheck != strings.TrimSpace(o.QualityCheck) {
			return errors.New("check differs from the original delivery")
		}
		stages[m.Stage] = deliveryStage(it)
	}
	r.Stages = stages
	return nil
}

// Resume only one unfinished stage. The daemon revalidates its revision and workspace.
func resumeDeliveryStage(ctx context.Context, cl *client.Client, items []protocol.BotItem) error {
	for _, it := range items {
		m := it.Studio
		if it.Status != protocol.BotItemNeedsYou {
			continue
		}
		action := ""
		switch {
		case m.Phase == "stopped":
			action = "resume"
		case m.Phase == "review" && !m.ManagerEscalated && m.DecisionReason == bots.ErrStudioTurnLimit.Error() && m.Evidence != nil && m.Evidence.Failure == "" && (m.Check == "" || m.Evidence.Passed()):
			action = "resume-review"
			if !m.QualityApproved() {
				action = "recheck"
			}
		case m.Phase == "review" && m.Stage == protocol.StudioReleaseStage && m.QualityCheck != "" && m.Evidence != nil && m.Evidence.ReleaseTest == nil:
			action = "recheck"
		case m.Phase == "review" && m.Stage == protocol.StudioEngineeringStage && m.Evidence.Passed() && !m.QualityApproved():
			action = "recheck"
		default:
			return nil
		}
		_, err := cl.StudioControl(ctx, protocol.StudioControl{ItemID: it.ID, UpdatedAt: it.UpdatedAt, Action: action})
		return err
	}
	return nil
}

func (r DeliveryResult) validateResume(o StudioDelivery) error {
	if r.State != "paused" && r.State != "running" {
		return errors.New("delivery is not resumable")
	}
	if !o.Unlimited && (o.MaxTurns <= r.Turns || o.MaxTurns-r.Turns > 40 || o.MaxTurns > 1000000) {
		return fmt.Errorf("set a new cumulative ceiling of %d–%d turns", r.Turns+1, r.Turns+40)
	}
	root := filepath.Join(o.Output, ".studio")
	for _, path := range []string{o.Output, root, filepath.Join(root, "home"), filepath.Join(root, "project"), filepath.Join(root, "project", ".git")} {
		st, err := os.Lstat(path)
		if err != nil || !st.IsDir() {
			return errors.New("missing or moved delivery workspace")
		}
	}
	if st, err := os.Lstat(filepath.Join(root, "home", "kaji.db")); err != nil || !st.Mode().IsRegular() {
		return errors.New("missing delivery database")
	}
	// The daemon may start queued work on boot. Verify the command before opening its database.
	quality, err := os.ReadFile(filepath.Join(root, "quality-check"))
	if err != nil && !os.IsNotExist(err) || string(quality) != strings.TrimSpace(o.QualityCheck) {
		return errors.New("quality check differs from the original delivery")
	}
	design, err := os.ReadFile(filepath.Join(root, "design-check"))
	if err != nil && !os.IsNotExist(err) || string(design) != strings.TrimSpace(o.DesignCheck) {
		return errors.New("design check differs from the original delivery")
	}
	check, err := os.ReadFile(filepath.Join(root, "check"))
	if err != nil || string(check) != strings.TrimSpace(o.Check) {
		return errors.New("check differs from the original delivery")
	}
	return nil
}
