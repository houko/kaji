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

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type studioSubscription struct {
	providers.Provider
	turns     atomic.Int32
	limit     int32
	unlimited bool
	dir       string
	log       func(string, ...any)
}

func (p *studioSubscription) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if req.Mode == "full-access" || len(req.Wrap) > 0 {
		return providers.TurnResult{}, errors.New("unexpected unrestricted or wrapped turn")
	}
	// Reserve before launching, including failures.
	n := p.turns.Add(1)
	if !p.unlimited && n > p.limit {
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
	label, body, _ := strings.Cut(req.Prompt, "\n")
	// Only this isolated runner forces subscription login. Preserve the stage label and trailing evidence.
	req.Prompt = label + "\nExecution policy: these turns use the authorized ChatGPT subscription. Report unpriced turns as unknown, never as proven free. They alone do not block local acceptance under a no-spending rule. Escalate actual or proposed external spending, unresolved charges outside the subscription, or unmet explicit cost verification requirements. All budget limits still apply.\n" + body
	p.log("subscription turn %d %s", n, label)
	// Unlimited deliveries inherit the managed company's per-turn timeout.
	if !p.unlimited {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
	}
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
	Review                                                       func(context.Context, protocol.BotItem) error
	Brief, Objective, Criteria, Check, DesignCheck, QualityCheck string
	Unlimited                                                    bool
	Output                                                       string
	MaxTurns                                                     int
	ApproveLocal, Preflight, Resume                              bool
}

type DeliveryResult struct {
	Output     string                   `json:"output,omitempty"`
	ProjectID  string                   `json:"projectId,omitempty"`
	Cycle      string                   `json:"cycle,omitempty"`
	State      string                   `json:"state,omitempty"`
	StopReason string                   `json:"stopReason,omitempty"`
	Preflight  bool                     `json:"preflight,omitempty"`
	Turns      int                      `json:"turns"`
	Unlimited  bool                     `json:"unlimited,omitempty"`
	Limit      int                      `json:"limit"`
	Package    protocol.StudioPackage   `json:"package"`
	Strategy   *protocol.StudioStrategy `json:"strategy,omitempty"`
	Stages     []DeliveryStage          `json:"stages"`
}

type DeliveryStage struct {
	ReleaseTest        *protocol.StudioReleaseTest   `json:"releaseTest,omitempty"`
	QualityRounds      []protocol.StudioQualityRound `json:"qualityRounds,omitempty"`
	Number             int                           `json:"number"`
	Phase              string                        `json:"phase"`
	Closed             bool                          `json:"closed"`
	ReviewedEscalation string                        `json:"reviewedEscalation,omitempty"`
	Room               string                        `json:"room"`
	Summary            string                        `json:"summary"`
	Checkpoint         string                        `json:"checkpoint,omitempty"`
	ExitCode           *int                          `json:"exitCode,omitempty"`
	Files              []string                      `json:"files,omitempty"`
	Repairs            int                           `json:"repairs,omitempty"`
	PreviousChecks     []protocol.StudioCheckResult  `json:"previousChecks,omitempty"`
	CheckFailure       string                        `json:"checkFailure,omitempty"`
	Turns              int                           `json:"turns"`
}

func (o StudioDelivery) validate() error {
	validTurns := o.MaxTurns > 0 && (o.Resume || o.MaxTurns <= 40)
	if o.Unlimited {
		validTurns = o.MaxTurns == 0
	}
	if o.ApproveLocal == o.Preflight || !validTurns {
		return errors.New("choose preflight or local approval and either a turn limit of 1–40 or explicit unlimited turns")
	}
	if o.QualityCheck != "" && (strings.TrimSpace(o.QualityCheck) == "" || len(o.QualityCheck) > 4096 || strings.ContainsRune(o.QualityCheck, 0)) {
		return errors.New("invalid quality check")
	}
	if o.DesignCheck != "" && (strings.TrimSpace(o.DesignCheck) == "" || len(o.DesignCheck) > 4096 || strings.ContainsRune(o.DesignCheck, 0)) {
		return errors.New("invalid design check")
	}
	if o.Resume && (o.Preflight || o.Brief != "" || o.Criteria != "" || o.Objective != "") {
		return errors.New("resume uses the original scope and requires explicit approval")
	}
	if !filepath.IsAbs(o.Output) || !o.Resume && (strings.TrimSpace(o.Brief) == "" || strings.TrimSpace(o.Criteria) == "" || strings.TrimSpace(o.Objective) == "") {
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
	if o.Resume {
		previous, err := ReadDeliveryProgress(o.Output)
		if err != nil {
			return result, err
		}
		if err := previous.validateResume(o); err != nil {
			return result, err
		}
	} else if _, err := os.Lstat(o.Output); err == nil {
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
	if !o.Unlimited {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 42*time.Minute)
		defer cancel()
	}
	launch := subscriptionLaunch()
	login := exec.CommandContext(ctx, launch.Command[0], append(launch.Command[1:], "login", "status")...)
	login.Env = os.Environ()
	for k := range launch.Env {
		login.Env = append(login.Env, k+"=")
	}
	if data, err := login.CombinedOutput(); err != nil || !strings.Contains(string(data), "Logged in using ChatGPT") {
		return result, errors.New("ChatGPT subscription sign-in required")
	}
	return runDelivery(ctx, o, providers.NewCodexProvider(protocol.ProviderUserConf{}), logf)
}

func runDelivery(ctx context.Context, o StudioDelivery, provider providers.Provider, logf func(string, ...any)) (result DeliveryResult, err error) {
	root := filepath.Join(o.Output, ".studio")
	dir := filepath.Join(root, "project")
	home := filepath.Join(root, "home")
	if o.Resume {
		result, err = ReadDeliveryProgress(o.Output)
		if err != nil {
			return result, err
		}
		if err = result.validateResume(o); err != nil {
			return result, err
		}
	} else {
		if err = os.Mkdir(o.Output, 0700); err != nil {
			return result, fmt.Errorf("fresh output directory required: %w", err)
		}
		if o.Preflight {
			defer os.Remove(o.Output)
		}
		if err = os.Mkdir(root, 0700); err != nil {
			return result, err
		}
	}
	start := result.Turns
	p := &studioSubscription{Provider: provider, dir: o.Output, limit: int32(o.MaxTurns), unlimited: o.Unlimited && !o.Preflight, log: logf}
	p.turns.Store(int32(start))
	if o.Preflight {
		p.limit = 0
	}
	// Persist unfinished projects. Only this process's preflight or completed run may remove the private workspace.
	defer func() {
		if result.State == "complete" || (!o.Resume && result.Cycle == "") {
			err = errors.Join(err, os.RemoveAll(root))
		}
	}()
	if !o.Resume {
		if o.QualityCheck != "" {
			if err = os.WriteFile(filepath.Join(root, "quality-check"), []byte(strings.TrimSpace(o.QualityCheck)), 0600); err != nil {
				return result, err
			}
		}
		if o.DesignCheck != "" {
			if err = os.WriteFile(filepath.Join(root, "design-check"), []byte(strings.TrimSpace(o.DesignCheck)), 0600); err != nil {
				return result, err
			}
		}
		if err = os.WriteFile(filepath.Join(root, "check"), []byte(strings.TrimSpace(o.Check)), 0600); err != nil {
			return result, err
		}
		for _, args := range [][]string{{"init", "-q", "-b", "main", dir}, {"-C", dir, "-c", "user.name=Studio", "-c", "user.email=studio@example.invalid", "commit", "--allow-empty", "-qm", "initial"}} {
			if err := exec.CommandContext(ctx, "git", args...).Run(); err != nil {
				return result, fmt.Errorf("initialize project: %w", err)
			}
		}
		cfg, err := config.Open(home)
		if err != nil {
			return result, err
		}
		if err := cfg.SetPassword(rand.Text()); err != nil {
			return result, err
		}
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
	before, err := cl.StudioOperations(ctx)
	if err != nil {
		return result, err
	}
	limits := before.Limits
	limits.DailyTurns = 0
	if !o.Unlimited {
		limits.DailyTurns = before.Ledger.Days[before.Today] + o.MaxTurns - start
	}
	if o.Resume {
		projects, e := cl.ListProjects(ctx)
		if e != nil {
			return result, e
		}
		if len(projects) != 1 || projects[0].ID != result.ProjectID || projects[0].Path != dir {
			return result, errors.New("unexpected recovery project")
		}
		if current, e := ReadDeliveryProgress(o.Output); e != nil || current.Turns != start || current.Cycle != result.Cycle {
			return result, errors.New("recovery state changed")
		}
		items, e := cl.ListBotItems(ctx, protocol.BotItemListRequest{IncludeClosed: true})
		if e != nil {
			return result, e
		}
		if e = result.snapshot(items, p.ID(), o); e != nil {
			return result, e
		}
		// Re-export from the immutable checkpoint instead of trusting an old path.
		result.Package = protocol.StudioPackage{}
	}
	if _, err = cl.SetStudioLimits(ctx, limits); err != nil {
		return result, err
	}
	if !o.Resume {
		project, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir})
		if err != nil {
			return result, err
		}
		off := false
		lead, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Delivery", Provider: p.ID(), PermissionMode: protocol.BotPermAsk, LookAroundEnabled: &off, MemoryUpkeep: protocol.BotMemoryUpkeepOff})
		if err != nil {
			return result, err
		}
		if o.Preflight {
			if !project.IsGitRepo || lead.Provider != p.ID() || p.turns.Load() != 0 {
				return result, errors.New("unexpected project, provider or turn during preflight")
			}
			return DeliveryResult{Preflight: true}, nil
		}
		first, err := cl.StudioOrder(ctx, protocol.StudioOrder{Managed: true, Company: true, Enqueue: true, RecruitHeads: true, Room: "product", Seats: 1, ProjectID: project.ID, BotID: lead.ID, BudgetUSD: 10, Brief: o.Brief, Objective: o.Objective, Criteria: o.Criteria, Check: o.Check, DesignCheck: o.DesignCheck, QualityCheck: o.QualityCheck})
		if err != nil {
			return result, err
		}
		if first.Studio == nil || first.Studio.Cycle == "" {
			return result, errors.New("missing delivery cycle")
		}
		result.Cycle, result.ProjectID, result.Output = first.Studio.Cycle, project.ID, o.Output
	}
	result.Limit, result.Unlimited = o.MaxTurns, o.Unlimited
	result.State, result.StopReason = "running", ""
	defer func() {
		if err != nil {
			result.Turns = int(p.turns.Load())
			if !o.Unlimited {
				result.Turns = min(result.Turns, o.MaxTurns)
			}
			result.State, result.StopReason = "paused", err.Error()
			err = errors.Join(fmt.Errorf("delivery paused after %d reservations in %s: %w", result.Turns, o.Output, err), result.saveProgress())
		}
	}()
	if err = result.saveProgress(); err != nil {
		return result, err
	}
	if err = result.follow(ctx, cl, result.Cycle, result.ProjectID, p.ID(), o, logf); err != nil {
		return result, err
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
	if (before.Ledger.Month == op.Ledger.Month && op.Ledger.Total.Turns-before.Ledger.Total.Turns != result.Turns-start) || !o.Unlimited && result.Turns > o.MaxTurns || len(op.Minutes) != 0 {
		return result, fmt.Errorf("unexpected final ledger: %d calls, %d recorded, %d active", result.Turns, op.Ledger.Total.Turns, len(op.Minutes))
	}
	result.State = "complete"
	report, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return result, err
	}
	if err = config.WriteFileAtomic(filepath.Join(o.Output, "delivery.json"), report, 0600); err != nil {
		return result, err
	}
	return result, result.saveProgress()
}

func (o StudioDelivery) approveDelivery(ctx context.Context, it protocol.BotItem) error {
	m := it.Studio
	last := len(protocol.StudioCycle) - 1
	if it.Status != protocol.BotItemNeedsYou || m == nil || !m.QualityApproved() || m.OwnerReview || m.Phase != "review" || m.Evidence == nil || m.Evidence.Failure != "" || strings.TrimSpace(it.Summary) == "" || m.BudgetReached() {
		return errors.New("manual review required")
	}
	if m.DecisionReason != "" {
		if o.Review == nil || !m.ManagerEscalated || m.ManagerID == "" || m.Decision != "escalate" || m.Stage == protocol.StudioReleaseStage || m.Stage == last || m.Evidence.Tree == "" || m.Evidence.Checkpoint == "" || m.Check != "" && !m.Evidence.Passed() {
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
	r.Cycle, r.ProjectID = cycle, project
	var lastUpdate [len(protocol.StudioCycle)]time.Time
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
		if err := r.snapshot(items, provider, o); err != nil {
			return err
		}
		// The queue can return the latest failure before an earlier approved release. Export it before acting on pending work.
		closed := 0
		for _, it := range items {
			m := it.Studio
			if it.Status == protocol.BotItemClosed {
				closed++
				if m.Stage == protocol.StudioReleaseStage && r.Package.Path == "" {
					if !m.QualityApproved() || !m.Evidence.Passed() {
						return errors.New("missing verified release evidence")
					}
					pkg, err := cl.StudioPackage(ctx, it)
					if err != nil {
						return err
					}
					if err = saveRelease(&pkg, o.Output, m.Evidence.Checkpoint); err != nil {
						return err
					}
					r.Package = pkg
					logf("verified local release %s", pkg.Path)
				}
				if m.Stage == len(r.Stages)-1 {
					r.Strategy = m.Strategy
				}
			}
		}
		var updates [len(protocol.StudioCycle)]time.Time
		for _, it := range items {
			updates[it.Studio.Stage] = it.UpdatedAt
		}
		if r.Output != "" && lastUpdate != updates {
			lastUpdate = updates
			if err := r.saveProgress(); err != nil {
				return err
			}
		}
		if o.Resume {
			o.Resume = false
			if err := resumeDeliveryStage(ctx, cl, items); err != nil {
				return err
			}
			continue
		}
		for _, it := range items {
			m := it.Studio
			if it.Status == protocol.BotItemClosed {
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
			if _, err := cl.UpsertBotItem(ctx, it); err != nil {
				return err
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
