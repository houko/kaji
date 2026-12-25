package protocol

import (
	"fmt"
	"hash/fnv"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	MsgStudioReportsReq  = "bot.studio.reports.request"
	MsgStudioReportsResp = "bot.studio.reports.response"
	MsgStudioStaffReq    = "bot.studio.staff.request"
	MsgStudioStaffResp   = "bot.studio.staff.response"
	MsgStudioEmployReq   = "bot.studio.employ.request"
	MsgStudioEmployResp  = "bot.studio.employ.response"
	MsgStudioControlReq  = "bot.studio.control.request"
	MsgStudioControlResp = "bot.studio.control.response"
	MsgStudioOrderReq    = "bot.studio.order.request"
	MsgStudioOrderResp   = "bot.studio.order.response"
)

const (
	StudioFloors         = 5
	MaxSwarmMembers      = 64
	DefaultSwarmMembers  = 8
	DefaultSwarmParallel = 4
	MaxStudioRepairs     = 3
	MaxStudioTurns       = 1000
	MaxStudioAutoRounds  = 10
	// StudioBotConcurrency bounds how many assignments one bot may run at once in separate checkouts.
	StudioBotConcurrency  = 3
	MaxStudioWatchHours   = 168
	MaxStudioTurnMinutes  = 240
	MaxStudioCheckMinutes = 120
	MaxStudioActions      = 10
)

// StudioCycle lists the owning floor and room for each approval gate. The operations stage runs its departments in parallel.
var StudioCycle = [...]struct {
	Room  string
	Level int
}{
	{"meeting", 0}, {"product", 1}, {"design", 3}, {"engineering", 2}, {"product", 4}, {"launch", 4}, {"ops", 4}, {"data", 0},
}

// Stage positions with their own rules.
const (
	StudioDesignStage      = 2
	StudioEngineeringStage = 3
	StudioReleaseStage     = 5
	StudioOperationsStage  = 6
	StudioFinanceStage     = len(StudioCycle) - 1
)

// StageCheck selects the owner's verification command for a company stage.
func (o StudioOrder) StageCheck(stage int) string {
	switch {
	case stage == StudioDesignStage:
		return strings.TrimSpace(o.DesignCheck)
	case stage > StudioDesignStage && stage <= StudioReleaseStage:
		return strings.TrimSpace(o.Check)
	default:
		return ""
	}
}

// StudioOperationsDepartments work in parallel checkouts during the operations stage.
var StudioOperationsDepartments = [...]string{"ops", "support", "data"}

// StudioReport records a company snapshot in the daemon's local time. Cost and completion counts cover the reporting period.
type StudioReport struct {
	Minutes   []StudioFinding  `json:"minutes,omitempty"`
	At        time.Time        `json:"at"`
	Period    string           `json:"period"`
	Completed int              `json:"completed"`
	Checked   int              `json:"checked"`
	Passed    int              `json:"passed"`
	USD       float64          `json:"usd"`
	Unpriced  int              `json:"unpriced"`
	Jobs      []StudioProgress `json:"jobs"`
}

type StudioProgress struct {
	ItemID string        `json:"itemId"`
	Title  string        `json:"title"`
	Lead   string        `json:"lead"`
	Stage  int           `json:"stage"`
	Status BotItemStatus `json:"status"`
	Phase  string        `json:"phase"`
	Detail string        `json:"detail,omitempty"`
}

// StudioOrder gives one bot a product brief. ContinueFrom keeps later stages
// on the same checkout. A blank project starts a fresh practice directory.
type StudioOrder struct {
	Objective    string  `json:"objective,omitempty"`
	Managed      bool    `json:"managed,omitempty"`
	RecruitHeads bool    `json:"recruitHeads,omitempty"`
	Company      bool    `json:"company,omitempty"`
	Enqueue      bool    `json:"enqueue,omitempty"`
	Hold         bool    `json:"hold,omitempty"`
	Priority     int     `json:"priority,omitempty"`
	AutoResume   bool    `json:"autoResume,omitempty"`
	Kickoff      bool    `json:"kickoff,omitempty"`
	Level        int     `json:"level,omitempty"`
	BudgetUSD    float64 `json:"budgetUsd,omitempty"`
	MaxTurns     int     `json:"maxTurns,omitempty"`
	Signals      string  `json:"signals,omitempty"`
	AutoRounds   int     `json:"autoRounds,omitempty"`
	AutoRelease  bool    `json:"autoRelease,omitempty"`
	Repairs      int     `json:"repairs,omitempty"`
	WatchHours   int     `json:"watchHours,omitempty"`
	TurnMinutes  int     `json:"turnMinutes,omitempty"`
	CheckMinutes int     `json:"checkMinutes,omitempty"`
	// Heads chooses the provider and model of each department head recruited for the cycle, keyed by room.
	Heads        map[string]StudioModel `json:"heads,omitempty"`
	Quotas       string                 `json:"quotas,omitempty"`
	Upper        bool                   `json:"upper,omitempty"`
	QualityCheck string                 `json:"qualityCheck,omitempty"`
	DesignCheck  string                 `json:"designCheck,omitempty"`
	Check        string                 `json:"check,omitempty"`
	Delivery     bool                   `json:"delivery,omitempty"`
	Swarm        bool                   `json:"swarm,omitempty"`
	NativeSwarm  bool                   `json:"nativeSwarm,omitempty"`
	Parallelism  int                    `json:"parallelism,omitempty"`
	BotID        string                 `json:"botId"`
	ProjectID    string                 `json:"projectId,omitempty"`
	ContinueFrom string                 `json:"continueFrom,omitempty"`
	Room         string                 `json:"room"`
	Brief        string                 `json:"brief"`
	Criteria     string                 `json:"criteria,omitempty"`
	Feedback     string                 `json:"feedback,omitempty"`
	Seats        int                    `json:"seats"`
}

// StudioEmployee is a permanent office identity. Seat zero belongs to a manager bot.
type StudioEmployee struct {
	Level     int       `json:"level,omitempty"`
	Upper     bool      `json:"upper,omitempty"`
	Provider  string    `json:"provider,omitempty"`
	Model     string    `json:"model,omitempty"`
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Room      string    `json:"room"`
	Skill     string    `json:"skill"`
	Seat      int       `json:"seat"`
	Look      int       `json:"look"`
	OffDuty   bool      `json:"offDuty,omitempty"`
	HiredAt   time.Time `json:"hiredAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// DefaultStudioLeadLook returns the zero-based look used before a manager has a saved profile. The low digit in base six identifies the face. A department selects the initial office outfit.
func DefaultStudioLeadLook(room, name string) int {
	face := -1
	for n, model := range [...]string{"Mira", "Ken", "Luna", "Scout", "Pilot", "Maker"} {
		if strings.EqualFold(strings.TrimSpace(name), model) {
			face = n
			break
		}
	}
	if face < 0 {
		h := fnv.New32a()
		h.Write([]byte(name))
		face = int(h.Sum32() % 6)
	}
	switch room {
	case "support", "ops", "design":
		return 12 + face
	case "launch", "marketing", "data":
		return 18 + face
	default:
		return 6 + face
	}
}

// DefaultStudioHireLook keeps the rotating outfit but avoids faces already assigned in this room. Explicit wardrobe choices always take precedence.
func DefaultStudioHireLook(room string, staff []StudioEmployee) int {
	var used [6]bool
	for _, p := range staff {
		if p.Room == room && p.Look >= 0 {
			used[p.Look%len(used)] = true
		}
	}
	start := len(staff) * 7 % 24
	for i := range used {
		face := (start + i) % len(used)
		if !used[face] {
			return start - start%len(used) + face
		}
	}
	return start
}

type StudioStep struct {
	Room      string `json:"room"`
	SessionID string `json:"sessionId"`
	Report    string `json:"report,omitempty"`
}

type StudioHire struct {
	DependsOn  []int  `json:"dependsOn,omitempty"`
	Group      string `json:"group,omitempty"`
	Provider   string `json:"provider,omitempty"`
	Model      string `json:"model,omitempty"`
	EmployeeID string `json:"employeeId,omitempty"`
	Name       string `json:"name,omitempty"`
	Skill      string `json:"skill,omitempty"`
	Department string `json:"department,omitempty"`
	Role       string `json:"role"`
	Task       string `json:"task"`
	SessionID  string `json:"sessionId,omitempty"`
	Report     string `json:"report,omitempty"`
}

// StudioCharge records only the provider-reported increase for one settled turn.
type StudioCharge struct {
	SessionID string    `json:"sessionId,omitempty"`
	Model     string    `json:"model,omitempty"`
	Provider  string    `json:"provider,omitempty"`
	ElapsedMS int64     `json:"elapsedMs,omitempty"`
	Tokens    int       `json:"tokens,omitempty"`
	Failed    bool      `json:"failed,omitempty"`
	At        time.Time `json:"at"`
	USD       float64   `json:"usd"`
}

// StudioEmployeeID keeps the employee distinct from the per-assignment conversation. Repeated roles on a team get separate seats.
func (it BotItem) StudioEmployeeID(seat int) string {
	if seat == 0 {
		return it.BotID
	}
	if it.Studio == nil || seat < 1 || seat > len(it.Studio.Hires) {
		return ""
	}
	if id := it.Studio.Hires[seat-1].EmployeeID; id != "" {
		return id
	}
	// Older assignments have no durable staff ID.
	role := strings.ToLower(strings.TrimSpace(it.Studio.Hires[seat-1].Role))
	rank := 1
	for _, h := range it.Studio.Hires[:seat-1] {
		if strings.ToLower(strings.TrimSpace(h.Role)) == role {
			rank++
		}
	}
	return fmt.Sprintf("staff/%s/%s/%d/%s", it.WorkspaceID, it.BotID, rank, role)
}

// StudioControl acts on an observed revision. The daemon owns all execution state.
type StudioControl struct {
	Member      int     `json:"member,omitempty"`
	Group       string  `json:"group,omitempty"`
	Role        string  `json:"role,omitempty"`
	Assignment  string  `json:"assignment,omitempty"`
	DependsOn   []int   `json:"dependsOn,omitempty"`
	Parallelism int     `json:"parallelism,omitempty"`
	BudgetUSD   float64 `json:"budgetUsd,omitempty"`
	MaxTurns    int     `json:"maxTurns,omitempty"`

	ActionID  string    `json:"actionId,omitempty"`
	ItemID    string    `json:"itemId"`
	UpdatedAt time.Time `json:"updatedAt"`
	Action    string    `json:"action"`
	Check     string    `json:"check,omitempty"`
}

// StudioCheckResult retains counts across rechecks without retaining old command output.
type StudioCheckResult struct {
	FinishedAt time.Time `json:"finishedAt"`
	Passed     bool      `json:"passed"`
}

// StudioEvidence binds the observed command result to a Git tree, including untracked source files.
type StudioEvidence struct {
	ReleaseTest *StudioReleaseTest `json:"releaseTest,omitempty"`
	Paths       []string           `json:"paths,omitempty"`
	Checkpoint  string             `json:"checkpoint,omitempty"`
	Tree        string             `json:"tree,omitempty"`
	Diff        TurnDiffStat       `json:"diff"`
	FinishedAt  time.Time          `json:"finishedAt"`
	DurationMS  int64              `json:"durationMs"`
	ExitCode    *int               `json:"exitCode,omitempty"`
	Output      string             `json:"output,omitempty"`
	Failure     string             `json:"failure,omitempty"`
}

func (e *StudioEvidence) Passed() bool {
	return e != nil && e.Failure == "" && e.ExitCode != nil && *e.ExitCode == 0
}

// StudioTask IDs are one-based positions in topological order. Only the daemon assigns workspaces, employees and execution state.
type StudioTask struct {
	Department  string `json:"department,omitempty"`
	Proposal    string `json:"proposal,omitempty"`
	Lead        int    `json:"lead,omitempty"`
	Reviewer    int    `json:"reviewer,omitempty"`
	PeerReview  string `json:"peerReview,omitempty"`
	Title       string `json:"title"`
	DependsOn   []int  `json:"dependsOn,omitempty"`
	Status      string `json:"status"`
	EmployeeID  string `json:"employeeId,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Branch      string `json:"branch,omitempty"`
	Base        string `json:"base,omitempty"`
	Result      string `json:"result,omitempty"`
	Report      string `json:"report,omitempty"`
	Failure     string `json:"failure,omitempty"`
}

// StudioMandate carries only owner-supplied scope and cumulative settled costs between rounds. AutoRounds counts the follow-up rounds the owner funded in advance; each automatic round reuses the original round budget and turn ceiling.
type StudioMandate struct {
	Objective    string  `json:"objective"`
	Round        int     `json:"round"`
	QualityCheck string  `json:"qualityCheck,omitempty"`
	DesignCheck  string  `json:"designCheck,omitempty"`
	Check        string  `json:"check,omitempty"`
	Signals      string  `json:"signals,omitempty"`
	SettledUSD   float64 `json:"settledUsd,omitempty"`
	SettledTurns int     `json:"settledTurns,omitempty"`
	AutoRounds   int     `json:"autoRounds,omitempty"`
	RoundUSD     float64 `json:"roundUsd,omitempty"`
	RoundTurns   int     `json:"roundTurns,omitempty"`
	// WatchHours re-reads the signals of a settled project at this interval and plans a pre-approved round when they change.
	WatchHours int `json:"watchHours,omitempty"`
}

// StudioModel names a provider and model.
type StudioModel struct {
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
}

// StudioAction is an external action a team proposed. Only the owner runs it, exactly as shown.
type StudioAction struct {
	ID         string     `json:"id"`
	Department string     `json:"department,omitempty"`
	Command    string     `json:"command"`
	Reason     string     `json:"reason,omitempty"`
	Status     string     `json:"status"`
	ExitCode   *int       `json:"exitCode,omitempty"`
	Output     string     `json:"output,omitempty"`
	At         *time.Time `json:"at,omitempty"`
}

// StudioStrategy is advisory. It cannot supply a budget, checkout, command or provider.
type StudioStrategy struct {
	Action   string `json:"action"`
	Reason   string `json:"reason"`
	Brief    string `json:"brief,omitempty"`
	Criteria string `json:"criteria,omitempty"`
}

// StudioMission is stored with its BotItem and streamed on the existing item feed.
type StudioMission struct {
	// Only a validated manager verdict can request interactive sign-off. Operational errors also use the legacy escalate decision.
	ManagerEscalated bool `json:"managerEscalated,omitempty"`

	StrategyTree    string               `json:"strategyTree,omitempty"`
	Mandate         *StudioMandate       `json:"mandate,omitempty"`
	Strategy        *StudioStrategy      `json:"strategy,omitempty"`
	StrategyUsed    bool                 `json:"strategyUsed,omitempty"`
	NextCycle       string               `json:"nextCycle,omitempty"`
	OwnerReview     bool                 `json:"ownerReview,omitempty"`
	ResumeTree      string               `json:"resumeTree,omitempty"`
	PastChecks      []StudioCheckResult  `json:"pastChecks,omitempty"`
	ManagerID       string               `json:"managerId,omitempty"`
	Decision        string               `json:"decision,omitempty"`
	DecisionReason  string               `json:"decisionReason,omitempty"`
	ReworkReason    string               `json:"reworkReason,omitempty"`
	RepairsUsed     int                  `json:"repairsUsed,omitempty"`
	Repairs         int                  `json:"repairs,omitempty"`
	ManagerProvider string               `json:"managerProvider,omitempty"`
	ManagerModel    string               `json:"managerModel,omitempty"`
	Fallback        string               `json:"fallback,omitempty"`
	AutoRelease     bool                 `json:"autoRelease,omitempty"`
	Signals         string               `json:"signals,omitempty"`
	SignalReport    string               `json:"signalReport,omitempty"`
	Handoff         *StudioHandoff       `json:"handoff,omitempty"`
	TurnMinutes     int                  `json:"turnMinutes,omitempty"`
	CheckMinutes    int                  `json:"checkMinutes,omitempty"`
	WatchedAt       *time.Time           `json:"watchedAt,omitempty"`
	Actions         []StudioAction       `json:"actions,omitempty"`
	QueuePermission BotPermissionMode    `json:"queuePermission,omitempty"`
	PriorUSD        float64              `json:"priorUsd,omitempty"`
	PriorTurns      int                  `json:"priorTurns,omitempty"`
	MaxTurns        int                  `json:"maxTurns,omitempty"`
	Cycle           string               `json:"cycle,omitempty"`
	Stage           int                  `json:"stage,omitempty"`
	CheckpointReady bool                 `json:"checkpointReady,omitempty"`
	Priority        int                  `json:"priority,omitempty"`
	AutoResume      bool                 `json:"autoResume,omitempty"`
	Recoveries      int                  `json:"recoveries,omitempty"`
	QueuedAt        *time.Time           `json:"queuedAt,omitempty"`
	StartedAt       *time.Time           `json:"startedAt,omitempty"`
	Minutes         string               `json:"minutes,omitempty"`
	Resources       []string             `json:"resources,omitempty"`
	Kickoff         bool                 `json:"kickoff,omitempty"`
	Level           int                  `json:"level,omitempty"`
	StartCheckpoint string               `json:"startCheckpoint,omitempty"`
	Restored        map[string]string    `json:"restored,omitempty"`
	RosterRevision  int                  `json:"rosterRevision,omitempty"`
	BudgetUSD       float64              `json:"budgetUsd,omitempty"`
	Quotas          string               `json:"quotas,omitempty"`
	Upper           bool                 `json:"upper,omitempty"`
	Tasks           []StudioTask         `json:"tasks,omitempty"`
	BaseTree        string               `json:"baseTree,omitempty"`
	QualityCheck    string               `json:"qualityCheck,omitempty"`
	QualityRounds   []StudioQualityRound `json:"qualityRounds,omitempty"`
	Check           string               `json:"check,omitempty"`
	Evidence        *StudioEvidence      `json:"evidence,omitempty"`
	Model           string               `json:"model,omitempty"`

	// Kind and Language are stamped from the company profile when the mission is created, so a later profile change never rewrites the prompts of work already dispatched.
	Kind     string `json:"kind,omitempty"`
	Language string `json:"language,omitempty"`

	Delivery    bool           `json:"delivery,omitempty"`
	Swarm       bool           `json:"swarm,omitempty"`
	NativeSwarm bool           `json:"nativeSwarm,omitempty"`
	Parallelism int            `json:"parallelism,omitempty"`
	Steps       []StudioStep   `json:"steps,omitempty"`
	Room        string         `json:"room"`
	ProjectID   string         `json:"projectId,omitempty"`
	Previous    string         `json:"previous,omitempty"`
	Criteria    string         `json:"criteria,omitempty"`
	Feedback    string         `json:"feedback,omitempty"`
	Seats       int            `json:"seats"`
	Lead        string         `json:"lead"`
	Provider    string         `json:"provider"`
	Phase       string         `json:"phase"`
	ActiveID    string         `json:"activeId,omitempty"`
	Charges     []StudioCharge `json:"charges,omitempty"`
	Hires       []StudioHire   `json:"hires,omitempty"`
}

func ValidStudioBudget(usd float64) bool {
	return usd >= 0 && usd <= 1e9 && math.Abs(usd*100-math.Round(usd*100)) < 1e-6
}

func (m *StudioMission) SpentUSD() float64 {
	var sum float64
	for _, c := range m.Charges {
		sum += c.USD
	}
	return sum
}

// TurnsUsed counts every started turn of this round, including failed and cancelled ones.
func (m *StudioMission) TurnsUsed() int {
	return m.PriorTurns + len(m.Charges)
}

// BudgetReached applies whichever round ceiling the owner set. Subscription turns report no cost, so only the turn ceiling bounds them.
func (m *StudioMission) BudgetReached() bool {
	return m.BudgetUSD > 0 && m.PriorUSD+m.SpentUSD()+1e-9 >= m.BudgetUSD || m.MaxTurns > 0 && m.TurnsUsed() >= m.MaxTurns
}

// RepairLimit is the number of manager-requested repairs a stage may use before it escalates.
func (m *StudioMission) RepairLimit() int {
	if m.Repairs < 1 {
		return 1
	}
	return min(m.Repairs, MaxStudioRepairs)
}

// StudioHandoff records the project branch and isolated checkout that carry an accepted result into the project.
type StudioHandoff struct {
	Branch      string    `json:"branch"`
	Commit      string    `json:"commit"`
	WorkspaceID string    `json:"workspaceId"`
	At          time.Time `json:"at"`
	// ChangeRequest is the draft pull request the owner opened from the branch.
	ChangeRequest string `json:"changeRequest,omitempty"`
	// ChangeRequestStatus is "opening" while the branch is pushed and "failed" with ChangeRequestError when that did not work.
	ChangeRequestStatus string `json:"changeRequestStatus,omitempty"`
	ChangeRequestError  string `json:"changeRequestError,omitempty"`
}

// TurnLimit and CheckLimit apply the owner's timeouts, defaulting to 30 minutes per managed turn and 20 minutes per check.
func (m *StudioMission) TurnLimit() time.Duration {
	if m.TurnMinutes > 0 {
		return time.Duration(m.TurnMinutes) * time.Minute
	}
	if m.ManagerID != "" {
		return 30 * time.Minute
	}
	return 0
}

func (m *StudioMission) CheckLimit() time.Duration {
	if m.CheckMinutes > 0 {
		return time.Duration(m.CheckMinutes) * time.Minute
	}
	return 20 * time.Minute
}

// ParseStudioHeads reads head models written as "room=provider/model", separated by commas. The model may be omitted to use the provider's default.
func ParseStudioHeads(text string) (map[string]StudioModel, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	heads := map[string]StudioModel{}
	for _, entry := range strings.Split(strings.ReplaceAll(text, "，", ","), ",") {
		room, choice, ok := strings.Cut(entry, "=")
		provider, model, _ := strings.Cut(choice, "/")
		room, provider, model = strings.TrimSpace(room), strings.TrimSpace(provider), strings.TrimSpace(model)
		if !ok || room == "" || provider == "" {
			return nil, fmt.Errorf("invalid head %q, expected room=provider/model", strings.TrimSpace(entry))
		}
		if _, dup := heads[room]; dup {
			return nil, fmt.Errorf("head for %q chosen twice", room)
		}
		heads[room] = StudioModel{Provider: provider, Model: model}
	}
	return heads, nil
}

func StudioQuotas(text string, seats int) (map[string]int, error) {
	result := map[string]int{}
	if strings.TrimSpace(text) == "" {
		return result, nil
	}
	for _, pair := range strings.Split(strings.ReplaceAll(text, "，", ","), ",") {
		name, count, _ := strings.Cut(pair, "=")
		name = strings.Join(strings.Fields(name), " ")
		n, err := strconv.Atoi(strings.TrimSpace(count))
		if err != nil || n <= 0 || n > seats || name == "" || len([]rune(name)) > 32 || result[name] != 0 || strings.ContainsAny(name, "\r\n") {
			return nil, fmt.Errorf("invalid team quota %q", pair)
		}
		seats -= n
		result[name] = n
	}
	return result, nil
}
