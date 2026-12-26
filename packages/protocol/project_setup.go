package protocol

// MsgProjectSetupSuggestReq asks the host which command installs the dependencies of a project, judged by the lockfiles and manifests in its folder (ProjectSetupSuggestRequest, answered by ProjectSetupSuggestResponse). Nothing runs. Hosts that answer it advertise ServerFeatures.ProjectSetupSuggest.
const (
	MsgProjectSetupSuggestReq  = "project.setup.suggest.request"
	MsgProjectSetupSuggestResp = "project.setup.suggest.response"
)

// ProjectSetupSuggestRequest names the project MsgProjectSetupSuggestReq asks about.
type ProjectSetupSuggestRequest struct {
	ProjectID string `json:"projectId"`
}

// ProjectSetupSuggestResponse answers MsgProjectSetupSuggestReq. Command fits Project.WorktreeSetup; it is empty when nothing is to be installed, when the project's shared folders already bring it, or when the repository declares setup commands of its own.
type ProjectSetupSuggestResponse struct {
	Command string `json:"command,omitempty"`
}
