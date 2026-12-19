//go:build !js

package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/yldm/kaji/packages/client"
	"github.com/yldm/kaji/packages/daemon/config"
	"github.com/yldm/kaji/packages/daemon/providers"
	"github.com/yldm/kaji/packages/protocol"
)

type studioSubscription struct {
	providers.Provider
	turns atomic.Int32
	limit int32
	dir   string
	log   func(string, ...any)
}

func (p *studioSubscription) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if req.Mode == "full-access" || len(req.Wrap) > 0 {
		return providers.TurnResult{}, errors.New("unexpected unrestricted or wrapped turn")
	}
	// Reserve before launching, including failures.
	n := p.turns.Add(1)
	if n > p.limit {
		return providers.TurnResult{}, errors.New("delivery turn limit reached")
	}
	f, err := os.OpenFile(filepath.Join(p.dir, fmt.Sprintf("turn-%02d", n)), os.O_EXCL|os.O_WRONLY|os.O_CREATE, 0600)
	if err != nil {
		return providers.TurnResult{}, err
	}
	if err = f.Close(); err != nil {
		return providers.TurnResult{}, err
	}
	req.Launch = subscriptionLaunch()
	req.McpServers = nil
	req.Options = nil
	req.Env = nil
	req.LaunchEnv = nil
	label, _, _ := strings.Cut(req.Prompt, "\n")
	p.log("subscription turn %d %s", n, label)
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	return p.Provider.RunTurn(ctx, req, sink)
}

func subscriptionLaunch() providers.LaunchOverride {
	return providers.LaunchOverride{
		Command: []string{"codex", "-c", `model_provider="openai"`, "-c", `forced_login_method="chatgpt"`, "-c", `model_reasoning_effort="low"`},
		Env:     map[string]string{"OPENAI_API_KEY": "", "CODEX_API_KEY": "", "OPENAI_BASE_URL": "", "OPENAI_ORG_ID": "", "OPENAI_PROJECT_ID": ""},
	}
}

// StudioDelivery authorizes one isolated project and its local-only review gates.
type StudioDelivery struct {
	Review                            func(context.Context, protocol.BotItem) error
	Brief, Objective, Criteria, Check string
	Output                            string
	MaxTurns                          int
	ApproveLocal, Preflight           bool
}

type DeliveryResult struct {
	Preflight bool                     `json:"preflight,omitempty"`
	Turns     int                      `json:"turns"`
	Limit     int                      `json:"limit"`
	Package   protocol.StudioPackage   `json:"package"`
	Strategy  *protocol.StudioStrategy `json:"strategy,omitempty"`
	Stages    []DeliveryStage          `json:"stages"`
}

type DeliveryStage struct {
	ReviewedEscalation string `json:"reviewedEscalation,omitempty"`
	Room               string `json:"room"`
	Summary            string `json:"summary"`
	Checkpoint         string `json:"checkpoint,omitempty"`
	ExitCode           *int   `json:"exitCode,omitempty"`
}

func (o StudioDelivery) validate() error {
	if o.ApproveLocal == o.Preflight || o.MaxTurns < 1 || o.MaxTurns > 40 {
		return errors.New("choose preflight or local approval and a turn limit of 1–40")
	}
	if !filepath.IsAbs(o.Output) || strings.TrimSpace(o.Brief) == "" || strings.TrimSpace(o.Criteria) == "" || strings.TrimSpace(o.Objective) == "" {
		return errors.New("an absolute output path, objective, brief and acceptance criteria are required")
	}
	if strings.TrimSpace(o.Check) == "" || len(o.Check) > 4096 || strings.ContainsRune(o.Check, 0) {
		return errors.New("a trusted local check command of up to 4096 bytes is required")
	}
	return nil
}

// DeliverStudio never connects to a configured daemon or enrolls an existing project.
func DeliverStudio(ctx context.Context, o StudioDelivery, logf func(string, ...any)) (DeliveryResult, error) {
	var result DeliveryResult
	if err := o.validate(); err != nil {
		return result, err
	}
	if _, err := os.Lstat(o.Output); err == nil {
		return result, fmt.Errorf("fresh output directory required: %w", os.ErrExist)
	} else if !os.IsNotExist(err) {
		return result, err
	}
	if os.Getenv("KAJI_METADATA_GENERATION") != "manual" || os.Getenv("KAJI_PROVIDER_CATALOG_REFRESH") != "manual" {
		return result, errors.New("disable automatic metadata generation and provider discovery before delivery")
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	ctx, cancel := context.WithTimeout(ctx, 42*time.Minute)
	defer cancel()
	launch := subscriptionLaunch()
	login := exec.CommandContext(ctx, launch.Command[0], append(launch.Command[1:], "login", "status")...)
	login.Env = os.Environ()
	for k := range launch.Env {
		login.Env = append(login.Env, k+"=")
	}
	if data, err := login.CombinedOutput(); err != nil || !strings.Contains(string(data), "Logged in using ChatGPT") {
		return result, errors.New("ChatGPT subscription sign-in required")
	}
	if err := os.Mkdir(o.Output, 0700); err != nil {
		return result, fmt.Errorf("fresh output directory required: %w", err)
	}
	p := &studioSubscription{Provider: providers.NewCodexProvider(protocol.ProviderUserConf{}), dir: o.Output, limit: int32(o.MaxTurns), log: logf}
	if o.Preflight {
		p.limit = 0
		defer os.Remove(o.Output)
	}
	root, err := os.MkdirTemp("", "kaji-delivery-")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(root)
	dir := filepath.Join(root, "project")
	for _, args := range [][]string{{"init", "-q", "-b", "main", dir}, {"-C", dir, "-c", "user.name=Studio", "-c", "user.email=studio@example.invalid", "commit", "--allow-empty", "-qm", "initial"}} {
		if err := exec.CommandContext(ctx, "git", args...).Run(); err != nil {
			return result, fmt.Errorf("initialize project: %w", err)
		}
	}
	home := filepath.Join(root, "home")
	cfg, err := config.Open(home)
	if err != nil {
		return result, err
	}
	if err := cfg.SetPassword(rand.Text()); err != nil {
		return result, err
	}
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p}})
	if err != nil {
		return result, err
	}
	defer d.Close()
	cl := client.New(client.Options{URL: d.WSURL(), AuthToken: d.localCredential}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		return result, err
	}
	defer cl.Close()
	if _, err := cl.SetStudioLimits(ctx, protocol.StudioLimits{DailyTurns: o.MaxTurns}); err != nil {
		return result, err
	}
	project, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir})
	if err != nil {
		return result, err
	}
	off := false
	lead, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Delivery", Provider: "codex", PermissionMode: protocol.BotPermAsk, LookAroundEnabled: &off, MemoryUpkeep: protocol.BotMemoryUpkeepOff})
	if err != nil {
		return result, err
	}
	if o.Preflight {
		if !project.IsGitRepo || lead.Provider != p.ID() || p.turns.Load() != 0 {
			return result, errors.New("unexpected project, provider or turn during preflight")
		}
		return DeliveryResult{Preflight: true}, nil
	}
	first, err := cl.StudioOrder(ctx, protocol.StudioOrder{Managed: true, Company: true, Enqueue: true, RecruitHeads: true, Room: "product", Seats: 1, ProjectID: project.ID, BotID: lead.ID, BudgetUSD: 10, Brief: o.Brief, Objective: o.Objective, Criteria: o.Criteria, Check: o.Check})
	if err != nil {
		return result, err
	}
	if first.Studio == nil || first.Studio.Cycle == "" {
		return result, errors.New("missing delivery cycle")
	}
	result.Limit = o.MaxTurns
	if err := result.follow(ctx, cl, first.Studio.Cycle, project.ID, p.ID(), o, logf); err != nil {
		result.Turns = min(int(p.turns.Load()), o.MaxTurns)
		return result, fmt.Errorf("delivery stopped after %d/%d reservations in %s: %w", result.Turns, o.MaxTurns, o.Output, err)
	}
	status, err := exec.CommandContext(ctx, "git", "-C", dir, "status", "--porcelain").Output()
	if err != nil || len(status) > 0 {
		return result, errors.New("original checkout is not clean")
	}
	op, err := cl.StudioOperations(ctx)
	if err != nil {
		return result, err
	}
	result.Turns = int(p.turns.Load())
	if op.Ledger.Total.Turns != result.Turns || result.Turns > o.MaxTurns || len(op.Minutes) != 0 {
		return result, fmt.Errorf("unexpected final ledger: %d calls, %d recorded, %d active", result.Turns, op.Ledger.Total.Turns, len(op.Minutes))
	}
	report, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return result, err
	}
	return result, os.WriteFile(filepath.Join(o.Output, "delivery.json"), report, 0600)
}

func (o StudioDelivery) approveDelivery(ctx context.Context, it protocol.BotItem) error {
	m := it.Studio
	last := len(protocol.StudioCycle) - 1
	if it.Status != protocol.BotItemNeedsYou || m == nil || m.OwnerReview || m.Phase != "review" || m.Evidence == nil || m.Evidence.Failure != "" || strings.TrimSpace(it.Summary) == "" || m.BudgetReached() {
		return errors.New("manual review required")
	}
	if m.DecisionReason != "" {
		if o.Review == nil || !m.ManagerEscalated || m.ManagerID == "" || m.Decision != "escalate" || m.Stage == 5 || m.Stage == last || m.Evidence.Tree == "" || m.Evidence.Checkpoint == "" || m.Check != "" && !m.Evidence.Passed() {
			return errors.New("manual review required")
		}
		return o.Review(ctx, it)
	}
	switch m.Stage {
	case 5:
		if m.Check == "" || !m.Evidence.Passed() || m.Evidence.Checkpoint == "" {
			return errors.New("unverified release")
		}
	case last:
		if m.Strategy == nil || !m.StrategyUsed || m.StrategyTree == "" || m.StrategyTree != m.Evidence.Tree || m.NextCycle != "" {
			return errors.New("unexpected follow-up strategy")
		}
	default:
		return errors.New("unexpected owner escalation")
	}
	return nil
}

func (r *DeliveryResult) follow(ctx context.Context, cl *client.Client, cycle, project, provider string, o StudioDelivery, logf func(string, ...any)) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	last := ""
	r.Stages = make([]DeliveryStage, len(protocol.StudioCycle))
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		items, err := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
		if err != nil {
			return err
		}
		if len(items) != len(r.Stages) {
			return fmt.Errorf("unexpected delivery queue size %d", len(items))
		}
		var seen [len(protocol.StudioCycle)]bool
		closed := 0
		for _, it := range items {
			m := it.Studio
			if m == nil || m.Cycle != cycle || m.ProjectID != project || m.Provider != provider || m.Stage < 0 || m.Stage >= len(seen) || seen[m.Stage] || m.Room != protocol.StudioCycle[m.Stage].Room {
				return errors.New("unexpected delivery project or stage")
			}
			seen[m.Stage] = true
			if it.Status == protocol.BotItemClosed {
				closed++
				s := DeliveryStage{Room: m.Room, Summary: it.Summary}
				if m.ManagerEscalated {
					s.ReviewedEscalation = m.DecisionReason
				}
				if e := m.Evidence; e != nil {
					s.Checkpoint = e.Checkpoint
					s.ExitCode = e.ExitCode
				}
				r.Stages[m.Stage] = s
				continue
			}
			if it.Status == protocol.BotItemPlanned && m.Phase == "queued" {
				continue
			}
			state := fmt.Sprintf("stage %d %s %s", m.Stage+1, m.Room, m.Phase)
			if state != last {
				logf("%s", state)
				last = state
			}
			if m.Phase == "stopped" || m.Phase == "held" {
				return fmt.Errorf("%s: %.250s", state, it.WaitReason)
			}
			if it.Status != protocol.BotItemNeedsYou {
				continue
			}
			if err := o.approveDelivery(ctx, it); err != nil {
				return fmt.Errorf("%s: %w: %.250s %.200s", state, err, it.WaitReason, m.DecisionReason)
			}
			it.Status = protocol.BotItemClosed
			saved, err := cl.UpsertBotItem(ctx, it)
			if err != nil {
				return err
			}
			if m.Stage == 5 {
				pkg, err := cl.StudioPackage(ctx, saved)
				if err != nil {
					return err
				}
				if err := saveRelease(&pkg, o.Output, m.Evidence.Checkpoint); err != nil {
					return err
				}
				r.Package = pkg
				logf("verified local release %s", pkg.Path)
			} else if m.Stage == len(r.Stages)-1 {
				r.Strategy = m.Strategy
			}
		}
		if closed == len(r.Stages) {
			if r.Package.Path == "" || r.Strategy == nil {
				return errors.New("missing release or strategy")
			}
			return nil
		}
	}
}

func saveRelease(pkg *protocol.StudioPackage, output, checkpoint string) error {
	if checkpoint == "" || pkg.Commit != checkpoint || pkg.Bytes <= 0 {
		return errors.New("release does not match approved checkpoint")
	}
	src, err := os.Open(pkg.Path)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.CreateTemp(output, ".release-")
	if err != nil {
		return err
	}
	defer os.Remove(dst.Name())
	n, err := io.Copy(dst, src)
	closeErr := dst.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if n != pkg.Bytes {
		return errors.New("incomplete release archive")
	}
	target := filepath.Join(output, "release.zip")
	if err := os.Rename(dst.Name(), target); err != nil {
		return err
	}
	pkg.Path = target
	return nil
}
