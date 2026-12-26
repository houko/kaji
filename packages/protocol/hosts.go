package protocol

import "time"

// Connected clients (Paseo daemon.clients / connectedClients; daemon.clients.list itself is MsgDaemonClientsListReq in access.go), connected-host links and routed sessions (Paseo hosts.*), per-port tunnel exposures (Paseo tunnel.*), and the TCP network tunnel (Paseo network.tunnel.*).
const (
	MsgTailnetReq              = "daemon.tailnet.request"
	MsgTailnetResp             = "daemon.tailnet.response"
	MsgDaemonClientsChanged    = "daemon.clients.changed"
	MsgDaemonClientKickReq     = "daemon.clients.disconnect.request"
	MsgDaemonClientKickResp    = "daemon.clients.disconnect.response"
	MsgHubUpdateHostReq        = "hub.hosts.update.request"
	MsgHubUpdateHostResp       = "hub.hosts.update.response"
	MsgHubHostsChanged         = "hub.hosts.changed"
	MsgHubRouteOpenReq         = "hub.route.open.request"
	MsgHubRouteOpenResp        = "hub.route.open.response"
	MsgHubRouteFrame           = "hub.route.frame"
	MsgHubRouteCloseReq        = "hub.route.close.request"
	MsgHubRouteCloseResp       = "hub.route.close.response"
	MsgHubRouteClosed          = "hub.route.closed"
	MsgHubRouteCallReq         = "hub.route.call.request"
	MsgHubRouteCallResp        = "hub.route.call.response"
	MsgHubFleetSyncReq         = "hub.fleet.sync.request"
	MsgHubFleetSyncResp        = "hub.fleet.sync.response"
	MsgTunnelProvidersReq      = "tunnel.providers.list.request"
	MsgTunnelProvidersResp     = "tunnel.providers.list.response"
	MsgTunnelExposuresReq      = "tunnel.exposures.list.request"
	MsgTunnelExposuresResp     = "tunnel.exposures.list.response"
	MsgTunnelExposureOpenReq   = "tunnel.exposure.open.request"
	MsgTunnelExposureOpenResp  = "tunnel.exposure.open.response"
	MsgTunnelExposureCloseReq  = "tunnel.exposure.close.request"
	MsgTunnelExposureCloseResp = "tunnel.exposure.close.response"
	MsgTunnelExposureChanged   = "tunnel.exposure.changed"
	MsgScriptTunnelOpenReq     = "workspace.script.tunnel.open.request"
	MsgScriptTunnelOpenResp    = "workspace.script.tunnel.open.response"
	MsgScriptTunnelCloseReq    = "workspace.script.tunnel.close.request"
	MsgScriptTunnelCloseResp   = "workspace.script.tunnel.close.response"
	MsgNetTunnelTicketReq      = "network.tunnel.create_ticket.request"
	MsgNetTunnelTicketResp     = "network.tunnel.create_ticket.response"
)

// EnvelopeTunnelHello is the first frame of a socket that carries a multiplexed TCP network tunnel instead of a session; it redeems a single-use ticket.
const EnvelopeTunnelHello EnvelopeType = "tunnel_hello"

// HelloClientInfo describes the connecting app or device in the hello envelope.
type HelloClientInfo struct {
	Name     string `json:"name,omitempty"`
	Platform string `json:"platform,omitempty"`
}

// Session transports reported for connected clients.
const (
	SessionTransportLocal     = "local"
	SessionTransportDirect    = "direct"
	SessionTransportTailscale = "tailscale"
	SessionTransportVia       = "via"
)

// ConnectedClientsSnapshot is returned by daemon.clients.list and pushed as daemon.clients.changed.
type ConnectedClientsSnapshot struct {
	Sessions []ConnectedClient `json:"sessions"`
}

// ConnectedClientsRequest asks for the session list; includeInternal also returns CLI and MCP sessions.
type ConnectedClientsRequest struct {
	IncludeInternal bool `json:"includeInternal,omitempty"`
	Observe         bool `json:"observe,omitempty"` // also push daemon.clients.changed to this session
}

// DisconnectClientRequest closes every socket of one session (by sessionId) or of one client (by clientId).
type DisconnectClientRequest struct {
	SessionID string `json:"sessionId,omitempty"`
	ClientID  string `json:"clientId,omitempty"`
}

// UpdateConnectedHostRequest changes a saved host; empty fields keep their value. ReplaceIdentity accepts a destination whose serverId differs from the pinned one.
type UpdateConnectedHostRequest struct {
	ID              string  `json:"id"`
	Name            *string `json:"name,omitempty"`
	URL             *string `json:"url,omitempty"`
	AuthToken       *string `json:"authToken,omitempty"`
	Disabled        *bool   `json:"disabled,omitempty"`
	ReplaceIdentity bool    `json:"replaceIdentity,omitempty"`
}

// FleetMember is what one daemon knows about a daemon of its fleet. It holds no credential.
type FleetMember struct {
	ServerID string `json:"serverId"`
	Name     string `json:"name,omitempty"`
	// Addresses are URLs under which the daemon may answer, the best first. It has none when it left the fleet or only answers to a credential.
	Addresses []string `json:"addresses,omitempty"`
	// JoinedAt and RemovedAt are the last times, in Unix milliseconds, that a user added the daemon to the fleet and removed it. The later one counts.
	JoinedAt  int64 `json:"joinedAt,omitempty"`
	RemovedAt int64 `json:"removedAt,omitempty"`
}

// Left reports whether the daemon was removed from the fleet and not added again.
func (m FleetMember) Left() bool { return m.RemovedAt > 0 && m.RemovedAt >= m.JoinedAt }

// FleetSync is what one daemon tells another about the fleet, as the request and as the response of hub.fleet.sync.
type FleetSync struct {
	ServerID string        `json:"serverId"` // of the daemon that sends it
	Members  []FleetMember `json:"members"`
}

// HostRouteOpenRequest opens an isolated virtual session to a connected host through this daemon.
type HostRouteOpenRequest struct {
	HostID string `json:"hostId"`
}

// HostRouteOpenResponse identifies the opened route.
type HostRouteOpenResponse struct {
	RouteID  string `json:"routeId"`
	HostID   string `json:"hostId"`
	ServerID string `json:"serverId,omitempty"`
}

// HostRouteFrame carries one WebSocket frame of a routed session in either direction. Text frames use Text, binary frames use Binary (base64 in JSON).
type HostRouteFrame struct {
	RouteID string `json:"routeId"`
	Text    string `json:"text,omitempty"`
	Binary  []byte `json:"binary,omitempty"`
	IsBin   bool   `json:"isBinary,omitempty"`
}

// HostRouteCloseRequest closes a routed session.
type HostRouteCloseRequest struct {
	RouteID string `json:"routeId"`
	Reason  string `json:"reason,omitempty"`
}

// HostRouteCallRequest forwards one session RPC to a connected host over the daemon's persistent link and returns its raw response data.
type HostRouteCallRequest struct {
	HostID string `json:"hostId"`
	Type   string `json:"type"`
	Data   any    `json:"data,omitempty"`
}

// Tunnel exposure states (Paseo TunnelExposureState).
const (
	TunnelStateConnecting = "connecting"
	TunnelStateReady      = "ready"
	TunnelStateError      = "error"
	TunnelStateClosed     = "closed"
)

// TunnelProviderInfo describes a registered tunnel provider and whether it can be used.
type TunnelProviderInfo struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	DocsURL     string `json:"docsUrl,omitempty"`
	Available   bool   `json:"available"`
	Reason      string `json:"reason,omitempty"`
}

// TunnelExposureTarget is the local host:port that a tunnel exposes.
type TunnelExposureTarget struct {
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Label string `json:"label,omitempty"`
	Slug  string `json:"slug,omitempty"`
}

// TunnelExposure is one public exposure of a local port through a provider.
type TunnelExposure struct {
	ID         string               `json:"id"`
	ProviderID string               `json:"providerId"`
	Target     TunnelExposureTarget `json:"target"`
	State      string               `json:"state"`
	URL        string               `json:"url,omitempty"`
	Stability  string               `json:"stability,omitempty"` // "ephemeral" | "stable"
	Error      string               `json:"error,omitempty"`
	CreatedAt  time.Time            `json:"createdAt"`
	UpdatedAt  time.Time            `json:"updatedAt"`
}

// TunnelExposureOpenRequest exposes host:port through a provider; ID is optional and makes the call idempotent.
type TunnelExposureOpenRequest struct {
	ID         string `json:"id,omitempty"`
	ProviderID string `json:"providerId"`
	Host       string `json:"host,omitempty"`
	Port       int    `json:"port"`
	Label      string `json:"label,omitempty"`
	Slug       string `json:"slug,omitempty"`
}

// ScriptTunnelRequest opens or closes the tunnel of a workspace script's port.
type ScriptTunnelRequest struct {
	WorkspaceID string `json:"workspaceId"`
	ScriptID    string `json:"scriptId"`
	ProviderID  string `json:"providerId,omitempty"`
}

// NetTunnelTicket is a single-use credential for opening a network tunnel socket.
type NetTunnelTicket struct {
	Ticket    string    `json:"ticket"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// TunnelHelloPayload is sent in the tunnel_hello envelope payload.
type TunnelHelloPayload struct {
	Ticket string `json:"ticket"`
}

// TailnetRequest manages only the embedded node on this computer.
type TailnetRequest struct {
	Action     string `json:"action"`
	ControlURL string `json:"controlUrl,omitempty"`
}

// TailnetStatus is returned only to local administrative clients. AuthURL is a short-lived sign-in link.
type TailnetStatus struct {
	State      string `json:"state"`
	ControlURL string `json:"controlUrl,omitempty"`
	AuthURL    string `json:"authUrl,omitempty"`
	IP         string `json:"ip,omitempty"`
}
