//go:build !js

package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// Session admission and access management (principals, device credentials, pairing invitations), following Paseo's docs/permissions.md and session-admission-auth.ts.

const (
	invitationTokenPrefix = protocol.InvitationTokenPrefix
	deviceTokenPrefix     = "kji_dev_"
	// webTokenPrefix marks the credential in a link to the control pages (control_pages.go).
	webTokenPrefix = "kji_web_"

	defaultInvitationTTL = 15 * time.Minute
	maxInvitationTTL     = 7 * 24 * time.Hour
)

var (
	errPasswordRequired  = errors.New("password required")
	errIncorrectPassword = errors.New("invalid authentication token")
	errUnknownDevice     = errors.New("device credential is unknown or revoked")
	// Apps recognize a refusal that pairing solves by the words "device credential".
	errDeviceNotPaired = errors.New("a device credential is required: pair this device with the computer first")
)

// connMeta describes how a socket reached the daemon and the app or device it reported in its hello.
type connMeta struct {
	transport  string // protocol.SessionTransport*: "local", "direct", or "tailscale"
	remoteAddr string
	// forwarded says that a proxy or tunnel on this computer passed the connection on, so its loopback peer is not the client.
	forwarded  bool
	clientInfo *protocol.HelloClientInfo
}

// onThisComputer reports whether the client itself runs on the daemon's computer.
func (m connMeta) onThisComputer() bool {
	return m.transport == protocol.SessionTransportLocal && !m.forwarded
}

func (m connMeta) needsPairing() bool {
	return m.transport == protocol.SessionTransportTailscale
}

// admission is the authority resolved for a hello.
type admission struct {
	principalID   string
	principalName string
	permissions   []protocol.DaemonPermission
	issued        string
}

func ownerAdmission() admission {
	return admission{principalID: protocol.OwnerPrincipalID, permissions: protocol.AllDaemonPermissions}
}

func randomToken(prefix string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

// admit resolves the authority for a hello token. Order: local credential (owner), pairing invitation (redeemed into a new principal), device credential (that principal's grants), then the daemon password. Without a configured password, a client on this computer (local) is admitted as owner with any other token or none; every other client has to be paired.
func (d *Daemon) admit(token string, clientType protocol.ClientType, local bool) (admission, error) {
	token = strings.TrimSpace(token)
	if token != "" && config.MatchesLocalCredential(d.localCredential, token) {
		return ownerAdmission(), nil
	}
	if strings.HasPrefix(token, invitationTokenPrefix) {
		return d.redeemInvitation(token, clientType)
	}
	if strings.HasPrefix(token, deviceTokenPrefix) {
		p, ok, err := d.store.PrincipalForCredential(token)
		if err != nil {
			return admission{}, err
		}
		if ok && !p.Expired(time.Now()) {
			now := time.Now().UTC()
			p.LastSeenAt = &now
			_ = d.store.SavePrincipal(p)
			return admission{principalID: p.ID, principalName: p.Name, permissions: protocol.NormalizePermissions(p.Permissions)}, nil
		}
		// A device credential that no longer resolves was revoked or expired: never fall back to the passwordless owner admission, or an auto-reconnecting revoked device would come back with full authority.
		return admission{}, errUnknownDevice
	}
	// A link to the control pages opens no socket, not even as the owner that a passwordless daemon takes this computer for.
	if strings.HasPrefix(token, webTokenPrefix) {
		return admission{}, errUnknownDevice
	}
	if !d.cfgMgr.PasswordConfigured() {
		if !local {
			return admission{}, errDeviceNotPaired
		}
		return ownerAdmission(), nil
	}
	if token == "" {
		return admission{}, errPasswordRequired
	}
	if d.cfgMgr.VerifyPassword(token) {
		return ownerAdmission(), nil
	}
	return admission{}, errIncorrectPassword
}

// admitHello admits a hello and records the resolved authority on the socket. Principal-bound tokens are resolved and applied under accessMu, so a concurrent grant update or revocation either sees the new session or is seen by it; password and local-credential hellos skip the lock so bcrypt never serializes them.
func (d *Daemon) admitHello(client *wsClient, env protocol.Envelope) error {
	token := strings.TrimSpace(env.AuthToken)
	paired := strings.HasPrefix(token, invitationTokenPrefix) || strings.HasPrefix(token, deviceTokenPrefix)
	// Network membership is not a Kaji credential. Require an invitation or an existing device even on a passwordless host.
	if client.meta.needsPairing() && !paired {
		return errUnknownDevice
	}
	if paired {
		d.accessMu.Lock()
		defer d.accessMu.Unlock()
	}
	adm, err := d.admit(token, env.ClientType, client.meta.onThisComputer())
	if err != nil {
		return err
	}
	client.applyAdmission(adm, env)
	return nil
}

func (d *Daemon) redeemInvitation(token string, clientType protocol.ClientType) (admission, error) {
	credential, err := randomToken(deviceTokenPrefix)
	if err != nil {
		return admission{}, err
	}
	p, err := d.store.RedeemInvitation(token, protocol.AccessPrincipal{
		ID:         "pr-" + uuid.NewString()[:8],
		ClientType: clientType,
	}, credential, time.Now().UTC())
	if errors.Is(err, store.ErrInvitationUnavailable) {
		return admission{}, err
	}
	if err != nil {
		return admission{}, fmt.Errorf("redeem invitation: %w", err)
	}
	return admission{principalID: p.ID, principalName: p.Name, permissions: p.Permissions, issued: credential}, nil
}

// applyAdmission records the resolved authority on the socket.
func (c *wsClient) applyAdmission(adm admission, env protocol.Envelope) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clientID = env.ClientID
	c.clientType = env.ClientType
	c.appVersion = env.AppVersion
	c.principalID = adm.principalID
	c.principalName = adm.principalName
	c.setAuthLocked(true, newSessionPermissions(adm.permissions))
	c.issuedCredential = adm.issued
}

func (c *wsClient) setAuthLocked(authenticated bool, perms sessionPermissions) {
	c.authenticated = authenticated
	c.perms = perms
	c.authFlag.Store(authenticated)
	if authenticated {
		c.permBits.Store(uint32(perms))
	} else {
		c.permBits.Store(0)
	}
}

func (c *wsClient) permissions() sessionPermissions {
	if p := c.permBits.Load(); p != 0 {
		return sessionPermissions(p)
	}
	return c.permissionsSlow()
}

func (c *wsClient) permissionsSlow() sessionPermissions {
	if c.authFlag.Load() {
		return 0
	}
	// Fallback for tests that construct wsClient literals directly without calling setAuthLocked.
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.authenticated {
		return 0
	}
	return c.perms
}

// takeIssuedCredential returns the credential minted for this hello once, then forgets it.
func (c *wsClient) takeIssuedCredential() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.issuedCredential
	c.issuedCredential = ""
	return v
}

// binaryFrameAllowed gates terminal input, file transfer and remote desktop frames: input, resize, and uploads need workspace.write; downloads, including workspace mirror parts, need workspace.read; session move parts need workspace.manage, like the session.import request that applies them; remote desktop acks need daemon.manage, like starting the stream.
func binaryFrameAllowed(perms sessionPermissions, raw []byte) bool {
	if len(raw) == 0 || perms == 0 {
		return false
	}
	if protocol.IsRemoteDesktopOpcode(raw[0]) {
		return perms.has(protocol.PermDaemonManage)
	}
	if op := protocol.FileTransferOpcode(raw[0]); op >= protocol.FileOpBegin && op <= protocol.FileOpError {
		if op == protocol.FileOpBegin {
			if frame, err := protocol.DecodeFileTransferFrame(raw); err == nil {
				var meta protocol.FileBeginMeta
				if json.Unmarshal(frame.Payload, &meta) == nil {
					if meta.MirrorPackage != "" {
						return perms.has(protocol.PermWorkspaceRead)
					}
					if meta.MoveID != "" {
						return perms.has(protocol.PermWorkspaceManage)
					}
					if meta.Direction == "download" {
						return perms.has(protocol.PermWorkspaceRead)
					}
				}
			}
		}
		return perms.has(protocol.PermWorkspaceWrite)
	}
	return perms.has(protocol.PermWorkspaceWrite)
}

// rejectInbound replies with a permission error when the session may not run msgType.
func (d *Daemon) rejectInbound(client *wsClient, sm protocol.SessionMessage) bool {
	perms := client.permissions()
	if perms.allowsInbound(sm.Type) {
		return false
	}
	names := make([]string, 0, len(requiredForInbound(sm.Type)))
	for _, p := range requiredForInbound(sm.Type) {
		names = append(names, string(p))
	}
	d.sendSessionReply(client, protocol.MsgRPCError, sm.RequestID, nil, fmt.Errorf("permission denied: %s requires %s", sm.Type, strings.Join(names, " or ")))
	return true
}

func (d *Daemon) handleAccessSessionRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgAccessPrincipalsListReq:
		list, err := d.listPrincipals()
		d.sendSessionReply(client, protocol.MsgAccessPrincipalsListResp, sm.RequestID, list, err)

	case protocol.MsgAccessPrincipalUpdateReq:
		var req protocol.UpdatePrincipalRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAccessPrincipalUpdateResp, sm.RequestID, nil, err)
			return true
		}
		p, err := d.updatePrincipal(client, req)
		d.sendSessionReply(client, protocol.MsgAccessPrincipalUpdateResp, sm.RequestID, p, err)

	case protocol.MsgAccessPrincipalRevokeReq:
		var req protocol.AccessIDRequest
		_ = json.Unmarshal(sm.Data, &req)
		d.accessMu.Lock()
		ok, err := d.store.RevokePrincipal(req.ID)
		if err == nil && !ok {
			err = errors.New("principal not found")
		}
		if err == nil {
			d.closePrincipalSessions(req.ID, "credential revoked")
		}
		d.accessMu.Unlock()
		d.sendSessionReply(client, protocol.MsgAccessPrincipalRevokeResp, sm.RequestID, map[string]bool{"revoked": err == nil}, err)

	case protocol.MsgAccessInvitesListReq:
		list, err := d.store.ListInvitations(time.Now().UTC())
		d.sendSessionReply(client, protocol.MsgAccessInvitesListResp, sm.RequestID, list, err)

	case protocol.MsgAccessInviteCreateReq:
		var req protocol.CreateInvitationRequest
		if len(sm.Data) > 0 {
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				d.sendSessionReply(client, protocol.MsgAccessInviteCreateResp, sm.RequestID, nil, err)
				return true
			}
		}
		res, err := d.createInvitation(client, req)
		d.sendSessionReply(client, protocol.MsgAccessInviteCreateResp, sm.RequestID, res, err)

	case protocol.MsgAccessMCPClientCreateReq:
		d.handleMCPClientCreate(client, sm)

	case protocol.MsgAccessInviteRevokeReq:
		var req protocol.AccessIDRequest
		_ = json.Unmarshal(sm.Data, &req)
		ok, err := d.store.RevokeInvitation(req.ID)
		if err == nil && !ok {
			err = errors.New("invitation not found")
		}
		d.sendSessionReply(client, protocol.MsgAccessInviteRevokeResp, sm.RequestID, map[string]bool{"revoked": err == nil}, err)

	default:
		return false
	}
	return true
}

// CreateInvitation issues a pairing invitation on behalf of the daemon owner (used by the CLI and tests).
func (d *Daemon) CreateInvitation(req protocol.CreateInvitationRequest) (protocol.CreateInvitationResponse, error) {
	return d.issueInvitation(newSessionPermissions(protocol.AllDaemonPermissions), protocol.OwnerPrincipalID, req)
}

func (d *Daemon) createInvitation(client *wsClient, req protocol.CreateInvitationRequest) (protocol.CreateInvitationResponse, error) {
	client.mu.Lock()
	issuer := client.principalID
	client.mu.Unlock()
	return d.issueInvitation(client.permissions(), issuer, req)
}

func (d *Daemon) issueInvitation(issuerPerms sessionPermissions, issuer string, req protocol.CreateInvitationRequest) (protocol.CreateInvitationResponse, error) {
	perms, err := protocol.ParseDaemonPermissions(permissionStrings(req.Permissions))
	if err != nil {
		return protocol.CreateInvitationResponse{}, err
	}
	if len(perms) == 0 {
		preset := req.Preset
		if preset == "" {
			preset = protocol.PresetOperator
		}
		if perms, err = protocol.PresetPermissions(preset); err != nil {
			return protocol.CreateInvitationResponse{}, err
		}
	}
	if !issuerPerms.covers(perms) {
		return protocol.CreateInvitationResponse{}, errors.New("cannot grant permissions this session does not hold")
	}
	ttl := time.Duration(req.TTLSeconds) * time.Second
	if ttl <= 0 {
		ttl = defaultInvitationTTL
	}
	if ttl > maxInvitationTTL {
		ttl = maxInvitationTTL
	}
	token, err := randomToken(invitationTokenPrefix)
	if err != nil {
		return protocol.CreateInvitationResponse{}, err
	}
	now := time.Now().UTC()
	inv := protocol.PairingInvitation{
		ID:          "inv-" + uuid.NewString()[:8],
		Label:       strings.TrimSpace(req.Label),
		Permissions: perms,
		CreatedAt:   now,
		ExpiresAt:   now.Add(ttl),
		CreatedBy:   issuer,
	}
	if err := d.store.CreateInvitation(inv, token); err != nil {
		return protocol.CreateInvitationResponse{}, err
	}
	offer := d.pairingOffer()
	offer.AuthToken = token
	link, _ := relay.EncodePairingURL(offer)
	return protocol.CreateInvitationResponse{Invitation: inv, Offer: offer, Link: link}, nil
}

// reachableAddr is addr with an address of this computer that other devices can dial in place of a wildcard, one on the local network if there is any.
func reachableAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || !isWildcardAddr(addr) {
		return addr
	}
	ips := deviceAddrs(host == "0.0.0.0")
	if len(ips) == 0 {
		return addr
	}
	i := max(0, slices.IndexFunc(ips, func(ip netip.Addr) bool { return networkOf(ip) == protocol.PageNetworkLAN }))
	return net.JoinHostPort(ips[i].String(), port)
}

// Do not send a tailnet invitation token to any alternate address.
func (d *Daemon) pairingOffer() protocol.PairingOffer {
	offer := d.cfgMgr.PairingOffer(reachableAddr(d.listenAddr))
	if d.conn != nil && d.conn.tailnet != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		st, err := d.conn.tailnet.Manage(ctx, protocol.TailnetRequest{Action: "status"})
		if err == nil && st.IP != "" {
			offer.TailnetURL = "ws://" + net.JoinHostPort(st.IP, "6767") + "/relay/ws"
			offer.DirectURL = ""
		}
	}
	return offer
}

func permissionStrings(perms []protocol.DaemonPermission) []string {
	out := make([]string, len(perms))
	for i, p := range perms {
		out[i] = string(p)
	}
	return out
}

func (d *Daemon) updatePrincipal(client *wsClient, req protocol.UpdatePrincipalRequest) (protocol.AccessPrincipal, error) {
	perms, err := protocol.ParseDaemonPermissions(permissionStrings(req.Permissions))
	if err != nil {
		return protocol.AccessPrincipal{}, err
	}
	if !client.permissions().covers(perms) {
		return protocol.AccessPrincipal{}, errors.New("cannot grant permissions this session does not hold")
	}
	d.accessMu.Lock()
	defer d.accessMu.Unlock()
	p, ok, err := d.store.GetPrincipal(req.PrincipalID)
	if err != nil {
		return p, err
	}
	if !ok {
		return p, errors.New("principal not found")
	}
	p.Permissions = perms
	if name := strings.TrimSpace(req.Name); name != "" {
		p.Name = name
	}
	if err := d.store.SavePrincipal(p); err != nil {
		return p, err
	}
	// Live sessions narrow (or widen) to the new grants immediately.
	for _, c := range d.sessionsForPrincipal(p.ID) {
		c.mu.Lock()
		c.setAuthLocked(c.authenticated, newSessionPermissions(perms))
		c.principalName = p.Name
		c.mu.Unlock()
		if !slices.Contains(perms, protocol.PermTunnelManage) {
			d.conn.net.RevokeOwner(c.id)
		}
	}
	p.Online = len(d.sessionsForPrincipal(p.ID)) > 0
	return p, nil
}

func (d *Daemon) listPrincipals() ([]protocol.AccessPrincipal, error) {
	list, err := d.store.ListPrincipals()
	if err != nil {
		return nil, err
	}
	online := map[string]bool{}
	d.mu.RLock()
	for _, c := range d.clients {
		c.mu.Lock()
		if c.authenticated {
			online[c.principalID] = true
		}
		c.mu.Unlock()
	}
	d.mu.RUnlock()
	for i := range list {
		list[i].Online = online[list[i].ID]
	}
	return list, nil
}

func (d *Daemon) sessionsForPrincipal(id string) []*wsClient {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var out []*wsClient
	for _, c := range d.clients {
		c.mu.Lock()
		match := c.authenticated && c.principalID == id
		c.mu.Unlock()
		if match {
			out = append(out, c)
		}
	}
	return out
}

// closePrincipalSessions disconnects every live socket of a revoked principal, with the network tunnels opened from it.
func (d *Daemon) closePrincipalSessions(id, reason string) {
	for _, c := range d.sessionsForPrincipal(id) {
		c.mu.Lock()
		c.setAuthLocked(false, 0)
		c.mu.Unlock()
		d.conn.net.RevokeOwner(c.id)
		_ = c.transport.Close(websocket.StatusPolicyViolation, reason)
	}
}

// connMetaFor classifies a direct peer: "local" (loopback), "tailscale", or "direct".
func connMetaFor(remoteAddr string) connMeta {
	m := directClientMeta(remoteAddr)
	if m.transport == protocol.SessionTransportDirect {
		host := remoteAddr
		if i := strings.LastIndex(host, ":"); i != -1 {
			host = host[:i]
		}
		if isLoopbackAlias(host) {
			m.transport = protocol.SessionTransportLocal
		}
	}
	return m
}

// helloRejection builds the status frame sent before closing a rejected hello.
func helloRejection(err error) []byte {
	rejected := protocol.HelloRejectedPayload{Status: "hello.rejected", Error: err.Error()}
	var mismatch *protocol.ProtocolMismatchError
	if errors.As(err, &mismatch) {
		rejected.Code, rejected.Protocols, rejected.Version = protocol.HelloProtocolMismatch, &mismatch.Daemon, Version
	}
	payload, _ := json.Marshal(rejected)
	env, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: payload})
	return env
}

// writeAndClose sends a final frame (best effort) and closes the transport.
func writeAndClose(ctx context.Context, t relay.Transport, frame []byte, reason string) {
	wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	_ = t.Write(wctx, websocket.MessageText, frame)
	cancel()
	_ = t.Close(websocket.StatusPolicyViolation, reason)
}
