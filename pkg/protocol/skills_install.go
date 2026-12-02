package protocol

// Bundled orchestration skills (kaji, kaji-handoff, kaji-advisor, ...) that the daemon installs into
// agent provider skill directories, mirroring Paseo's agent.skills.* RPCs.
const (
	MsgAgentSkillsStatusReq     = "agent.skills.get_status.request"
	MsgAgentSkillsStatusResp    = "agent.skills.get_status.response"
	MsgAgentSkillsSaveReq       = "agent.skills.save_selection.request"
	MsgAgentSkillsSaveResp      = "agent.skills.save_selection.response"
	MsgAgentSkillsReconcileReq  = "agent.skills.reconcile.request"
	MsgAgentSkillsReconcileResp = "agent.skills.reconcile.response"
	MsgAgentSkillsUninstallReq  = "agent.skills.uninstall.request"
	MsgAgentSkillsUninstallResp = "agent.skills.uninstall.response"
)

const (
	SkillSelectionAll    = "all"
	SkillSelectionCustom = "custom"

	SkillsStateNotInstalled = "not-installed"
	SkillsStateUpToDate     = "up-to-date"
	SkillsStateDrift        = "drift"

	SkillOpAdd    = "add"
	SkillOpUpdate = "update"
	SkillOpDelete = "delete"
)

// AgentSkillSelection is what the user asked to have installed. Mode "all" follows the bundle as it grows.
type AgentSkillSelection struct {
	Mode   string   `json:"mode"` // "all" | "custom"
	Skills []string `json:"skills,omitempty"`
}

// AgentSkillOp is one pending change needed to converge the provider skill directories with the selection.
type AgentSkillOp struct {
	Kind string `json:"kind"` // "add" | "update" | "delete"
	Name string `json:"name"`
}

// BundledSkill describes one skill shipped inside the daemon.
type BundledSkill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// AgentSkillsConfirmation lists managed skill directories a save would delete; the save is retried with them confirmed.
type AgentSkillsConfirmation struct {
	Removals []string `json:"removals"`
}

// AgentSkillsSnapshot is everything a settings surface needs to render the bundled skills in one round trip.
type AgentSkillsSnapshot struct {
	State                string                   `json:"state"` // "not-installed" | "up-to-date" | "drift"
	Ops                  []AgentSkillOp           `json:"ops"`
	Available            []string                 `json:"available"`
	Catalog              []BundledSkill           `json:"catalog"`
	Installed            []string                 `json:"installed"`
	InstallDirs          []string                 `json:"installDirs"`
	Selection            AgentSkillSelection      `json:"selection"`
	ConfirmationRequired *AgentSkillsConfirmation `json:"confirmationRequired,omitempty"`
}

// AgentSkillsSaveRequest replaces the selection; ConfirmedRemovals must name every directory the new selection deletes.
type AgentSkillsSaveRequest struct {
	Selection         AgentSkillSelection `json:"selection"`
	ConfirmedRemovals []string            `json:"confirmedRemovals,omitempty"`
}
