package protocol

// MsgProjectIconReq asks the host for a project's own icon, found among the project's files (ProjectIconRequest, answered by ProjectIconResponse). Hosts that answer it advertise ServerFeatures.ProjectIcons.
const (
	MsgProjectIconReq  = "project.icon.request"
	MsgProjectIconResp = "project.icon.response"
)

// The kinds of image a ProjectIconResponse carries.
const (
	ProjectIconSVG = "image/svg+xml"
	ProjectIconPNG = "image/png"
)

// ProjectIconRequest names the project whose icon MsgProjectIconReq asks for.
type ProjectIconRequest struct {
	ProjectID string `json:"projectId"`
}

// ProjectIconResponse answers MsgProjectIconReq. Path is the icon's file, slash-separated and relative to the project's folder; MimeType is ProjectIconSVG for an SVG sent as it is, or ProjectIconPNG for any other image, scaled down to a small PNG. All are empty when the project has no icon.
type ProjectIconResponse struct {
	Path     string `json:"path,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Data     []byte `json:"data,omitempty"`
}
