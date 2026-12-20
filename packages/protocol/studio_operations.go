package protocol

const (
	StudioProtocolRevision  = 2
	MsgStudioPackageReq     = "bot.studio.package.request"
	MsgStudioPackageResp    = "bot.studio.package.response"
	MsgStudioOperationsReq  = "bot.studio.operations.request"
	MsgStudioOperationsResp = "bot.studio.operations.response"
	MsgStudioLimitsReq      = "bot.studio.limits.request"
	MsgStudioLimitsResp     = "bot.studio.limits.response"
)

// Limits apply to Studio only. Zero disables an individual ceiling.
type StudioLimits struct {
	PracticePaused bool               `json:"practicePaused,omitempty"`
	Revision       int64              `json:"revision"`
	MonthlyUSD     float64            `json:"monthlyUsd"`
	DailyTurns     int                `json:"dailyTurns"`
	Departments    map[string]float64 `json:"departments,omitempty"`
}

type StudioSpend struct {
	USD      float64 `json:"usd"`
	Unpriced int     `json:"unpriced"`
	Turns    int     `json:"turns"`
}

type StudioLedger struct {
	Month       string                 `json:"month"`
	Days        map[string]int         `json:"days"`
	Total       StudioSpend            `json:"total"`
	Departments map[string]StudioSpend `json:"departments"`
}

type StudioOperations struct {
	Practice  bool            `json:"practice,omitempty"`
	Limits    StudioLimits    `json:"limits"`
	Profile   StudioProfile   `json:"profile"`
	Ledger    StudioLedger    `json:"ledger"`
	Today     string          `json:"today"`
	Attention []StudioFinding `json:"attention,omitempty"`
	Knowledge []StudioFinding `json:"knowledge,omitempty"`
	Minutes   []StudioFinding `json:"minutes,omitempty"`
}

type StudioFinding struct {
	ItemID    string `json:"itemId"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Detail    string `json:"detail"`
	Lead      string `json:"lead,omitempty"`
	Room      string `json:"room,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
}

type StudioPackage struct {
	Path   string `json:"path"`
	Commit string `json:"commit"`
	Bytes  int64  `json:"bytes"`
}
